//go:build linux

package process

import (
	"bufio"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// parseStat parses /proc/[pid]/stat and returns a rawStat.
// The format has 52 fields; the comm field (field 2) may contain spaces and
// is wrapped in parentheses, so we handle it explicitly rather than
// splitting naively on whitespace.
func parseStat(pid int) (rawStat, error) {
	path := filepath.Join("/proc", strconv.Itoa(pid), "stat")
	data, err := os.ReadFile(path)
	if err != nil {
		return rawStat{}, err
	}
	return parseStatBytes(data)
}

// rawStat holds the fields from /proc/[pid]/stat that we care about.
type rawStat struct {
	PID       int
	Comm      string // process name without parentheses
	State     string
	UTime     uint64 // user-mode ticks
	STime     uint64 // kernel-mode ticks
	StartTime uint64 // ticks since system boot (field 22)
}

// parseStatBytes parses a /proc/[pid]/stat byte slice.
// Exported-by-value for testability without filesystem access.
func parseStatBytes(data []byte) (rawStat, error) {
	line := strings.TrimRight(string(data), "\n")

	// Find the last ')' which ends the comm field.
	commEnd := strings.LastIndex(line, ")")
	if commEnd == -1 {
		return rawStat{}, fmt.Errorf("process/stat: malformed stat line (no closing paren)")
	}

	commStart := strings.Index(line, "(")
	if commStart == -1 || commStart >= commEnd {
		return rawStat{}, fmt.Errorf("process/stat: malformed stat line (no opening paren)")
	}

	pidStr := strings.TrimSpace(line[:commStart])
	pid, err := strconv.Atoi(pidStr)
	if err != nil {
		return rawStat{}, fmt.Errorf("process/stat: parse pid %q: %w", pidStr, err)
	}

	comm := line[commStart+1 : commEnd]

	// Fields after ')' are space-separated, starting with state at index 0.
	rest := strings.TrimLeft(line[commEnd+1:], " ")
	fields := strings.Fields(rest)

	// We need at minimum 20 fields after ')' to reach starttime (field 22 in
	// the overall spec, index 19 in the post-comm slice).
	if len(fields) < 20 {
		return rawStat{}, fmt.Errorf("process/stat: too few fields (%d)", len(fields))
	}

	state := fields[0]

	// Relative field indices (after state):
	// utime  = field 14 overall → index 11 in fields (state is 0, then 10 more)
	// stime  = field 15 overall → index 12
	// starttime = field 22 overall → index 19
	utime, err := strconv.ParseUint(fields[11], 10, 64)
	if err != nil {
		return rawStat{}, fmt.Errorf("process/stat: parse utime: %w", err)
	}

	stime, err := strconv.ParseUint(fields[12], 10, 64)
	if err != nil {
		return rawStat{}, fmt.Errorf("process/stat: parse stime: %w", err)
	}

	startTime, err := strconv.ParseUint(fields[19], 10, 64)
	if err != nil {
		return rawStat{}, fmt.Errorf("process/stat: parse starttime: %w", err)
	}

	return rawStat{
		PID:       pid,
		Comm:      comm,
		State:     state,
		UTime:     utime,
		STime:     stime,
		StartTime: startTime,
	}, nil
}

// processOwner returns the username for a given PID by reading the uid
// from /proc/[pid]/status.
func processOwner(pid int) string {
	path := filepath.Join("/proc", strconv.Itoa(pid), "status")
	f, err := os.Open(path)
	if err != nil {
		return "?"
	}
	defer func() { _ = f.Close() }() // read-only

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "Uid:") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				break
			}
			u, err := user.LookupId(fields[1])
			if err != nil {
				return fields[1] // fall back to raw UID
			}
			return u.Username
		}
	}
	return "?"
}

// processElapsed returns how long a process has been running.
// startTimeTicks is field 22 of /proc/[pid]/stat (ticks since boot).
func processElapsed(startTimeTicks uint64, bootTime time.Time, clkTck uint64) time.Duration {
	startSecs := float64(startTimeTicks) / float64(clkTck)
	startTime := bootTime.Add(time.Duration(startSecs * float64(time.Second)))
	return time.Since(startTime).Round(time.Second)
}

// readBootTime reads /proc/stat to find the system boot timestamp.
func readBootTime() (time.Time, error) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return time.Time{}, fmt.Errorf("process: read /proc/stat: %w", err)
	}
	defer func() { _ = f.Close() }() // read-only

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "btime ") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				break
			}
			sec, err := strconv.ParseInt(fields[1], 10, 64)
			if err != nil {
				return time.Time{}, fmt.Errorf("process: parse btime: %w", err)
			}
			return time.Unix(sec, 0), nil
		}
	}
	return time.Time{}, fmt.Errorf("process: btime not found in /proc/stat")
}
