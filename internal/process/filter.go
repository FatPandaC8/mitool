package process

import (
	"sort"
	"strings"
	"time"
)

// ProcessInfo holds the information for a single process as surfaced to
// the CLI layer. All fields are safe to read without any OS access.
type ProcessInfo struct {
	PID        int
	Name       string
	User       string
	State      string
	CPUPercent float64
	MemoryRSS  uint64 // bytes
	MemoryPct  float64
	Elapsed    time.Duration
}

// filterProcesses returns only the entries matching opts.FilterName and
// opts.FilterPID. An empty/zero filter includes all processes.
func filterProcesses(procs []ProcessInfo, opts ListOptions) []ProcessInfo {
	if opts.FilterName == "" && opts.FilterPID == 0 {
		return procs
	}

	out := procs[:0] // reuse backing array without alloc
	for _, p := range procs {
		if opts.FilterPID != 0 && p.PID != opts.FilterPID {
			continue
		}
		if opts.FilterName != "" && !strings.Contains(
			strings.ToLower(p.Name),
			strings.ToLower(opts.FilterName),
		) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// sortProcesses sorts procs in-place by the given field.
// Valid values: "cpu" (descending), "mem" (descending), "pid" (ascending).
// Any unknown value falls back to "pid".
func sortProcesses(procs []ProcessInfo, by string) {
	switch by {
	case "cpu":
		sort.Slice(procs, func(i, j int) bool {
			return procs[i].CPUPercent > procs[j].CPUPercent
		})
	case "mem":
		sort.Slice(procs, func(i, j int) bool {
			return procs[i].MemoryRSS > procs[j].MemoryRSS
		})
	default: // "pid" or anything else
		sort.Slice(procs, func(i, j int) bool {
			return procs[i].PID < procs[j].PID
		})
	}
}
