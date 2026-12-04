package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/resource/apt"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/ui"
)

// item is one thing capture asks about.
type captureItem struct {
	label   string
	note    string // shown under the label
	addable bool
	repo    *apt.RepoCandidate
	pkg     string
}

func newCaptureCmd(app *App) *cobra.Command {
	var group string
	cmd := &cobra.Command{
		Use:   "capture",
		Short: "Record what is installed but not in the state repo yet (asks per item)",
		Long: `Find third-party apt repositories and manually installed packages that the
state repo does not list yet, and ask about each one:

  a  add it to the group (-g, default main)
  i  ignore it from now on (written to ignore.yaml)
  l  later: ask again next time
  A  add all the remaining ones      I  ignore all the remaining ones
  q  stop here (what you decided so far is kept)

Packages the installer put on the system are skipped (from
/var/log/installer/initial-status.gz), and so are bootloader, kernel and
runtime library packages. Packages installed from a .deb file cannot be
reinstalled by apt, so they can only be ignored or left for later.

Without a terminal, capture only lists what it found (exit 2 if anything).`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := state.ValidateGroup(group); err != nil {
				return err
			}
			st, err := app.openState()
			if err != nil {
				return err
			}
			if !app.hasApt() {
				return errors.New("capture needs a Debian-based system (dpkg/apt not found)")
			}
			ig, err := st.Repo.LoadIgnore()
			if err != nil {
				return err
			}
			items, err := captureItems(cmd, app, st, ig)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				app.UI.Printf("nothing new: everything installed is recorded or ignored\n")
				return nil
			}
			if !app.UI.Interactive() {
				for _, it := range items {
					app.UI.Printf("%s\n", it.label)
				}
				return &ExitCodeError{Code: ExitDrift, Err: errSilent}
			}
			return runCapture(app, st, items, group)
		},
	}
	cmd.Flags().StringVarP(&group, "group", "g", "main", "group (groups/<name>.yaml) to add items to")
	return cmd
}

func captureItems(cmd *cobra.Command, app *App, st *state.State, ig state.Ignore) ([]captureItem, error) {
	ap := app.aptPlanner()
	var items []captureItem
	repos, err := ap.DiscoverRepos(st, ig)
	if err != nil {
		return nil, err
	}
	for i := range repos {
		r := &repos[i]
		it := captureItem{repo: r, addable: r.Problem == "",
			label: fmt.Sprintf("apt repo %s: %s %s %s", r.Repo.Name, strings.Join(r.Repo.URIs, " "), strings.Join(r.Repo.Suites, " "), strings.Join(r.Repo.Components, " "))}
		it.note = r.Problem
		if r.Warning != "" {
			it.note = strings.TrimSpace(it.note + " " + r.Warning)
		}
		items = append(items, it)
	}
	pkgs, err := ap.Untracked(cmd.Context(), st, ig)
	if err != nil {
		return nil, err
	}
	pol, err := ap.Policies(cmd.Context(), pkgs)
	if err != nil {
		return nil, err
	}
	for _, p := range pkgs {
		it := captureItem{pkg: p, addable: true, label: "package " + p}
		if pol[p].LocalOnly {
			it.addable = false
			it.note = "installed from a .deb file: apt cannot install it on another machine"
		}
		items = append(items, it)
	}
	return items, nil
}

// decide returns a, i, l or q for one item. An "add all"/"ignore all"
// answer is kept in bulk and applies to the items that follow (an item that
// cannot be added is then left for later).
func decide(app *App, it captureItem, n, total int, bulk *string) (string, error) {
	switch *bulk {
	case "A":
		if it.addable {
			return "a", nil
		}
		return "l", nil
	case "I":
		return "i", nil
	}
	app.UI.Infof("\n(%d/%d) %s", n, total, it.label)
	if it.note != "" {
		app.UI.Infof("      %s", it.note)
	}
	var choices []ui.Choice
	if it.addable {
		choices = append(choices, ui.Choice{Key: "a", Label: "add"})
	}
	choices = append(choices, ui.Choice{Key: "i", Label: "ignore"}, ui.Choice{Key: "l", Label: "later"})
	if it.addable {
		choices = append(choices, ui.Choice{Key: "A", Label: "Add all"})
	}
	choices = append(choices, ui.Choice{Key: "I", Label: "Ignore all"}, ui.Choice{Key: "q", Label: "quit"})
	k, err := app.UI.Choose("?", choices, "l")
	if err != nil {
		return "", err
	}
	switch k {
	case "A":
		*bulk = "A"
		return "a", nil
	case "I":
		*bulk = "I"
		return "i", nil
	}
	return k, nil
}

func runCapture(app *App, st *state.State, items []captureItem, group string) error {
	app.UI.Infof("%d new item(s). For each: [a]dd to groups/%s.yaml, [i]gnore from now on, [l]ater, [A]dd all remaining, [I]gnore all remaining, [q]uit.", len(items), group)
	var addPkgs, ignPkgs, ignRepos []string
	var addRepos []*apt.RepoCandidate
	later := 0
	bulk := ""
	for i, it := range items {
		decision, err := decide(app, it, i+1, len(items), &bulk)
		if err != nil {
			return err
		}
		if decision == "q" {
			later += len(items) - i
			break
		}
		switch {
		case decision == "a" && it.repo != nil:
			addRepos = append(addRepos, it.repo)
		case decision == "a":
			addPkgs = append(addPkgs, it.pkg)
		case decision == "i" && it.repo != nil:
			ignRepos = append(ignRepos, it.repo.Repo.Name)
		case decision == "i":
			ignPkgs = append(ignPkgs, it.pkg)
		default:
			later++
		}
	}

	var errs []error
	for _, r := range addRepos {
		if err := apt.SaveKey(st, *r); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := st.Repo.AddRepo(group, r.Repo); err != nil {
			errs = append(errs, err)
		}
	}
	if len(addPkgs) > 0 {
		if err := st.Repo.AddPackages(group, addPkgs...); err != nil {
			errs = append(errs, err)
		}
	}
	if len(ignPkgs) > 0 {
		if err := st.Repo.IgnoreItems("packages", ignPkgs...); err != nil {
			errs = append(errs, err)
		}
	}
	if len(ignRepos) > 0 {
		if err := st.Repo.IgnoreItems("repos", ignRepos...); err != nil {
			errs = append(errs, err)
		}
	}
	app.journal().Log("capture", "-", fmt.Sprintf("added %d repo(s), %d package(s); ignored %d; later %d", len(addRepos), len(addPkgs), len(ignPkgs)+len(ignRepos), later))
	app.UI.Printf("\nadded %d repo(s) and %d package(s) to groups/%s.yaml, ignored %d, %d left for later\n",
		len(addRepos), len(addPkgs), group, len(ignPkgs)+len(ignRepos), later)
	if len(addRepos)+len(addPkgs)+len(ignPkgs)+len(ignRepos) > 0 {
		app.UI.Infof("save it off this machine: %s", app.commitHint(st.Repo.Root))
	}
	return errors.Join(errs...)
}
