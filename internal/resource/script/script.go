// Package script runs the state repo's escape-hatch scripts: a check that
// says whether the work is done, and the commands that do it.
package script

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// CheckTimeout bounds one check: checks must be quick and change nothing.
var CheckTimeout = 30 * time.Second

// Runner runs scripts with bash from the state repo's directory.
type Runner struct {
	Sys  sys.Runner
	Root string // the state repo
}

func (r Runner) cmd(body string, interactive bool) sys.Cmd {
	return sys.Cmd{Name: "bash", Args: []string{"-eo", "pipefail", "-c", body}, Dir: r.Root,
		Env: []string{"MITOOL_STATE=" + r.Root}, Interactive: interactive}
}

// Done runs the check: true when it exits 0. An error means the check
// could not run at all (or timed out).
func (r Runner) Done(ctx context.Context, sc state.Script) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, CheckTimeout)
	defer cancel()
	_, err := r.Sys.Run(ctx, r.cmd(sc.Check, false))
	if err == nil {
		return true, nil
	}
	if ctx.Err() != nil {
		return false, fmt.Errorf("check of %s took longer than %s", sc.Name, CheckTimeout)
	}
	if _, ok := sys.IsExit(err); ok {
		return false, nil
	}
	return false, err
}

// Status is a script's state on this machine.
type Status struct {
	state.ScriptEntry
	Done bool
	Err  error
}

// Inspect runs every check.
func (r Runner) Inspect(ctx context.Context, st *state.State) []Status {
	var out []Status
	for _, sc := range st.Scripts() {
		done, err := r.Done(ctx, sc.Script)
		out = append(out, Status{ScriptEntry: sc, Done: done, Err: err})
	}
	return out
}

// Plan returns one action per script whose check fails, in order.
func (r Runner) Plan(ctx context.Context, st *state.State) reconcile.Plan {
	var p reconcile.Plan
	for _, s := range r.Inspect(ctx, st) {
		switch {
		case s.Err != nil:
			p.Problems = append(p.Problems, reconcile.Problem{Subject: "script " + s.Name, Msg: s.Err.Error()})
		case !s.Done:
			sc := s.Script
			p.Actions = append(p.Actions, reconcile.Action{Phase: reconcile.PhaseScripts, Subject: "script " + sc.Name,
				Summary: "run (" + firstLine(sc.Apply) + ")", Do: func(ctx context.Context, env *reconcile.Env) error { return r.apply(ctx, sc) }})
		}
	}
	return p
}

// apply runs the script, then its check again: a script whose check still
// fails did not do its job.
func (r Runner) apply(ctx context.Context, sc state.Script) error {
	if _, err := r.Sys.Run(ctx, r.cmd(sc.Apply, true)); err != nil {
		return err
	}
	done, err := r.Done(ctx, sc)
	if err != nil {
		return err
	}
	if !done {
		return errors.New("it ran, but its check still fails")
	}
	return nil
}

func firstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		l = strings.TrimSpace(l)
		if l != "" && !strings.HasPrefix(l, "#") {
			if len(l) > 60 {
				l = l[:57] + "..."
			}
			return l
		}
	}
	return "…"
}
