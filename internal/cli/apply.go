package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/resource/dotfile"
	"github.com/FatPandaC8/mitool/internal/state"
)

func buildPlan(app *App, st *state.State) reconcile.Plan {
	var p reconcile.Plan
	p.Add(dotfile.Plan(st, app.Paths.Home))
	p.Sort()
	return p
}

func renderPlan(w io.Writer, p reconcile.Plan) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	var phase reconcile.Phase
	for _, a := range p.Actions {
		if a.Phase != phase {
			phase = a.Phase
			fmt.Fprintf(tw, "%s:\n", phase)
		}
		mark := "+"
		detail := a.Summary
		if a.Replaces != "" {
			mark = "~"
			detail += " (backs up " + a.Replaces + ")"
		}
		if a.Sudo {
			detail += " [sudo]"
		}
		fmt.Fprintf(tw, "  %s %s\t%s\n", mark, a.Subject, detail)
	}
	if len(p.Problems) > 0 {
		fmt.Fprintf(tw, "cannot be fixed by apply:\n")
		for _, pr := range p.Problems {
			fmt.Fprintf(tw, "  ! %s\t%s\n", pr.Subject, pr.Msg)
		}
	}
	_ = tw.Flush()
}

func newPlanCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "plan",
		Short: "Show what apply would change (changes nothing)",
		Long: `Compare this machine with the state repo and list the changes apply would
make. Exit status: 0 nothing to do, 2 changes pending, 1 problems.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := app.openState()
			if err != nil {
				return err
			}
			p := buildPlan(app, st)
			if p.Empty() {
				app.UI.Printf("nothing to do: this machine matches the state repo\n")
				return nil
			}
			renderPlan(app.UI.Out, p)
			if len(p.Problems) > 0 {
				return &ExitCodeError{Code: ExitError, Err: errSilent}
			}
			return &ExitCodeError{Code: ExitDrift, Err: errSilent}
		},
	}
}

func newApplyCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "apply",
		Short: "Make this machine match the state repo (shows the plan, asks once)",
		Long: `Show the plan, ask once, then make the changes. apply only adds and fixes:
it never uninstalls anything, and whatever it replaces is moved to
~/.local/state/mitool/backup/<time>/ first. A failed change does not stop
the others; a summary follows and everything is written to
~/.local/state/mitool/journal.log.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			st, err := app.openState()
			if err != nil {
				return err
			}
			return runApply(cmd.Context(), app, st)
		},
	}
}

func runApply(ctx context.Context, app *App, st *state.State) error {
	p := buildPlan(app, st)
	if p.Empty() {
		app.UI.Printf("nothing to do: this machine matches the state repo\n")
		return nil
	}
	renderPlan(app.UI.Out, p)
	if len(p.Actions) == 0 {
		return &ExitCodeError{Code: ExitError, Err: errors.New("nothing apply can fix; see the problems above")}
	}
	if err := app.confirm(fmt.Sprintf("Apply %d change(s)?", len(p.Actions))); err != nil {
		return err
	}
	env := app.reconcileEnv()
	env.Journal.Log("apply", "-", fmt.Sprintf("start: %d actions", len(p.Actions)))
	results := reconcile.Execute(ctx, p, env, nil)
	var failed []string
	for _, r := range results {
		if r.Err != nil {
			failed = append(failed, r.Action.Subject)
			app.UI.Printf("  FAIL %s: %v\n", r.Action.Subject, r.Err)
		} else {
			app.UI.Printf("  ok   %s: %s\n", r.Action.Subject, r.Action.Summary)
		}
	}
	env.Journal.Log("apply", "-", fmt.Sprintf("done: %d ok, %d failed", len(results)-len(failed), len(failed)))
	if exists(env.Backup.Root) {
		app.UI.Infof("replaced files were moved to %s", app.short(env.Backup.Root))
	}
	switch {
	case len(failed) > 0:
		return &ExitCodeError{Code: ExitError, Err: fmt.Errorf("%d of %d changes failed: %s (journal: %s)",
			len(failed), len(results), strings.Join(failed, ", "), app.short(env.Journal.Path))}
	case len(p.Problems) > 0:
		return &ExitCodeError{Code: ExitError, Err: errors.New("applied, but some problems need you; see above")}
	}
	app.UI.Printf("done: %d change(s) applied\n", len(results))
	return nil
}
