package cli

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func newBootstrapCmd(app *App) *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "bootstrap <GIT-URL | OWNER/REPO>",
		Short: "Restore this machine from your state repo (clone, then apply)",
		Long: `On a fresh install: clone your state repo (installing git first if needed,
after asking) and run apply, which shows the plan and asks once.

OWNER/REPO is short for https://github.com/OWNER/REPO.git. Running it again
is safe: an existing clone is reused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := repoURL(args[0])
			root, err := app.statePath()
			if err != nil {
				return err
			}
			if path != "" {
				if root, err = filepath.Abs(app.Expand(path)); err != nil {
					return err
				}
			}

			if _, err := state.Open(root); err == nil {
				app.UI.Printf("using the existing clone at %s\n", app.short(root))
			} else {
				if entries, err := os.ReadDir(root); err == nil && len(entries) > 0 {
					return fmt.Errorf("%s exists and is not a mitool state repo; move it away or use --path", app.short(root))
				}
				if !sys.Has(app.Sys, "git") {
					if err := app.checkSudo(ctx); err != nil {
						return err
					}
					if err := app.confirm("git is not installed. Install it now (sudo apt-get install git)?"); err != nil {
						return err
					}
					for _, c := range []sys.Cmd{
						{Name: "apt-get", Args: []string{"update"}, Sudo: true, Interactive: true},
						{Name: "apt-get", Args: []string{"install", "-y", "git"}, Sudo: true, Interactive: true},
					} {
						if _, err := app.Sys.Run(ctx, c); err != nil {
							return err
						}
					}
				}
				app.UI.Printf("cloning %s into %s\n", url, app.short(root))
				if _, err := app.Sys.Run(ctx, sys.Cmd{Name: "git", Args: []string{"clone", url, root}, Interactive: true}); err != nil {
					return fmt.Errorf("git clone: %w", err)
				}
				if err := os.Chmod(root, 0o700); err != nil {
					return err
				}
				if _, err := state.Open(root); err != nil {
					return fmt.Errorf("cloned, but %w", err)
				}
			}
			repo := state.Repo{Root: root}
			st, err := repo.Load()
			if err != nil {
				return err
			}
			if def := app.Expand("~/mitool-state"); root != def {
				app.UI.Infof("note: the state repo is not at the default path; once its config is linked, state.path in it must say %s", app.short(root))
			}
			err = runApply(ctx, app, st)
			if err == nil {
				app.UI.Infof("\nCheck the result any time with: mitool doctor")
			}
			return err
		},
	}
	cmd.Flags().StringVar(&path, "path", "", "where to clone the state repo (default ~/mitool-state)")
	return cmd
}

var shortRepo = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)

// repoURL expands OWNER/REPO to its GitHub https URL; anything else is
// taken as a git URL or path.
func repoURL(arg string) string {
	if shortRepo.MatchString(arg) && !exists(arg) {
		return "https://github.com/" + strings.TrimSuffix(arg, ".git") + ".git"
	}
	return arg
}

// checkSudo explains, before anything starts, why commands that need root
// will fail. Debian leaves sudo out when the installer was given a root
// password.
func (a *App) checkSudo(ctx context.Context) error {
	if os.Geteuid() == 0 {
		return nil
	}
	name := "$USER"
	if u, err := user.Current(); err == nil {
		name = u.Username
	}
	if !sys.Has(a.Sys, "sudo") {
		return fmt.Errorf("sudo is not installed (Debian skips it when the installer sets a root password); as root run\n  su -c 'apt-get install -y sudo && adduser %s sudo'\nthen log out and back in, and run this again", name)
	}
	if inAdminGroup() {
		return nil
	}
	if _, err := a.Sys.Run(ctx, sys.Cmd{Name: "sudo", Args: []string{"-n", "true"}}); err == nil {
		return nil // allowed through sudoers without a group
	}
	a.UI.Warnf("%s is not in the sudo group, so sudo will probably refuse; if it does: su -c 'adduser %s sudo', log out and back in", name, name)
	return nil
}

func inAdminGroup() bool {
	u, err := user.Current()
	if err != nil {
		return true // cannot tell: let sudo decide
	}
	ids, err := u.GroupIds()
	if err != nil {
		return true
	}
	for _, id := range ids {
		if g, err := user.LookupGroupId(id); err == nil && (g.Name == "sudo" || g.Name == "admin" || g.Name == "wheel") {
			return true
		}
	}
	return false
}
