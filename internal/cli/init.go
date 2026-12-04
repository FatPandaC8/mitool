package cli

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func newInitCmd(app *App) *cobra.Command {
	var path, remote string
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Start a state repo for this machine (safe to run again)",
		Long: `Create the state repo (default ~/mitool-state): a git repository that will
describe this machine. mitool's own config moves into it as the first
dotfile, so a restore brings it back too.

With --remote, origin is set to your (private!) git repository.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx := cmd.Context()
			cfg, err := app.Config()
			if err != nil {
				return err
			}
			root := app.Expand(cfg.State.Path)
			if path != "" {
				if root, err = filepath.Abs(app.Expand(path)); err != nil {
					return err
				}
			}
			if !sys.Has(app.Sys, "git") {
				return errors.New("git is not installed: sudo apt install git")
			}

			created, err := state.Init(root)
			if err != nil {
				return err
			}
			g := app.git(root)
			if !g.IsRepo() {
				if _, err := app.Sys.Run(ctx, sys.Cmd{Name: "git", Args: []string{"-C", root, "init", "-q", "-b", "main"}}); err != nil {
					return err
				}
			}
			if created {
				app.UI.Printf("created state repo %s\n", app.short(root))
			} else {
				app.UI.Printf("state repo %s already exists\n", app.short(root))
			}

			// mitool's config records where the repo is and lives in it.
			if want := app.short(root); cfg.State.Path != want || !exists(app.Paths.ConfigFile) {
				cfg.State.Path = want
				if err := config.Save(app.Paths.ConfigFile, cfg); err != nil {
					return err
				}
				app.UI.Printf("set state.path = %s in %s\n", want, app.short(app.Paths.ConfigFile))
			}
			st, err := state.Repo{Root: root}.Load()
			if err != nil {
				return err
			}
			cfgPath := "~/" + filepath.ToSlash(mustRel(app.Paths.Home, app.Paths.ConfigFile))
			if strings.HasPrefix(cfgPath, "~/..") {
				// $XDG_CONFIG_HOME points outside ~: only files under ~ can be dotfiles.
				app.UI.Warnf("%s is outside your home directory, so it stays out of the state repo", app.Paths.ConfigFile)
			} else if _, managed := st.FindDotfile(cfgPath); !managed {
				b := reconcile.NewBackup(app.Paths.StateDir, app.Paths.Home, time.Now())
				if _, err := addDotfile(app, st, b, app.Paths.ConfigFile, "mitool"); err != nil {
					return fmt.Errorf("manage the config file: %w", err)
				}
				app.UI.Printf("%s now lives in the state repo (group mitool)\n", cfgPath)
			}

			if remote != "" {
				switch cur := g.Remote(ctx); {
				case cur == "":
					if _, err := app.Sys.Run(ctx, sys.Cmd{Name: "git", Args: []string{"-C", root, "remote", "add", "origin", remote}}); err != nil {
						return err
					}
					app.UI.Printf("origin = %s\n", remote)
				case cur != remote:
					return fmt.Errorf("origin is already %s; change it with: git -C %s remote set-url origin %s", cur, app.short(root), remote)
				}
				if g.Visibility(ctx, remote) == "PUBLIC" {
					app.UI.Warnf("%s is PUBLIC. Your dotfiles would be visible to everyone; make it private on GitHub", remote)
				}
			}

			if dirty, _ := g.Dirty(ctx); len(dirty) > 0 {
				if g.HasIdentity(ctx) {
					for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", "mitool init"}} {
						if _, err := app.Sys.Run(ctx, sys.Cmd{Name: "git", Args: append([]string{"-C", root}, args...)}); err != nil {
							return err
						}
					}
					app.UI.Printf("committed\n")
				} else {
					app.UI.Infof("git has no user.name/user.email yet, so nothing was committed")
				}
			}
			app.UI.Infof("\nNext:\n  mitool dotfiles add ~/.bashrc ~/.gitconfig   # keep dotfiles in the repo\n  mitool doctor                                # see what is not saved yet")
			if g.Remote(ctx) == "" {
				app.UI.Infof("  git -C %s remote add origin <your PRIVATE repo url> && git -C %s push -u origin main", app.short(root), app.short(root))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&path, "path", "", "where to create the state repo (default ~/mitool-state)")
	cmd.Flags().StringVar(&remote, "remote", "", "git URL of your private remote repository")
	return cmd
}

func mustRel(base, p string) string {
	r, err := filepath.Rel(base, p)
	if err != nil {
		return p
	}
	return r
}
