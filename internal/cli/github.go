package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/github"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func (a *App) githubManager() *github.Manager {
	return &github.Manager{
		Home:         a.Paths.Home,
		AccountsFile: filepath.Join(a.Paths.ConfigDir, "accounts.yaml"),
		Sys:          a.Sys,
	}
}

func newGithubCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{Use: "github", Short: "Manage GitHub SSH accounts and git identity"}
	complete := func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		accs, _ := app.githubManager().List()
		names := make([]string, 0, len(accs))
		for _, a := range accs {
			names = append(names, a.Name)
		}
		return names, cobra.ShellCompDirectiveNoFileComp
	}

	add := &cobra.Command{
		Use:   "add <name>",
		Short: "Create an SSH key and ssh config entry for a GitHub account",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := github.ValidateName(args[0]); err != nil {
				return err
			}
			user, err := app.UI.Ask("GitHub username", "")
			if err != nil {
				return err
			}
			email, err := app.UI.Ask("Email", "")
			if err != nil {
				return err
			}
			if user == "" || email == "" {
				return fmt.Errorf("username and email are required")
			}
			pub, err := app.githubManager().Add(cmd.Context(), github.Account{Name: args[0], Username: user, Email: email})
			if err != nil {
				return err
			}
			app.UI.Printf("account %s saved\n\nAdd this public key on GitHub → Settings → SSH keys:\n\n%s", args[0], pub)
			return nil
		},
	}
	rm := &cobra.Command{
		Use:               "rm <name>",
		Aliases:           []string{"remove"},
		Short:             "Forget an account and remove its ssh config entry (keys are kept)",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			m := app.githubManager()
			if _, err := m.Get(args[0]); err != nil {
				return err
			}
			if err := app.confirm(fmt.Sprintf("Remove account %q and its ssh config entry?", args[0])); err != nil {
				return err
			}
			acc, err := m.Remove(args[0])
			if err != nil {
				return err
			}
			app.UI.Printf("removed %s; key files kept: %s{,.pub}\n", acc.Name, acc.KeyPath)
			return nil
		},
	}
	ls := &cobra.Command{
		Use:     "ls",
		Aliases: []string{"list"},
		Short:   "List accounts",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			accs, err := app.githubManager().List()
			if err != nil {
				return err
			}
			if len(accs) == 0 {
				app.UI.Println("no accounts yet; add one with `mitool github add <name>`")
				return nil
			}
			rows := make([][]string, 0, len(accs))
			for _, a := range accs {
				rows = append(rows, []string{a.Name, a.Username, a.Email, a.Host, a.KeyPath})
			}
			app.UI.Table([]string{"NAME", "USERNAME", "EMAIL", "HOST", "KEY"}, rows)
			return nil
		},
	}
	test := &cobra.Command{
		Use:               "test <name>",
		Short:             "Check that GitHub accepts the account's SSH key",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			greeting, err := app.githubManager().Test(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			app.UI.Println(greeting)
			return nil
		},
	}
	use := &cobra.Command{
		Use:               "use <name>",
		Short:             "Use an account in the current repo (git identity + origin remote)",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: complete,
		RunE: func(cmd *cobra.Command, args []string) error {
			return githubUse(cmd.Context(), app, args[0])
		},
	}
	cmd.AddCommand(add, rm, ls, test, use)
	return cmd
}

// githubUse points the current repository at the account: local identity and
// an origin URL that goes through the account's ssh host alias. It handles
// https remotes and remotes already using another account's alias.
func githubUse(ctx context.Context, app *App, name string) error {
	acc, err := app.githubManager().Get(name)
	if err != nil {
		return err
	}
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
	if _, err := git("config", "--local", "user.name", acc.Username); err != nil {
		return err
	}
	if _, err := git("config", "--local", "user.email", acc.Email); err != nil {
		return err
	}
	origin, err := git("remote", "get-url", "origin")
	if err != nil {
		app.UI.Printf("using %s for commits (no origin remote to update)\n", acc.Name)
		return nil
	}
	newURL, ok := rewriteRemote(origin, acc.Host)
	if !ok {
		app.UI.Printf("using %s for commits; origin %s is not a GitHub remote, left unchanged\n", acc.Name, origin)
		return nil
	}
	if newURL != origin {
		if _, err := git("remote", "set-url", "origin", newURL); err != nil {
			return err
		}
	}
	app.UI.Printf("using %s: commits as %s <%s>, origin %s\n", acc.Name, acc.Username, acc.Email, newURL)
	return nil
}

// rewriteRemote converts a GitHub remote (https, ssh, or an existing mitool
// alias) into git@<host>:owner/repo.git.
func rewriteRemote(url, host string) (string, bool) {
	var path string
	switch {
	case strings.HasPrefix(url, "https://github.com/"):
		path = strings.TrimPrefix(url, "https://github.com/")
	case strings.HasPrefix(url, "git@github.com:"):
		path = strings.TrimPrefix(url, "git@github.com:")
	case strings.HasPrefix(url, "ssh://git@github.com/"):
		path = strings.TrimPrefix(url, "ssh://git@github.com/")
	case strings.HasPrefix(url, "git@github-") && strings.Contains(url, ":"):
		path = url[strings.Index(url, ":")+1:]
	default:
		return "", false
	}
	path = strings.TrimSuffix(path, "/")
	if !strings.HasSuffix(path, ".git") {
		path += ".git"
	}
	return "git@" + host + ":" + path, true
}
