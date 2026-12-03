package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/selfupdate"
	"github.com/FatPandaC8/mitool/internal/version"
)

func currentExe() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

func newUpgradeCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "upgrade",
		Short: "Replace this binary with the latest release (checksum-verified; asks first)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			u := &selfupdate.Updater{}
			latest, err := u.Latest(ctx)
			if err != nil {
				return err
			}
			current := version.Version
			if !version.IsDev() && !selfupdate.Newer(latest, current) {
				app.UI.Printf("mitool %s is up to date (latest release: %s)\n", current, latest)
				return nil
			}
			exe, err := currentExe()
			if err != nil {
				return err
			}
			q := fmt.Sprintf("Upgrade %s from %s to %s?", exe, current, latest)
			if version.IsDev() {
				q = fmt.Sprintf("This is a development build. Replace %s with release %s?", exe, latest)
			}
			if err := app.confirm(q); err != nil {
				return err
			}
			bin, err := u.Download(ctx, latest)
			if err != nil {
				return err
			}
			if err := selfupdate.Replace(exe, bin); err != nil {
				return err
			}
			app.UI.Printf("upgraded to %s (checksum verified)\n", latest)
			return nil
		},
	}
}

func newUninstallCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "uninstall",
		Short: "Remove the mitool binary and its shell completions (keeps your state repo)",
		Long: `Remove the mitool binary and the completion files the installer wrote.

Your state repo, config and ~/.local/state/mitool are kept on purpose:
managed dotfiles are symlinks into the state repo, so deleting it would break
them. To hand files back first, run ` + "`mitool dotfiles rm <path>`" + ` for each one.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			exe, err := currentExe()
			if err != nil {
				return err
			}
			targets := []string{exe}
			for _, f := range selfupdate.CompletionFiles(app.Paths.DataDir) {
				if _, err := os.Lstat(f); err == nil {
					targets = append(targets, f)
				}
			}
			app.UI.Println("This removes:")
			for _, t := range targets {
				app.UI.Printf("  %s\n", t)
			}
			cfg, _ := app.Config()
			app.UI.Println("and keeps:")
			app.UI.Printf("  %s (state repo)\n  %s\n  %s\n", cfg.State.Path, config.Contract(app.Paths.ConfigFile, app.Paths.Home), config.Contract(app.Paths.StateDir, app.Paths.Home))
			if err := app.confirm("Uninstall mitool?"); err != nil {
				return err
			}
			var errs []error
			for _, t := range targets {
				if err := os.Remove(t); err != nil && !errors.Is(err, os.ErrNotExist) {
					errs = append(errs, err)
				}
			}
			if err := errors.Join(errs...); err != nil {
				return err
			}
			app.UI.Println("mitool uninstalled")
			return nil
		},
	}
}
