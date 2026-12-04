package process

import (
	"runtime"
	"time"

	"github.com/FatPandaC8/mitool/internal/procfs"
)

// CPUSample is one snapshot of a process's CPU time.
type CPUSample struct {
	TotalTicks uint64    // utime + stime
	Wall       time.Time // when the sample was taken
}

// CPUPercent computes CPU usage between two samples as a share of the whole
// machine (all cores = 100%), like the summary line of top.
//
//	cpu% = delta_ticks / USER_HZ / delta_seconds / numCPU * 100
func CPUPercent(s1, s2 CPUSample) float64 {
	deltaTicks := float64(s2.TotalTicks) - float64(s1.TotalTicks)
	if deltaTicks < 0 {
		return 0
	}
	deltaSeconds := s2.Wall.Sub(s1.Wall).Seconds()
	if deltaSeconds <= 0 {
		return 0
	}
	return deltaTicks / procfs.UserHZ / deltaSeconds / float64(runtime.NumCPU()) * 100
}

// SampleAll reads a CPU sample for every PID. Vanished PIDs are skipped.
func SampleAll(fs procfs.FS, pids []int) map[int]CPUSample {
	now := time.Now()
	out := make(map[int]CPUSample, len(pids))
	for _, pid := range pids {
		if st, err := fs.Stat(pid); err == nil {
			out[pid] = CPUSample{TotalTicks: st.UTime + st.STime, Wall: now}
		}
	}
	return out
}
