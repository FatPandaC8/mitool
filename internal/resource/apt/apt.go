package apt

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// Planner observes apt and plans changes.
type Planner struct {
	FS  FS
	Sys sys.Runner
}

// Installed returns installed package names, with and without :arch.
func (p Planner) Installed(ctx context.Context) (map[string]bool, error) {
	out, err := sys.Output(ctx, p.Sys, sys.Cmd{Name: "dpkg-query", Args: []string{"-W", "-f", "${Package}\t${Architecture}\t${db:Status-Abbrev}\n"}})
	if err != nil {
		return nil, fmt.Errorf("dpkg-query: %w", err)
	}
	have := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) < 3 || !strings.HasPrefix(f[2], "ii") && !strings.HasPrefix(f[2], "hi") {
			continue
		}
		have[f[0]] = true
		have[f[0]+":"+f[1]] = true
	}
	return have, nil
}

// Policy is what apt-cache policy says about a package.
type Policy struct {
	Installed, Candidate string
	// LocalOnly: the installed version comes from no repository (a .deb
	// installed by hand), so apt cannot install it on another machine.
	LocalOnly bool
}

// Available reports whether apt can install the package.
func (p Policy) Available() bool { return p.Candidate != "" && p.Candidate != "(none)" }

// ParsePolicy parses `apt-cache policy pkg...`.
func ParsePolicy(out string) map[string]Policy {
	res := map[string]Policy{}
	var name string
	var cur Policy
	inInstalled, haveRepo := false, false
	flush := func() {
		if name != "" {
			if cur.Installed != "" && cur.Installed != "(none)" {
				cur.LocalOnly = !haveRepo
			}
			res[name] = cur
		}
	}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		t := strings.TrimSpace(line)
		switch {
		case line != "" && line[0] != ' ' && strings.HasSuffix(line, ":"):
			flush()
			name, cur, inInstalled, haveRepo = strings.TrimSuffix(line, ":"), Policy{}, false, false
		case strings.HasPrefix(t, "Installed:"):
			cur.Installed = strings.TrimSpace(strings.TrimPrefix(t, "Installed:"))
		case strings.HasPrefix(t, "Candidate:"):
			cur.Candidate = strings.TrimSpace(strings.TrimPrefix(t, "Candidate:"))
		case strings.HasPrefix(t, "***"):
			inInstalled = true
		case strings.HasPrefix(line, "     ") && !strings.HasPrefix(line, "        "):
			inInstalled = false // the next version line
		case inInstalled && strings.HasPrefix(line, "        "):
			f := strings.Fields(t)
			if len(f) >= 2 && f[1] != "/var/lib/dpkg/status" {
				haveRepo = true
			}
		}
	}
	flush()
	return res
}

// Policies runs apt-cache policy for pkgs.
func (p Planner) Policies(ctx context.Context, pkgs []string) (map[string]Policy, error) {
	if len(pkgs) == 0 {
		return map[string]Policy{}, nil
	}
	out, err := sys.Output(ctx, p.Sys, sys.Cmd{Name: "apt-cache", Args: append([]string{"policy"}, pkgs...)})
	if err != nil {
		return nil, fmt.Errorf("apt-cache policy: %w", err)
	}
	return ParsePolicy(out), nil
}

// RepoStatus is how a declared repository looks on this machine.
type RepoStatus struct {
	state.RepoEntry
	Present bool   // some source provides it
	File    string // the source file providing it
	Ours    bool   // File is the one apply writes (<name>.sources)
	KeyOK   bool   // the key that source uses has the state repo's content
}

// keyOf returns the key a source uses: the inline key or the key file.
func (fs FS) keyOf(s Source) ([]byte, error) {
	if s.InlineKey() {
		return []byte(strings.TrimSpace(s.SignedBy) + "\n"), nil
	}
	if s.SignedBy == "" {
		return nil, errors.New("no Signed-By")
	}
	return os.ReadFile(fs.path(s.SignedBy))
}

// Repos inspects the declared repositories.
func (p Planner) Repos(st *state.State) ([]RepoStatus, error) {
	srcs, err := p.FS.Sources()
	if err != nil {
		return nil, err
	}
	codename := p.FS.OSRelease().Codename
	var out []RepoStatus
	for _, r := range st.Repos() {
		rs := RepoStatus{RepoEntry: r}
		for _, s := range srcs {
			if !s.Covers(r.AptRepo, codename) {
				continue
			}
			rs.Present, rs.File, rs.Ours = true, s.File, s.File == SourceFile(r.Name)
			want, err1 := os.ReadFile(filepath.Join(st.Repo.Root, r.Key))
			have, err2 := p.FS.keyOf(s)
			rs.KeyOK = err1 == nil && err2 == nil && bytes.Equal(bytes.TrimSpace(want), bytes.TrimSpace(have))
			break
		}
		out = append(out, rs)
	}
	return out, nil
}

// MissingPackages lists declared packages that are not installed.
func (p Planner) MissingPackages(ctx context.Context, st *state.State) ([]state.PackageEntry, error) {
	if len(st.Packages()) == 0 {
		return nil, nil
	}
	have, err := p.Installed(ctx)
	if err != nil {
		return nil, err
	}
	return missingFrom(st, have), nil
}

func missingFrom(st *state.State, have map[string]bool) []state.PackageEntry {
	var out []state.PackageEntry
	for _, pk := range st.Packages() {
		if !have[pk.Name] {
			out = append(out, pk)
		}
	}
	return out
}

func (p Planner) updateAction() reconcile.Action {
	return reconcile.Action{Phase: reconcile.PhaseAptRepos, Subject: "apt", Summary: "refresh package lists (apt-get update)", Sudo: true,
		Do: func(ctx context.Context, env *reconcile.Env) error {
			_, err := env.Sys.Run(ctx, sys.Cmd{Name: "apt-get", Args: []string{"update"}, Sudo: true, Interactive: true})
			return err
		}}
}

// Plan returns repository and package actions.
func (p Planner) Plan(ctx context.Context, st *state.State) (reconcile.Plan, error) {
	var plan reconcile.Plan
	if len(st.Repos()) == 0 && len(st.Packages()) == 0 {
		return plan, nil
	}
	repos, err := p.Repos(st)
	if err != nil {
		return plan, err
	}
	have, err := p.Installed(ctx)
	if err != nil {
		return plan, err
	}
	codename := p.FS.OSRelease().Codename
	var repoActions []reconcile.Action
	https := false
	for _, r := range repos {
		keySrc := filepath.Join(st.Repo.Root, r.Key)
		if _, err := os.Stat(keySrc); err != nil {
			plan.Problems = append(plan.Problems, reconcile.Problem{Subject: "apt repo " + r.Name, Msg: "key file " + r.Key + " is missing from the state repo"})
			continue
		}
		if needsCodename(r.Suites) && codename == "" {
			plan.Problems = append(plan.Problems, reconcile.Problem{Subject: "apt repo " + r.Name, Msg: "suites use {codename} but /etc/os-release has no VERSION_CODENAME"})
			continue
		}
		var a reconcile.Action
		switch {
		case !r.Present:
			a = reconcile.Action{Summary: "add " + SourceFile(r.Name) + " and its key"}
		case !r.KeyOK && r.Ours:
			a = reconcile.Action{Summary: "rewrite " + SourceFile(r.Name) + " with the state repo's key", Replaces: "the old file and key"}
		case !r.KeyOK:
			// Writing our own file next to it would give apt two different
			// Signed-By values for one URI, which apt rejects.
			plan.Problems = append(plan.Problems, reconcile.Problem{Subject: "apt repo " + r.Name,
				Msg: "already configured in " + r.File + " with a different key; remove that file (then apply adds mitool's) or update " + r.Key + " in the state repo"})
			continue
		default:
			continue
		}
		a.Phase, a.Subject, a.Sudo, a.Do = reconcile.PhaseAptRepos, "apt repo "+r.Name, true, p.writeRepo(r.RepoEntry, keySrc, codename)
		repoActions = append(repoActions, a)
		for _, u := range r.URIs {
			https = https || strings.HasPrefix(u, "https://")
		}
	}
	// A minimal Debian has no CA certificates, and apt cannot reach https
	// repositories without them.
	if https && !have["ca-certificates"] {
		plan.Actions = append(plan.Actions, p.updateAction(), reconcile.Action{Phase: reconcile.PhaseAptRepos,
			Subject: "ca-certificates", Summary: "install ca-certificates (https repositories need it)", Sudo: true,
			Do: func(ctx context.Context, env *reconcile.Env) error {
				return p.install(ctx, env, []string{"ca-certificates"})
			}})
	}
	plan.Actions = append(plan.Actions, repoActions...)
	missing := missingFrom(st, have)
	if len(repoActions) > 0 || len(missing) > 0 {
		plan.Actions = append(plan.Actions, p.updateAction())
	}
	if len(missing) > 0 {
		names := make([]string, len(missing))
		for i, m := range missing {
			names[i] = m.Name
		}
		plan.Actions = append(plan.Actions, reconcile.Action{Phase: reconcile.PhaseAptPackages,
			Subject: fmt.Sprintf("%d package(s)", len(names)), Summary: "install " + strings.Join(names, " "), Sudo: true,
			Do: func(ctx context.Context, env *reconcile.Env) error { return p.install(ctx, env, names) }})
	}
	return plan, nil
}

func needsCodename(suites []string) bool {
	for _, s := range suites {
		if strings.Contains(s, "{codename}") {
			return true
		}
	}
	return false
}

// writeRepo installs the key and the .sources file. The previous content of
// either file, if any, goes to the backup first.
func (p Planner) writeRepo(r state.RepoEntry, keySrc, codename string) func(context.Context, *reconcile.Env) error {
	return func(ctx context.Context, env *reconcile.Env) error {
		tmp, err := os.CreateTemp("", "mitool-*.sources")
		if err != nil {
			return err
		}
		defer func() { _ = os.Remove(tmp.Name()) }()
		if _, err := tmp.WriteString(Render(r.AptRepo, r.Group, codename)); err != nil {
			_ = tmp.Close()
			return err
		}
		if err := tmp.Close(); err != nil {
			return err
		}
		for _, f := range [][2]string{{keySrc, KeyFile(r.AptRepo)}, {tmp.Name(), SourceFile(r.Name)}} {
			dst := p.FS.path(f[1])
			if err := backupRootFile(env, dst); err != nil {
				return err
			}
			if _, err := env.Sys.Run(ctx, sys.Cmd{Name: "install", Args: []string{"-D", "-m", "0644", f[0], dst}, Sudo: true, Interactive: true}); err != nil {
				return err
			}
		}
		return nil
	}
}

// backupRootFile copies a world-readable root-owned file into the backup
// (as the user: no sudo needed to read apt configuration).
func backupRootFile(env *reconcile.Env, path string) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dst := filepath.Join(env.Backup.Root, "root", path)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o600)
}

// install installs what apt can find, in one call; if that fails, one by
// one to name the culprit. Unavailable packages are reported, not fatal to
// the rest.
func (p Planner) install(ctx context.Context, env *reconcile.Env, names []string) error {
	pol, err := p.Policies(ctx, names)
	if err != nil {
		return err
	}
	var avail, unavailable []string
	for _, n := range names {
		if pol[n].Available() {
			avail = append(avail, n)
		} else {
			unavailable = append(unavailable, n)
		}
	}
	var errs []error
	if len(unavailable) > 0 {
		errs = append(errs, fmt.Errorf("not available from any configured repository: %s", strings.Join(unavailable, " ")))
	}
	if len(avail) == 0 {
		return errors.Join(errs...)
	}
	install := func(pkgs ...string) error {
		_, err := env.Sys.Run(ctx, sys.Cmd{Name: "apt-get", Args: append([]string{"install", "-y"}, pkgs...), Sudo: true, Interactive: true,
			Env: []string{"DEBIAN_FRONTEND=noninteractive"}})
		return err
	}
	if err := install(avail...); err != nil {
		var failed []string
		for _, n := range avail {
			if install(n) != nil {
				failed = append(failed, n)
			}
		}
		if len(failed) > 0 {
			errs = append(errs, fmt.Errorf("apt-get failed to install: %s", strings.Join(failed, " ")))
		} else {
			errs = append(errs, fmt.Errorf("the batch install failed but each package installed alone: %w", err))
		}
	}
	return errors.Join(errs...)
}

// Untracked lists manually installed packages that are neither declared,
// covered by a script, ignored, part of the installer's baseline, nor
// boot/kernel/library noise.
func (p Planner) Untracked(ctx context.Context, st *state.State, ig state.Ignore) ([]string, error) {
	out, err := sys.Output(ctx, p.Sys, sys.Cmd{Name: "apt-mark", Args: []string{"showmanual"}})
	if err != nil {
		return nil, fmt.Errorf("apt-mark: %w", err)
	}
	skip := map[string]bool{}
	for _, pk := range st.Packages() {
		skip[pk.Name] = true
	}
	for _, n := range ig.Apt.Packages {
		skip[n] = true
	}
	for n := range st.Covered() {
		skip[n] = true
	}
	base := p.FS.Baseline()
	var res []string
	for _, n := range strings.Fields(out) {
		if skip[n] || base[n] || Noise(n) {
			continue
		}
		res = append(res, n)
	}
	sort.Strings(res)
	return res, nil
}
