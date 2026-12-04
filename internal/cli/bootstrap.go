package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	ghres "github.com/FatPandaC8/mitool/internal/resource/github"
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
					if err := app.aptInstall(ctx, "git is not installed", "git"); err != nil {
						return err
					}
				}
				src, env, origin, err := app.cloneSource(ctx, url)
				if err != nil {
					return err
				}
				app.UI.Printf("cloning %s into %s\n", src, app.short(root))
				if _, err := app.Sys.Run(ctx, sys.Cmd{Name: "git", Args: []string{"clone", src, root}, Env: env, Interactive: true}); err != nil {
					return fmt.Errorf("git clone: %w", err)
				}
				if origin != "" {
					if _, err := app.Sys.Run(ctx, sys.Cmd{Name: "git", Args: []string{"-C", root, "remote", "set-url", "origin", origin}}); err != nil {
						return err
					}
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

// aptInstall installs packages after checking sudo and asking.
func (a *App) aptInstall(ctx context.Context, why string, pkgs ...string) error {
	if err := a.checkSudo(ctx); err != nil {
		return err
	}
	if err := a.confirm(fmt.Sprintf("%s. Install it now (sudo apt-get install %s)?", why, strings.Join(pkgs, " "))); err != nil {
		return err
	}
	for _, c := range []sys.Cmd{
		{Name: "apt-get", Args: []string{"update"}, Sudo: true, Interactive: true},
		{Name: "apt-get", Args: append([]string{"install", "-y"}, pkgs...), Sudo: true, Interactive: true},
	} {
		if _, err := a.Sys.Run(ctx, c); err != nil {
			return err
		}
	}
	return nil
}

var githubURL = regexp.MustCompile(`^(?:https://github\.com/|ssh://git@github\.com/|git@(github\.com|github-[A-Za-z0-9._-]+):)([A-Za-z0-9][A-Za-z0-9-]*)/([A-Za-z0-9._-]+?)(?:\.git)?/?$`)

// cloneSource decides how to clone url. A GitHub repository that cannot be
// read as it is (a private one, or an ssh host alias such as
// git@github-personal:… that this fresh machine does not know yet) is cloned
// from git@github.com with ~/.ssh/id_ed25519: mitool creates the key if
// needed and waits while the user adds it on github.com, so no token or gh
// is needed. It returns the URL to clone, extra environment for git, and
// the origin URL to set afterwards ("" to keep the cloned one).
func (a *App) cloneSource(ctx context.Context, url string) (src string, env []string, origin string, err error) {
	m := githubURL.FindStringSubmatch(url)
	if m == nil || a.canRead(ctx, url) {
		return url, nil, "", nil
	}
	owner, repo := m[2], m[3]
	if strings.HasPrefix(m[1], "github-") {
		a.UI.Infof("%s is an ssh alias this machine does not have yet (mitool apply writes it): cloning from github.com with your SSH key", m[1])
		origin = url
	} else {
		a.UI.Infof("%s/%s needs a login (a private repository): cloning it over SSH", owner, repo)
	}
	if !sys.Has(a.Sys, "ssh") || !sys.Has(a.Sys, "ssh-keygen") {
		if err := a.aptInstall(ctx, "ssh is not installed", "openssh-client"); err != nil {
			return "", nil, "", err
		}
	}
	key := filepath.Join(a.Paths.Home, ".ssh", "id_ed25519")
	if !exists(key) {
		if err := a.confirm("Create the SSH key ~/.ssh/id_ed25519 and add it to your GitHub account?"); err != nil {
			return "", nil, "", err
		}
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			return "", nil, "", err
		}
		comment := "mitool"
		if u, err := user.Current(); err == nil {
			host, _ := os.Hostname()
			comment = u.Username + "@" + host
		}
		if _, err := a.Sys.Run(ctx, sys.Cmd{Name: "ssh-keygen", Args: []string{"-q", "-t", "ed25519", "-N", "", "-C", comment, "-f", key}}); err != nil {
			return "", nil, "", err
		}
	}
	login, _ := ghres.Login(ctx, a.Sys, key)
	if login == "" {
		if !a.UI.Interactive() {
			return "", nil, "", errors.New("GitHub does not know ~/.ssh/id_ed25519 and there is no terminal to wait on; add ~/.ssh/id_ed25519.pub at https://github.com/settings/ssh/new and run this again")
		}
		if login, err = ghres.PasteKey(ctx, a.Sys, a.UI.Err, key, "", a.waitForUser); err != nil {
			return "", nil, "", err
		}
	}
	a.UI.Infof("signed in to GitHub as %s", login)
	return "git@github.com:" + owner + "/" + repo + ".git", []string{"GIT_SSH_COMMAND=ssh -i '" + key + "' -o IdentitiesOnly=yes"}, origin, nil
}

// canRead reports whether git can read url without asking for a login.
func (a *App) canRead(ctx context.Context, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	_, err := a.Sys.Run(ctx, sys.Cmd{Name: "git", Args: []string{"ls-remote", "--heads", url},
		Env: []string{"GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15"}})
	return err == nil
}
