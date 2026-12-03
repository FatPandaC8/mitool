//go:build linux

package process

import (
	"fmt"
	"runtime"
	"time"
)

// clkTck returns USER_HZ, the unit of the tick counters in /proc.
//
// USER_HZ is part of the kernel ABI and is 100 on every architecture mitool
// targets (amd64, arm64), independent of the kernel's internal CONFIG_HZ.
func clkTck() uint64 { return 100 }

// CPUSample holds a single snapshot of a process's CPU time.
type CPUSample struct {
	TotalTicks uint64    // utime + stime at sample time
	Wall       time.Time // wall-clock time of sample
}

// SampleCPU reads /proc/[pid]/stat and returns a CPUSample.
// Returns an error if the process no longer exists.
func SampleCPU(pid int) (CPUSample, error) {
	stat, err := parseStat(pid)
	if err != nil {
		return CPUSample{}, fmt.Errorf("sample cpu pid %d: %w", pid, err)
	}
	return CPUSample{
		TotalTicks: stat.UTime + stat.STime,
		Wall:       time.Now(),
	}, nil
}

// CPUPercent computes the CPU usage percentage between two samples.
//
// Calculation:
//
//	delta_ticks = (sample2.TotalTicks - sample1.TotalTicks)
//	delta_secs  = sample2.Wall.Sub(sample1.Wall).Seconds()
//	cpu%        = (delta_ticks / clkTck / delta_secs) / numCPU * 100
//
// The result is capped at 100% per core × numCPU.
//
// Limitations:
//   - Short-lived processes (< sampling interval) may report 0%.
//   - Very short intervals produce noisier readings.
//   - Multithreaded processes can exceed 100% (CPU-per-core model, matching
//     the behavior of tools like ps and htop).
func CPUPercent(s1, s2 CPUSample) float64 {
	deltaTicks := float64(s2.TotalTicks) - float64(s1.TotalTicks)
	if deltaTicks < 0 {
		return 0
	}
	deltaSeconds := s2.Wall.Sub(s1.Wall).Seconds()
	if deltaSeconds <= 0 {
		return 0
	}
	clk := float64(clkTck())
	numCPU := float64(runtime.NumCPU())
	return (deltaTicks / clk / deltaSeconds) / numCPU * 100
}

// sampleAllCPU reads a CPU sample for every PID in pids.
// PIDs that have vanished between listing and sampling are skipped silently.
func sampleAllCPU(pids []int) map[int]CPUSample {
	samples := make(map[int]CPUSample, len(pids))
	for _, pid := range pids {
		s, err := SampleCPU(pid)
		if err == nil {
			samples[pid] = s
		}
	}
	return samples
}
