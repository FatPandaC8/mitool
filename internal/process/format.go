package process

import (
	"fmt"
	"io"
	"text/tabwriter"
	"time"
)

// FormatTable writes a human-readable table of processes to w.
// If showCPU is false, the CPU% column is omitted.
func FormatTable(w io.Writer, procs []ProcessInfo, showCPU bool) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)

	if showCPU {
		fmt.Fprintln(tw, "PID\tNAME\tUSER\tCPU%\tMEM%\tMEMRSS\tSTATE\tELAPSED")
	} else {
		fmt.Fprintln(tw, "PID\tNAME\tUSER\tMEM%\tMEMRSS\tSTATE\tELAPSED")
	}

	for _, p := range procs {
		if showCPU {
			fmt.Fprintf(tw, "%d\t%s\t%s\t%.1f\t%.1f\t%s\t%s\t%s\n",
				p.PID,
				truncate(p.Name, 16),
				truncate(p.User, 12),
				p.CPUPercent,
				p.MemoryPct,
				humanBytes(p.MemoryRSS),
				p.State,
				humanDuration(p.Elapsed),
			)
		} else {
			fmt.Fprintf(tw, "%d\t%s\t%s\t%.1f\t%s\t%s\t%s\n",
				p.PID,
				truncate(p.Name, 16),
				truncate(p.User, 12),
				p.MemoryPct,
				humanBytes(p.MemoryRSS),
				p.State,
				humanDuration(p.Elapsed),
			)
		}
	}
	tw.Flush()
}

// humanBytes converts bytes to a human-readable string.
func humanBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f%ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// humanDuration formats a duration in a compact human-readable way.
func humanDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	h := int(d.Hours())
	m := int(d.Minutes()) % 60
	s := int(d.Seconds()) % 60
	if h > 0 {
		return fmt.Sprintf("%dh%02dm", h, m)
	}
	if m > 0 {
		return fmt.Sprintf("%dm%02ds", m, s)
	}
	return fmt.Sprintf("%ds", s)
}

// truncate clips s to maxLen runes, appending "…" if clipped.
func truncate(s string, maxLen int) string {
	runes := []rune(s)
	if len(runes) <= maxLen {
		return s
	}
	return string(runes[:maxLen-1]) + "…"
}
