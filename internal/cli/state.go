package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/resource/dotfile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/ui"
)

// statePath is the configured state repo location, expanded.
func (a *App) statePath() (string, error) {
	cfg, err := a.Config()
	if err != nil {
		return "", err
	}
	return a.Expand(cfg.State.Path), nil
}

func (a *App) short(p string) string { return config.Contract(p, a.Paths.Home) }

// openState opens and loads the state repo with a helpful error.
func (a *App) openState() (*state.State, error) {
	root, err := a.statePath()
	if err != nil {
		return nil, err
	}
	repo, err := state.Open(root)
	if errors.Is(err, state.ErrNotRepo) {
		return nil, fmt.Errorf("no state repo at %s: run `mitool init` to start one, or `mitool bootstrap <git-url>` to restore yours", a.short(root))
	}
	if err != nil {
		return nil, err
	}
	return repo.Load()
}

func (a *App) git(root string) state.Git { return state.Git{Root: root, Sys: a.Sys} }

func (a *App) journal() *reconcile.Journal {
	return &reconcile.Journal{Path: filepath.Join(a.Paths.StateDir, "journal.log")}
}

func (a *App) reconcileEnv() *reconcile.Env {
	env := &reconcile.Env{
		Home:    a.Paths.Home,
		Sys:     a.Sys,
		Backup:  reconcile.NewBackup(a.Paths.StateDir, a.Paths.Home, time.Now()),
		Journal: a.journal(),
		Out:     a.UI.Err,
	}
	if a.UI.Interactive() {
		env.Wait = a.waitForUser
	}
	return env
}

// waitForUser shows prompt and waits for Enter (true) or "s" (false).
func (a *App) waitForUser(prompt string) (bool, error) {
	ans, err := a.UI.Ask(prompt, "")
	if err != nil {
		return false, err
	}
	return !strings.EqualFold(strings.TrimSpace(ans), "s"), nil
}

// confirmSecrets shows suspected secrets and requires a typed "yes".
func confirmSecrets(app *App, c dotfile.Candidate) error {
	if len(c.Findings) == 0 {
		return nil
	}
	app.UI.Warnf("%s may contain secrets, and the state repo is pushed to a git remote:", c.Path)
	for i, f := range c.Findings {
		if i == 10 {
			app.UI.Infof("  … and %d more", len(c.Findings)-10)
			break
		}
		app.UI.Infof("  %s", f)
	}
	ok, err := app.UI.ConfirmStrict(fmt.Sprintf("Add %s to the state repo anyway?", c.Path))
	if err != nil {
		return err
	}
	if !ok {
		return ui.ErrAborted
	}
	return nil
}

// addDotfile runs the whole `dotfiles add` flow for one path.
func addDotfile(app *App, st *state.State, b *reconcile.Backup, arg, group string) (dotfile.Candidate, error) {
	c, err := dotfile.Prepare(st, app.Paths.Home, app.Paths.StateDir, arg)
	if err != nil {
		return c, err
	}
	if c.Managed {
		s := dotfile.Inspect(st.Repo, app.Paths.Home, state.DotfileEntry{Dotfile: state.Dotfile{Path: c.Path}, Group: c.Group})
		if s.Cond == dotfile.Differs {
			if err := app.confirm(fmt.Sprintf("%s was replaced by a file that differs from the repo. Take this machine's version into the repo (the repo's goes to the backup)?", c.Path)); err != nil {
				return c, err
			}
		}
	}
	if err := confirmSecrets(app, c); err != nil {
		return c, err
	}
	if err := dotfile.Adopt(st, b, c, group); err != nil {
		return c, err
	}
	app.journal().Log("dotfiles add", c.Path, "managed in group "+group)
	return c, nil
}

// commitHint is the command that saves the state repo off this machine.
func (a *App) commitHint(root string) string {
	r := a.short(root)
	return fmt.Sprintf("git -C %s add -A && git -C %s commit -m 'update' && git -C %s push", r, r, r)
}

// homePathArg turns a user argument into the manifest's "~/..." form.
func (a *App) homePathArg(arg string) (string, error) {
	if strings.HasPrefix(arg, "~/") {
		return filepath.ToSlash(filepath.Clean(arg)), nil
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(a.Paths.Home, abs)
	if err != nil || strings.HasPrefix(rel, "..") || rel == "." {
		return "", fmt.Errorf("%s is not inside your home directory", arg)
	}
	return "~/" + filepath.ToSlash(rel), nil
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}
