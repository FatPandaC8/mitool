// Package check is the engine behind `mitool doctor`: checks produce
// results with a status, and the worst status decides the exit code.
package check

import "context"

// Status of a result, in increasing severity.
type Status int

// Statuses.
const (
	OK    Status = iota
	Warn         // worth knowing, nothing is broken
	Drift        // the machine differs from the state repo
	Fail         // broken
)

func (s Status) String() string {
	return [...]string{"ok", "warn", "drift", "FAIL"}[s]
}

// Result is one finding.
type Result struct {
	Status Status
	Name   string
	Detail string
	Hint   string // a command or step that resolves it
}

// Check produces results. A check may return several (one per dotfile).
type Check struct {
	Name string
	Run  func(ctx context.Context) []Result
}

// Run runs checks in order.
func Run(ctx context.Context, checks []Check) []Result {
	var out []Result
	for _, c := range checks {
		out = append(out, c.Run(ctx)...)
	}
	return out
}

// Worst returns the most severe status.
func Worst(rs []Result) Status {
	w := OK
	for _, r := range rs {
		if r.Status > w {
			w = r.Status
		}
	}
	return w
}
