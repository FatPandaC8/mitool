package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/resource/apt"
	"github.com/FatPandaC8/mitool/internal/resource/binary"
	"github.com/FatPandaC8/mitool/internal/resource/dotfile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/ui"
)

// captureItem is one thing capture asks about. Each answer is carried out
// immediately (so a dotfile's secret prompt comes right after choosing it).
type captureItem struct {
	label, note string
	add         func() error  // nil: cannot be added as a resource
	stub        *state.Script // offered as [s]cript when the item needs one
	ignore      func() error
}

func newCaptureCmd(app *App) *cobra.Command {
	var group string
	cmd := &cobra.Command{
		Use:   "capture",
		Short: "Record what is on this machine but not in the state repo yet (asks per item)",
		Long: `Find what this machine has that the state repo does not list yet, and ask
about each item:

  - third-party apt repositories and manually installed packages (minus what
    the installer put there and boot/kernel/library packages);
  - programs installed outside apt (~/.local/bin, ~/go/bin, ~/.cargo/bin,
    /usr/local/bin, /opt), grouped by origin;
  - common dotfiles (shell, git, editors, fcitx5, Openbox, KDE…).

Answers:
  a  add it to the group (-g, default main)
  s  add a script stub for it (things apt cannot install: .deb files,
     downloaded programs); edit the stub in groups/<group>.yaml afterwards
  i  ignore it from now on (written to ignore.yaml)
  l  later: ask again next time
  A  add all the remaining ones      I  ignore all the remaining ones
  q  stop here (what you decided so far is kept)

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
			ig, err := st.Repo.LoadIgnore()
			if err != nil {
				return err
			}
			items, err := captureItems(cmd.Context(), app, st, ig, group)
			if err != nil {
				return err
			}
			if len(items) == 0 {
				app.UI.Printf("nothing new: everything here is recorded or ignored\n")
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

func (a *App) binaryFinder() binary.Finder {
	self, _ := os.Executable()
	return binary.Finder{Home: a.Paths.Home, Root: a.Root, Sys: a.Sys, Self: self}
}

// unrecordedPrograms finds programs installed outside apt that are neither
// ignored nor covered by a script.
func (a *App) unrecordedPrograms(ctx context.Context, st *state.State, ig state.Ignore) []binary.Found {
	skip := append([]string{}, ig.Binaries...)
	for c := range st.Covered() {
		skip = append(skip, c)
	}
	return a.binaryFinder().Find(ctx, skip)
}

func stubScript(name, covers, label, check, group string) *state.Script {
	return &state.Script{Name: name, Covers: []string{covers}, Check: check, Apply: fmt.Sprintf(`# TODO: the commands that install %s on a fresh machine, e.g.
#   curl -fsSLo /tmp/x.deb https://example.org/x.deb && sudo apt-get install -y /tmp/x.deb
echo "script %s is a stub: edit it in groups/%s.yaml" >&2
exit 1
`, label, name, group)}
}

func captureItems(ctx context.Context, app *App, st *state.State, ig state.Ignore, group string) ([]captureItem, error) {
	var items []captureItem
	ignore := func(keys []string, name string) func() error {
		return func() error { return st.Repo.IgnoreItems(keys, name) }
	}
	taken := map[string]bool{}
	scriptName := func(label string) string {
		name := st.ScriptName(label)
		for i := 2; taken[name]; i++ {
			name = st.ScriptName(fmt.Sprintf("%s-%d", label, i))
		}
		taken[name] = true
		return name
	}

	if app.hasApt() {
		ap := app.aptPlanner()
		repos, err := ap.DiscoverRepos(st, ig)
		if err != nil {
			return nil, err
		}
		for i := range repos {
			r := repos[i]
			it := captureItem{label: fmt.Sprintf("apt repo %s: %s %s %s", r.Repo.Name, strings.Join(r.Repo.URIs, " "), strings.Join(r.Repo.Suites, " "), strings.Join(r.Repo.Components, " ")),
				note: strings.TrimSpace(r.Problem + " " + r.Warning), ignore: ignore([]string{"apt", "repos"}, r.Repo.Name)}
			if r.Problem == "" {
				it.add = func() error {
					if err := apt.SaveKey(st, r); err != nil {
						return err
					}
					return st.Repo.AddRepo(group, r.Repo)
				}
			}
			items = append(items, it)
		}
		pkgs, err := ap.Untracked(ctx, st, ig)
		if err != nil {
			return nil, err
		}
		pol, err := ap.Policies(ctx, pkgs)
		if err != nil {
			return nil, err
		}
		for _, p := range pkgs {
			it := captureItem{label: "package " + p, ignore: ignore([]string{"apt", "packages"}, p)}
			if pol[p].LocalOnly {
				it.note = "installed from a .deb file: apt cannot install it on another machine"
				it.stub = stubScript(scriptName(p), p, p, fmt.Sprintf(`dpkg-query -W -f='${Status}' %s 2>/dev/null | grep -q 'ok installed'`, p), group)
			} else {
				it.add = func() error { return st.Repo.AddPackages(group, p) }
			}
			items = append(items, it)
		}
	}

	for _, b := range app.unrecordedPrograms(ctx, st, ig) {
		name := scriptName(strings.TrimPrefix(strings.TrimPrefix(b.Key, "~/"), "/"))
		items = append(items, captureItem{label: "program " + b.Label, note: "installed outside apt",
			stub: stubScript(name, b.Key, b.Label, b.Check, group), ignore: ignore([]string{"binaries"}, b.Key)})
	}

	backup := reconcile.NewBackup(app.Paths.StateDir, app.Paths.Home, time.Now())
	for _, p := range dotfile.Discover(st, app.Paths.Home, ig.Dotfiles) {
		items = append(items, captureItem{label: "dotfile " + p, ignore: ignore([]string{"dotfiles"}, p),
			add: func() error {
				cur, err := app.openState() // earlier answers changed the manifest
				if err != nil {
					return err
				}
				_, err = addDotfile(app, cur, backup, dotfile.Target(app.Paths.Home, p), group)
				return err
			}})
	}
	return items, nil
}

// decide returns a, s, i, l or q for one item. An "add all"/"ignore all"
// answer is kept in bulk and applies to the items that follow (an item that
// cannot be added is then left for later).
func decide(app *App, it captureItem, n, total int, bulk *string) (string, error) {
	switch *bulk {
	case "A":
		if it.add != nil {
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
	if it.add != nil {
		choices = append(choices, ui.Choice{Key: "a", Label: "add"})
	}
	if it.stub != nil {
		choices = append(choices, ui.Choice{Key: "s", Label: "script"})
	}
	choices = append(choices, ui.Choice{Key: "i", Label: "ignore"}, ui.Choice{Key: "l", Label: "later"})
	if it.add != nil {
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
	app.UI.Infof("%d new item(s). For each: [a]dd to groups/%s.yaml, [s]cript stub, [i]gnore from now on, [l]ater, [A]dd all remaining, [I]gnore all remaining, [q]uit.", len(items), group)
	counts := map[string]int{}
	var errs []error
	bulk := ""
	for i, it := range items {
		d, err := decide(app, it, i+1, len(items), &bulk)
		if err != nil {
			return err
		}
		if d == "q" {
			counts["l"] += len(items) - i
			break
		}
		var aerr error
		switch d {
		case "a":
			aerr = it.add()
		case "s":
			aerr = st.Repo.AddScript(group, *it.stub)
			if aerr == nil {
				app.UI.Infof("      added script %s: edit its apply commands in groups/%s.yaml", it.stub.Name, group)
			}
		case "i":
			aerr = it.ignore()
		}
		if errors.Is(aerr, ui.ErrAborted) {
			d, aerr = "l", nil // declined a secret prompt: ask again next time
		}
		if aerr != nil {
			app.UI.Warnf("%s: %v", it.label, aerr)
			errs = append(errs, aerr)
			continue
		}
		counts[d]++
	}
	app.journal().Log("capture", "-", fmt.Sprintf("added %d, scripts %d, ignored %d, later %d", counts["a"], counts["s"], counts["i"], counts["l"]))
	app.UI.Printf("\nadded %d, script stubs %d, ignored %d, left for later %d (groups/%s.yaml, ignore.yaml)\n",
		counts["a"], counts["s"], counts["i"], counts["l"], group)
	if counts["a"]+counts["s"]+counts["i"] > 0 {
		app.UI.Infof("save it off this machine: %s", app.commitHint(st.Repo.Root))
	}
	if len(errs) > 0 {
		return errSilent
	}
	return nil
}
