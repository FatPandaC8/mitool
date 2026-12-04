package cli

import (
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/resource/dotfile"
	"github.com/FatPandaC8/mitool/internal/ui"
)

func newDotfilesCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "dotfiles",
		Aliases: []string{"dot"},
		Short:   "Keep dotfiles in the state repo (symlinked back into ~)",
	}
	cmd.AddCommand(newDotfilesAddCmd(app), newDotfilesRmCmd(app), newDotfilesLsCmd(app))
	return cmd
}

func newDotfilesAddCmd(app *App) *cobra.Command {
	var group string
	c := &cobra.Command{
		Use:   "add <PATH>...",
		Short: "Move files or directories into the state repo and link them back",
		Long: `Move each file or directory into the state repo and leave a symlink in its
place. The original is also copied to the backup first.

Private keys and credential stores are refused. Other files are scanned for
tokens and passwords; if something looks like a secret it is shown
(redacted) and you must type "yes" to add it anyway.

Adding a managed file again after an app replaced its symlink with a real
file takes this machine's version into the repo (after asking).`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := app.openState()
			if err != nil {
				return err
			}
			b := reconcile.NewBackup(app.Paths.StateDir, app.Paths.Home, time.Now())
			var errs []error
			added := 0
			for _, arg := range args {
				c, err := addDotfile(app, st, b, arg, group)
				if errors.Is(err, ui.ErrAborted) || errors.Is(err, ui.ErrNotInteractive) {
					if p, err := app.homePathArg(arg); err == nil {
						arg = p
					}
					app.UI.Infof("skipped %s", arg)
					errs = append(errs, err)
					continue
				}
				if err != nil {
					app.UI.Warnf("%v", err)
					errs = append(errs, err)
					continue
				}
				added++
				app.UI.Printf("managed %s\n", c.Path)
				if st, err = app.openState(); err != nil { // reload: the manifest changed
					return err
				}
			}
			if added > 0 {
				app.UI.Infof("save it off this machine: %s", app.commitHint(st.Repo.Root))
			}
			if len(errs) > 0 {
				return errSilent
			}
			return nil
		},
	}
	c.Flags().StringVarP(&group, "group", "g", "main", "group (groups/<name>.yaml) to list the dotfile in")
	return c
}

func managedCompletion(app *App) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
		st, err := app.openState()
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		var out []string
		for _, d := range st.Dotfiles() {
			out = append(out, d.Path+"\t"+d.Group)
		}
		return out, cobra.ShellCompDirectiveNoFileComp
	}
}

func newDotfilesRmCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "rm <PATH>...",
		Short: "Stop managing dotfiles (they become regular files again)",
		Long: `Stop managing each dotfile: the symlink is replaced by a regular copy of the
file, the repo's copy moves to the backup (git history keeps it as well),
and the entry leaves the manifest. Asks first.`,
		Args:              cobra.MinimumNArgs(1),
		ValidArgsFunction: managedCompletion(app),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := app.openState()
			if err != nil {
				return err
			}
			b := reconcile.NewBackup(app.Paths.StateDir, app.Paths.Home, time.Now())
			for _, arg := range args {
				p, err := app.homePathArg(arg)
				if err != nil {
					return err
				}
				e, ok := st.FindDotfile(p)
				if !ok {
					return fmt.Errorf("%s is not managed; see `mitool dotfiles ls`", p)
				}
				if err := app.confirm(fmt.Sprintf("Stop managing %s? It becomes a regular file again and the repo copy moves to the backup.", p)); err != nil {
					return err
				}
				if err := dotfile.Release(st, b, dotfile.Inspect(st.Repo, app.Paths.Home, e)); err != nil {
					return err
				}
				app.journal().Log("dotfiles rm", p, "no longer managed")
				app.UI.Printf("%s is a regular file again\n", p)
				if st, err = app.openState(); err != nil {
					return err
				}
			}
			app.UI.Infof("save it off this machine: %s", app.commitHint(st.Repo.Root))
			return nil
		},
	}
}

func newDotfilesLsCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "ls",
		Short: "List managed dotfiles and whether each is linked",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := app.openState()
			if err != nil {
				return err
			}
			all := dotfile.InspectAll(st, app.Paths.Home)
			if len(all) == 0 {
				app.UI.Infof("no dotfiles managed yet: mitool dotfiles add <path>")
				return nil
			}
			rows := make([][]string, 0, len(all))
			for _, s := range all {
				rows = append(rows, []string{s.Path, s.Group, s.Describe()})
			}
			app.UI.Table([]string{"PATH", "GROUP", "STATUS"}, rows)
			return nil
		},
	}
}
