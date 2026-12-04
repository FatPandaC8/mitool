// Package process lists individual processes and terminates them safely.
package process

import (
	"fmt"
	"time"

	"github.com/FatPandaC8/mitool/internal/procfs"
)

// ListOptions controls which processes are returned and in what order.
type ListOptions struct {
	FilterName        string        // substring match on process name (empty = all)
	FilterPID         int           // exact PID match (0 = all)
	SortBy            string        // "cpu", "mem", "pid" (default "pid")
	NoCPU             bool          // skip CPU sampling (faster)
	CPUSampleInterval time.Duration // default 200ms
}

// ListProcesses scans /proc. Unless NoCPU is set it samples CPU time twice,
// CPUSampleInterval apart, which delays the call by that interval.
func ListProcesses(fs procfs.FS, opts ListOptions) ([]ProcessInfo, error) {
	if opts.CPUSampleInterval == 0 {
		opts.CPUSampleInterval = 200 * time.Millisecond
	}
	pids, err := fs.PIDs()
	if err != nil {
		return nil, err
	}
	var first map[int]CPUSample
	if !opts.NoCPU {
		first = SampleAll(fs, pids)
		time.Sleep(opts.CPUSampleInterval)
	}
	sys, err := fs.SystemStat()
	if err != nil {
		return nil, err
	}
	mem, err := fs.MemInfo()
	if err != nil {
		return nil, err
	}
	now := time.Now()
	results := make([]ProcessInfo, 0, len(pids))
	for _, pid := range pids {
		info, err := get(fs, pid, sys.BootTime, mem, now)
		if err != nil {
			continue // exited while we were looking
		}
		if !opts.NoCPU {
			if s1, ok := first[pid]; ok {
				if st, err := fs.Stat(pid); err == nil {
					info.CPUPercent = CPUPercent(s1, CPUSample{TotalTicks: st.UTime + st.STime, Wall: now})
				}
			}
		}
		results = append(results, info)
	}
	results = filterProcesses(results, opts)
	sortProcesses(results, opts.SortBy)
	return results, nil
}

// GetProcess returns one process.
func GetProcess(fs procfs.FS, pid int) (ProcessInfo, error) {
	sys, err := fs.SystemStat()
	if err != nil {
		return ProcessInfo{}, err
	}
	mem, err := fs.MemInfo()
	if err != nil {
		return ProcessInfo{}, err
	}
	info, err := get(fs, pid, sys.BootTime, mem, time.Now())
	if err != nil {
		return ProcessInfo{}, fmt.Errorf("pid %d does not exist", pid)
	}
	return info, nil
}

func get(fs procfs.FS, pid int, boot time.Time, mem procfs.MemInfo, now time.Time) (ProcessInfo, error) {
	st, err := fs.Stat(pid)
	if err != nil {
		return ProcessInfo{}, err
	}
	status, err := fs.Status(pid)
	if err != nil {
		return ProcessInfo{}, err
	}
	rss := status.RSSKB * 1024
	return ProcessInfo{
		PID:       pid,
		Name:      st.Comm,
		User:      procfs.UserName(status.UID),
		State:     expandState(st.State),
		MemoryRSS: rss,
		MemoryPct: float64(status.RSSKB) / float64(mem.TotalKB) * 100,
		Elapsed:   procfs.Elapsed(st.StartTime, boot, now),
	}, nil
}

// expandState turns the one-letter /proc state into a word.
func expandState(s string) string {
	switch s {
	case "R":
		return "running"
	case "S":
		return "sleeping"
	case "D":
		return "disk-wait"
	case "Z":
		return "zombie"
	case "T":
		return "stopped"
	case "t":
		return "tracing"
	case "I":
		return "idle"
	case "X":
		return "dead"
	}
	return s
}
