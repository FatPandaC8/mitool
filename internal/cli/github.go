package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	ghres "github.com/FatPandaC8/mitool/internal/resource/github"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func (a *App) githubManager() ghres.Manager {
	host, _ := os.Hostname()
	return ghres.Manager{Home: a.Paths.Home, ConfigDir: a.Paths.ConfigDir, Sys: a.Sys, Hostname: host}
}

// legacyAccounts is the accounts file of mitool < 0.8.
func (a *App) legacyAccounts() string { return filepath.Join(a.Paths.ConfigDir, "accounts.yaml") }

func newGithubCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "github",
		Short: "GitHub accounts: SSH keys, ssh config, git identity per directory",
		Long: `GitHub accounts live in the state repo (github: in groups/*.yaml), and
mitool apply sets each one up: an SSH key (generated on this machine, never
stored in the repo), its registration on GitHub (through gh), a block in
~/.ssh/config and the git identity.

With several accounts, the default one is used for github.com and the global
git identity; the others are reached at github-<name> and take over in
their dirs (e.g. ~/work) or in a repository after mitool github use.`,
	}
	complete := func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var names []string
		if st, err := app.openState(); err == nil {
			for _, a := range st.GitHub() {
				names = append(names, a.Name)
			}
		}
		return names, cobra.ShellCompDirectiveNoFileComp
	}

	var acc state.GitHubAccount
	var group string
	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Add a GitHub account to the state repo (then run mitool apply)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			acc.Name = args[0]
			st, err := app.openState()
			if err != nil {
				return err
			}
			if acc.User == "" {
				if acc.User, err = app.UI.Ask("GitHub login", ""); err != nil {
					return err
				}
			}
			if acc.Email == "" {
				if acc.Email, err = app.UI.Ask("Commit email", ""); err != nil {
					return err
				}
			}
			for i, d := range acc.Dirs {
				if acc.Dirs[i], err = app.homePathArg(d); err != nil {
					return err
				}
			}
			if acc.Key != "" {
				if acc.Key, err = app.homePathArg(acc.Key); err != nil {
					return err
				}
			}
			if err := state.ValidateGitHub(acc); err != nil {
				return err
			}
			if err := st.CanAddGitHub(acc); err != nil {
				return err
			}
			// A lone account is the default without saying so; once a
			// second one arrives that has to be written down.
			prev := st.GitHub()
			if d, ok := st.DefaultGitHub(); ok && !d.Default && len(prev) == 1 && !acc.Default {
				if err := st.Repo.SetGitHubDefault(d.Group, d.Name); err != nil {
					return err
				}
				app.UI.Infof("%s is now marked default: true in groups/%s.yaml (it keeps github.com)", d.Name, d.Group)
			}
			if err := st.Repo.AddGitHub(group, acc); err != nil {
				return err
			}
			app.UI.Printf("added github account %s to groups/%s.yaml\n", acc.Name, group)
			if !acc.Default && len(acc.Dirs) == 0 && len(prev) > 0 {
				app.UI.Infof("it has no dirs: switch a repository to it with mitool github use %s", acc.Name)
			}
			app.UI.Infof("next: mitool apply (creates the key and adds it to GitHub with gh, logged in as %s)", acc.User)
			return nil
		},
	}
	add.Flags().StringVarP(&group, "group", "g", "main", "group (groups/<name>.yaml) to add the account to")
	add.Flags().StringVar(&acc.User, "user", "", "GitHub login")
	add.Flags().StringVar(&acc.Email, "email", "", "commit email")
	add.Flags().StringVar(&acc.Author, "author", "", "commit author name (default: the login)")
	add.Flags().StringVar(&acc.Key, "key", "", "private key to use, e.g. an existing ~/.ssh/id_ed25519 (default: ~/.ssh/id_ed25519_mitool_<name>)")
	add.Flags().BoolVar(&acc.Default, "default", false, "use this account for github.com and as the global git identity")
	add.Flags().StringSliceVar(&acc.Dirs, "dir", nil, "use this account for repositories under this directory (repeatable)")

	ls := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List GitHub accounts",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := app.openState()
			if err != nil {
				return err
			}
			accs := st.GitHub()
			if len(accs) == 0 {
				app.UI.Println("no GitHub accounts; add one with mitool github add <name>")
				return nil
			}
			rows := make([][]string, 0, len(accs))
			for _, a := range accs {
				where := strings.Join(a.Dirs, " ")
				if ghres.Host(st, a.GitHubAccount) == "github.com" {
					where = "everywhere else"
				}
				host := "github-" + a.Name
				if ghres.Host(st, a.GitHubAccount) == "github.com" {
					host = "github.com, " + host
				}
				rows = append(rows, []string{a.Name, a.User, a.Email, host, a.KeyPath(), where})
			}
			app.UI.Table([]string{"NAME", "LOGIN", "EMAIL", "HOST", "KEY", "USED IN"}, rows)
			return nil
		},
	}
	use := &cobra.Command{
		Use:               "use <name>",
		Short:             "Use an account in the current repository (identity + origin remote)",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			return githubUse(cmd.Context(), app, args[0])
		},
	}
	cmd.AddCommand(add, ls, use)
	return cmd
}

// githubUse points the current repository at the account: local identity and
// an origin URL through the account's ssh host.
func githubUse(ctx context.Context, app *App, name string) error {
	st, err := app.openState()
	if err != nil {
		return err
	}
	acc, ok := st.FindGitHub(name)
	if !ok {
		return fmt.Errorf("no github account %s (see mitool github ls)", name)
	}
	host := ghres.Host(st, acc.GitHubAccount)
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	git := func(args ...string) (string, error) {
		return sys.Output(ctx, app.Sys, sys.Cmd{Name: "git", Args: args, Dir: cwd})
	}
	if _, err := git("rev-parse", "--git-dir"); err != nil {
		return fmt.Errorf("not inside a git repository")
	}
	for _, kv := range [][2]string{{"user.name", acc.AuthorName()}, {"user.email", acc.Email}} {
		if _, err := git("config", "--local", kv[0], kv[1]); err != nil {
			return err
		}
	}
	origin, err := git("remote", "get-url", "origin")
	if err != nil {
		app.UI.Printf("commits here are now by %s <%s> (no origin remote to update)\n", acc.AuthorName(), acc.Email)
		return nil
	}
	newURL, ok := ghres.RewriteRemote(origin, host)
	if !ok {
		app.UI.Printf("commits here are now by %s <%s>; origin %s is not on GitHub, left unchanged\n", acc.AuthorName(), acc.Email, origin)
		return nil
	}
	if newURL != origin {
		if _, err := git("remote", "set-url", "origin", newURL); err != nil {
			return err
		}
	}
	app.UI.Printf("using %s: commits by %s <%s>, origin %s\n", acc.Name, acc.AuthorName(), acc.Email, newURL)
	return nil
}
