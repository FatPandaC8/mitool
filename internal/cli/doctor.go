package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/check"
	"github.com/FatPandaC8/mitool/internal/procfs"
	"github.com/FatPandaC8/mitool/internal/resource/dotfile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func newDoctorCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine against the state repo (changes nothing)",
		Long: `Check mitool's setup, the state repo (remote, private, committed, pushed)
and every managed dotfile.

Exit status: 0 fine (warnings allowed), 2 drift from the state repo,
1 something is broken.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			results := check.Run(cmd.Context(), doctorChecks(app))
			renderChecks(app.UI.Out, results)
			switch check.Worst(results) {
			case check.Fail:
				return &ExitCodeError{Code: ExitError, Err: errSilent}
			case check.Drift:
				return &ExitCodeError{Code: ExitDrift, Err: errSilent}
			}
			return nil
		},
	}
}

func renderChecks(w io.Writer, rs []check.Result) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	counts := map[check.Status]int{}
	for _, r := range rs {
		counts[r.Status]++
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Status, r.Name, r.Detail)
		if r.Hint != "" && r.Status != check.OK {
			fmt.Fprintf(tw, "\t\t→ %s\n", r.Hint)
		}
	}
	_ = tw.Flush()
	var parts []string
	for _, s := range []check.Status{check.OK, check.Warn, check.Drift, check.Fail} {
		if counts[s] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	fmt.Fprintf(w, "\n%s\n", strings.Join(parts, ", "))
}

func doctorChecks(app *App) []check.Check {
	// The state checks share one load.
	var (
		st      *state.State
		stErr   error
		root    string
		loaded  bool
		loadAll = func() {
			if loaded {
				return
			}
			loaded = true
			root, stErr = app.statePath()
			if stErr != nil {
				return
			}
			var repo state.Repo
			if repo, stErr = state.Open(root); stErr == nil {
				st, stErr = repo.Load()
			}
		}
	)
	return []check.Check{
		{Name: "system", Run: func(ctx context.Context) []check.Result {
			var out []check.Result
			if _, err := procfs.Default.PIDs(); err != nil {
				out = append(out, check.Result{Status: check.Fail, Name: "/proc", Detail: err.Error(), Hint: "top, port and process need /proc"})
			}
			if v, err := sys.Output(ctx, app.Sys, sys.Cmd{Name: "git", Args: []string{"--version"}}); err != nil {
				out = append(out, check.Result{Status: check.Warn, Name: "git", Detail: "not installed", Hint: "sudo apt install git"})
			} else {
				out = append(out, check.Result{Status: check.OK, Name: "git", Detail: v})
			}
			if _, err := app.Config(); err != nil {
				out = append(out, check.Result{Status: check.Fail, Name: "config", Detail: err.Error()})
			}
			return out
		}},
		{Name: "state repo", Run: func(ctx context.Context) []check.Result {
			loadAll()
			if errors.Is(stErr, state.ErrNotRepo) {
				return []check.Result{{Status: check.Warn, Name: "state repo", Detail: "none yet at " + app.short(root),
					Hint: "new setup: mitool init · restore: mitool bootstrap <git-url>"}}
			}
			if stErr != nil {
				return []check.Result{{Status: check.Fail, Name: "state repo", Detail: stErr.Error()}}
			}
			out := []check.Result{{Status: check.OK, Name: "state repo", Detail: app.short(root)}}
			if fi, err := os.Stat(root); err == nil && fi.Mode().Perm()&0o077 != 0 {
				out = append(out, check.Result{Status: check.Warn, Name: "permissions", Detail: fmt.Sprintf("%s is %v; other users can read your configs", app.short(root), fi.Mode().Perm()),
					Hint: "chmod 700 " + app.short(root)})
			}
			g := app.git(root)
			if !g.IsRepo() {
				return append(out, check.Result{Status: check.Warn, Name: "git", Detail: "the state repo is not a git repository", Hint: "mitool init"})
			}
			remote := g.Remote(ctx)
			switch vis := g.Visibility(ctx, remote); {
			case remote == "":
				out = append(out, check.Result{Status: check.Warn, Name: "remote", Detail: "no remote: the state exists only on this machine",
					Hint: fmt.Sprintf("git -C %s remote add origin <PRIVATE repo url>", app.short(root))})
			case vis == "PUBLIC":
				out = append(out, check.Result{Status: check.Warn, Name: "remote", Detail: remote + " is PUBLIC: your dotfiles are visible to everyone",
					Hint: "make the repository private on GitHub"})
			default:
				d := remote
				if vis != "" {
					d += " (" + strings.ToLower(vis) + ")"
				}
				out = append(out, check.Result{Status: check.OK, Name: "remote", Detail: d})
			}
			if dirty, err := g.Dirty(ctx); err == nil && len(dirty) > 0 {
				out = append(out, check.Result{Status: check.Warn, Name: "uncommitted", Detail: fmt.Sprintf("%d change(s) not committed", len(dirty)), Hint: app.commitHint(root)})
			}
			if remote != "" {
				if n, upstream := g.Unpushed(ctx); !upstream {
					out = append(out, check.Result{Status: check.Warn, Name: "unpushed", Detail: "never pushed", Hint: fmt.Sprintf("git -C %s push -u origin HEAD", app.short(root))})
				} else if n > 0 {
					out = append(out, check.Result{Status: check.Warn, Name: "unpushed", Detail: fmt.Sprintf("%d commit(s) not pushed", n), Hint: fmt.Sprintf("git -C %s push", app.short(root))})
				}
			}
			return out
		}},
		{Name: "apt", Run: func(ctx context.Context) []check.Result {
			loadAll()
			if st == nil || !app.hasApt() {
				return nil
			}
			ap := app.aptPlanner()
			var out []check.Result
			if repos, err := ap.Repos(st); err != nil {
				out = append(out, check.Result{Status: check.Fail, Name: "apt repos", Detail: err.Error()})
			} else {
				for _, r := range repos {
					switch {
					case !r.Present:
						out = append(out, check.Result{Status: check.Drift, Name: "apt repo " + r.Name, Detail: "not configured", Hint: "mitool apply"})
					case !r.KeyOK && r.Ours:
						out = append(out, check.Result{Status: check.Drift, Name: "apt repo " + r.Name, Detail: "its key differs from the state repo's", Hint: "mitool apply"})
					case !r.KeyOK:
						out = append(out, check.Result{Status: check.Fail, Name: "apt repo " + r.Name, Detail: "configured in " + r.File + " with a different key than the state repo's",
							Hint: "remove " + r.File + " and run mitool apply, or update " + r.Key})
					}
				}
			}
			missing, err := ap.MissingPackages(ctx, st)
			if err != nil {
				return append(out, check.Result{Status: check.Fail, Name: "apt packages", Detail: err.Error()})
			}
			if n := len(st.Packages()); n > 0 && len(missing) == 0 {
				out = append(out, check.Result{Status: check.OK, Name: "apt packages", Detail: fmt.Sprintf("%d installed", n)})
			} else if len(missing) > 0 {
				names := make([]string, len(missing))
				for i, m := range missing {
					names[i] = m.Name
				}
				out = append(out, check.Result{Status: check.Drift, Name: "apt packages", Detail: fmt.Sprintf("%d not installed: %s", len(missing), strings.Join(names, " ")), Hint: "mitool apply"})
			}
			ig, err := st.Repo.LoadIgnore()
			if err != nil {
				return append(out, check.Result{Status: check.Fail, Name: "ignore.yaml", Detail: err.Error()})
			}
			newRepos, _ := ap.DiscoverRepos(st, ig)
			newPkgs, _ := ap.Untracked(ctx, st, ig)
			if len(newRepos)+len(newPkgs) > 0 {
				out = append(out, check.Result{Status: check.Warn, Name: "not recorded",
					Detail: fmt.Sprintf("%d apt repo(s) and %d package(s) installed but not in the state repo", len(newRepos), len(newPkgs)), Hint: "mitool capture"})
			}
			return out
		}},
		{Name: "github", Run: func(ctx context.Context) []check.Result {
			loadAll()
			var out []check.Result
			m := app.githubManager()
			if exists(app.legacyAccounts()) {
				out = append(out, check.Result{Status: check.Warn, Name: "github",
					Detail: app.short(app.legacyAccounts()) + " is from mitool < 0.8 and no longer read",
					Hint:   "add the accounts with mitool github add <name> --key <old key>, then delete the file"})
			}
			if old := m.LegacyBlocks(); len(old) > 0 {
				out = append(out, check.Result{Status: check.Warn, Name: "github",
					Detail: "~/.ssh/config has blocks from mitool < 0.8 (" + strings.Join(old, ", ") + ")",
					Hint:   "delete the # BEGIN MITOOL <name> … # END MITOOL <name> lines once the accounts are in the state repo"})
			}
			if st == nil || len(st.GitHub()) == 0 {
				return out
			}
			p := m.Plan(ctx, st)
			for _, a := range p.Actions {
				out = append(out, check.Result{Status: check.Drift, Name: a.Subject, Detail: "apply would " + a.Summary, Hint: "mitool apply"})
			}
			for _, pr := range p.Problems {
				out = append(out, check.Result{Status: check.Warn, Name: pr.Subject, Detail: pr.Msg})
			}
			if p.Empty() {
				out = append(out, check.Result{Status: check.OK, Name: "github", Detail: fmt.Sprintf("%d account(s) set up, keys on GitHub", len(st.GitHub()))})
			}
			return out
		}},
		{Name: "scripts", Run: func(ctx context.Context) []check.Result {
			loadAll()
			if st == nil || len(st.Scripts()) == 0 {
				return nil
			}
			var out []check.Result
			done := 0
			for _, s := range app.scriptRunner(st).Inspect(ctx, st) {
				switch {
				case s.Err != nil:
					out = append(out, check.Result{Status: check.Fail, Name: "script " + s.Name, Detail: s.Err.Error()})
				case !s.Done:
					out = append(out, check.Result{Status: check.Drift, Name: "script " + s.Name, Detail: "its check fails (not applied here yet)", Hint: "mitool apply"})
				default:
					done++
				}
			}
			if done > 0 {
				out = append([]check.Result{{Status: check.OK, Name: "scripts", Detail: fmt.Sprintf("%d done", done)}}, out...)
			}
			return out
		}},
		{Name: "unrecorded", Run: func(ctx context.Context) []check.Result {
			loadAll()
			if st == nil {
				return nil
			}
			ig, err := st.Repo.LoadIgnore()
			if err != nil {
				return nil
			}
			progs := app.unrecordedPrograms(ctx, st, ig)
			dots := dotfile.Discover(st, app.Paths.Home, ig.Dotfiles)
			if len(progs)+len(dots) == 0 {
				return nil
			}
			return []check.Result{{Status: check.Warn, Name: "not recorded",
				Detail: fmt.Sprintf("%d program(s) installed outside apt and %d common dotfile(s) not in the state repo", len(progs), len(dots)), Hint: "mitool capture"}}
		}},
		{Name: "dotfiles", Run: func(context.Context) []check.Result {
			loadAll()
			if st == nil {
				return nil
			}
			var out []check.Result
			linked := 0
			for _, s := range dotfile.InspectAll(st, app.Paths.Home) {
				switch s.Cond {
				case dotfile.OK:
					linked++
					continue
				case dotfile.SourceMissing:
					out = append(out, check.Result{Status: check.Fail, Name: s.Path, Detail: s.Describe(), Hint: s.Hint()})
				default:
					out = append(out, check.Result{Status: check.Drift, Name: s.Path, Detail: s.Describe(), Hint: s.Hint()})
				}
			}
			if linked > 0 || len(out) == 0 {
				out = append([]check.Result{{Status: check.OK, Name: "dotfiles", Detail: fmt.Sprintf("%d linked", linked)}}, out...)
			}
			return out
		}},
	}
}
