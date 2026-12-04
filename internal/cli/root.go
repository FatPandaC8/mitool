package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
	"github.com/FatPandaC8/mitool/internal/version"
)

// NewRoot builds the command tree around app.
func NewRoot(app *App) *cobra.Command {
	var verbose bool
	root := &cobra.Command{
		Use:   "mitool",
		Short: "Keep a personal Debian-based machine reproducible, plus a few daily tools",
		Long: `mitool records what your machine should look like in a git repo
(~/mitool-state), shows where the machine drifted from it, and rebuilds a
fresh install from it. It also ships a few everyday tools (top, port, note).`,
		Version:       version.Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, args []string) {
			app.UI.Verbose = verbose
		},
	}
	root.SetVersionTemplate(version.String() + "\n")
	root.PersistentFlags().BoolVarP(&verbose, "verbose", "v", false, "print every external command mitool runs")
	root.CompletionOptions.HiddenDefaultCmd = false

	root.AddGroup(
		&cobra.Group{ID: "state", Title: "Machine state:"},
		&cobra.Group{ID: "tools", Title: "Everyday tools:"},
		&cobra.Group{ID: "self", Title: "mitool itself:"},
	)
	add := func(group string, cmds ...*cobra.Command) {
		for _, c := range cmds {
			c.GroupID = group
			root.AddCommand(c)
		}
	}
	add("state", newInitCmd(app), newBootstrapCmd(app), newDotfilesCmd(app), newCaptureCmd(app), newDoctorCmd(app), newPlanCmd(app), newApplyCmd(app), newGithubCmd(app))
	add("tools", newNoteCmd(app), newTopCmd(app), newPortCmd(app), newProcessCmd(app))
	add("self", newVersionCmd(), newUpgradeCmd(app), newUninstallCmd(app))
	root.SetCompletionCommandGroupID("self")
	root.SetHelpCommandGroupID("self")
	return root
}

// Main runs mitool with os.Args and returns the process exit code.
func Main() int {
	u := ui.NewStd()
	paths, err := config.DefaultPaths()
	if err != nil {
		fmt.Fprintln(os.Stderr, "mitool:", err)
		return ExitError
	}
	app := &App{UI: u, Sys: &sys.Exec{Log: u.Debugf}, Paths: paths}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	root := NewRoot(app)
	err = root.ExecuteContext(ctx)
	return report(u, err)
}

func report(u *ui.UI, err error) int {
	if err == nil {
		return ExitOK
	}
	code := ExitError
	var ce *ExitCodeError
	if errors.As(err, &ce) {
		code = ce.Code
		err = ce.Err
	}
	switch {
	case err == nil || errors.Is(err, errSilent):
	case errors.Is(err, ui.ErrAborted):
		fmt.Fprintln(u.Err, "aborted, nothing changed")
	default:
		fmt.Fprintln(u.Err, "error:", err)
	}
	return code
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the mitool version",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, args []string) {
			fmt.Fprintln(cmd.OutOrStdout(), version.String())
		},
	}
}
