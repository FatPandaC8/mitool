package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

func newBootstrapCmd(app *App) *cobra.Command {
	var path string
	cmd := &cobra.Command{
		Use:   "bootstrap <GIT-URL>",
		Short: "Restore this machine from your state repo (clone, then apply)",
		Long: `On a fresh install: clone your state repo (installing git first if needed,
after asking) and run apply, which shows the plan and asks once.

Running it again is safe: an existing clone is reused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			url := args[0]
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
