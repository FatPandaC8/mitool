package cli

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/config"
)

func newInitCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "init",
		Short: "Create mitool's config file (safe to run again)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			path := app.Paths.ConfigFile
			if _, err := os.Stat(path); err == nil {
				app.UI.Printf("config already exists: %s\n", path)
				return nil
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
			if err := config.Save(path, config.Default()); err != nil {
				return err
			}
			app.UI.Printf("created %s\n", path)
			return nil
		},
	}
}
