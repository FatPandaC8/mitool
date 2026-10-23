//go:build linux

package process

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// ListOptions controls which processes are returned and in what order.
type ListOptions struct {
	FilterName        string        // substring match on process name (empty = all)
	FilterPID         int           // exact PID match (0 = all)
	SortBy            string        // "cpu", "mem", "pid" (default "pid")
	NoCPU             bool          // skip CPU sampling (faster)
	CPUSampleInterval time.Duration // how long between CPU samples (default 200ms)
}

// ListProcesses scans /proc for all running processes and returns them
// as a slice of ProcessInfo, optionally filtered and sorted per opts.
//
// When NoCPU is false (the default), two samples separated by
// CPUSampleInterval are taken to calculate CPU%. This adds a latency equal
// to CPUSampleInterval (default 200ms) to every call.
func ListProcesses(opts ListOptions) ([]ProcessInfo, error) {
	if opts.CPUSampleInterval == 0 {
		opts.CPUSampleInterval = 200 * time.Millisecond
	}
	if opts.SortBy == "" {
		opts.SortBy = "pid"
	}

	// Read all numeric entries under /proc — each is a PID.
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, fmt.Errorf("process: list /proc: %w", err)
	}

	pids := make([]int, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(e.Name())
		if err != nil {
			continue // not a PID directory
		}
		pids = append(pids, pid)
	}

	// Take first CPU samples before sleeping, so we can batch the wait.
	var first map[int]CPUSample
	if !opts.NoCPU {
		first = sampleAllCPU(pids)
		time.Sleep(opts.CPUSampleInterval)
	}

	bootTime, err := readBootTime()
	if err != nil {
		return nil, err
	}
	memInfo, err := ReadMemInfo()
	if err != nil {
		return nil, err
	}

	clk := clkTck()
	results := make([]ProcessInfo, 0, len(pids))

	for _, pid := range pids {
		stat, err := parseStat(pid)
		if err != nil {
			// Process may have exited between listing and reading — skip.
			continue
		}

		rss := readProcessRSS(pid)

		var cpuPct float64
		if !opts.NoCPU {
			s2, err := SampleCPU(pid)
			if err == nil {
				if s1, ok := first[pid]; ok {
					cpuPct = CPUPercent(s1, s2)
				}
			}
		}

		var memPct float64
		if memInfo.TotalKB > 0 {
			memPct = float64(rss) / float64(memInfo.TotalKB*1024) * 100
		}

		elapsed := processElapsed(stat.StartTime, bootTime, clk)

		info := ProcessInfo{
			PID:        pid,
			Name:       stat.Comm,
			User:       processOwner(pid),
			State:      expandState(stat.State),
			CPUPercent: cpuPct,
			MemoryRSS:  rss,
			MemoryPct:  memPct,
			Elapsed:    elapsed,
		}

		results = append(results, info)
	}

	results = filterProcesses(results, opts)
	sortProcesses(results, opts.SortBy)
	return results, nil
}

// expandState converts the single-character /proc state to a human-readable string.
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
	default:
		return s
	}
}

// GetProcess returns a single ProcessInfo for the given PID.
// Returns an error if the PID does not exist.
func GetProcess(pid int) (ProcessInfo, error) {
	path := filepath.Join("/proc", strconv.Itoa(pid), "stat")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return ProcessInfo{}, fmt.Errorf("process: pid %d does not exist", pid)
	}

	stat, err := parseStat(pid)
	if err != nil {
		return ProcessInfo{}, err
	}

	bootTime, _ := readBootTime()
	clk := clkTck()
	elapsed := processElapsed(stat.StartTime, bootTime, clk)
	rss := readProcessRSS(pid)

	return ProcessInfo{
		PID:       pid,
		Name:      stat.Comm,
		User:      processOwner(pid),
		State:     expandState(stat.State),
		MemoryRSS: rss,
		Elapsed:   elapsed,
	}, nil
}
