// Package procfs reads process, memory, CPU, cgroup and socket information
// from /proc. It is the shared lower layer of `process`, `port` and `top`.
//
// All readers take an FS so tests can point Root at a fixture directory.
package procfs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// UserHZ is the unit of the tick counters in /proc. It is part of the kernel
// ABI and is 100 on every architecture mitool targets.
const UserHZ = 100

// FS is a /proc mount.
type FS struct {
	Root string
}

// Default is the real /proc.
var Default = FS{Root: "/proc"}

func (fs FS) path(parts ...string) string {
	return filepath.Join(append([]string{fs.Root}, parts...)...)
}

func (fs FS) pidPath(pid int, parts ...string) string {
	return fs.path(append([]string{strconv.Itoa(pid)}, parts...)...)
}

// ErrNoProcess is returned when a PID does not exist (anymore).
var ErrNoProcess = errors.New("no such process")

func wrapPID(pid int, err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pid %d: %w", pid, ErrNoProcess)
	}
	return err
}

// PIDs lists every numeric entry of /proc.
func (fs FS) PIDs() ([]int, error) {
	entries, err := os.ReadDir(fs.Root)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", fs.Root, err)
	}
	pids := make([]int, 0, len(entries))
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil && pid > 0 {
			pids = append(pids, pid)
		}
	}
	return pids, nil
}

// Stat is the subset of /proc/<pid>/stat mitool uses.
type Stat struct {
	PID       int
	Comm      string
	State     string
	PPID      int
	UTime     uint64 // ticks in user mode
	STime     uint64 // ticks in kernel mode
	StartTime uint64 // ticks after boot
}

// Stat reads /proc/<pid>/stat.
func (fs FS) Stat(pid int) (Stat, error) {
	data, err := os.ReadFile(fs.pidPath(pid, "stat"))
	if err != nil {
		return Stat{}, wrapPID(pid, err)
	}
	return ParseStat(data)
}

// ParseStat parses a stat line. The comm field may contain spaces and
// parentheses, so it is delimited by the first '(' and the last ')'.
func ParseStat(data []byte) (Stat, error) {
	line := strings.TrimRight(string(data), "\n")
	open, close := strings.Index(line, "("), strings.LastIndex(line, ")")
	if open < 0 || close < open {
		return Stat{}, errors.New("malformed stat line")
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line[:open]))
	if err != nil {
		return Stat{}, fmt.Errorf("stat: parse pid: %w", err)
	}
	f := strings.Fields(line[close+1:])
	// After ')': 0 state, 1 ppid, … 11 utime, 12 stime, … 19 starttime.
	if len(f) < 20 {
		return Stat{}, fmt.Errorf("stat: too few fields (%d)", len(f))
	}
	num := func(i int) (uint64, error) { return strconv.ParseUint(f[i], 10, 64) }
	ppid, err := strconv.Atoi(f[1])
	if err != nil {
		return Stat{}, fmt.Errorf("stat: ppid: %w", err)
	}
	ut, err := num(11)
	if err != nil {
		return Stat{}, fmt.Errorf("stat: utime: %w", err)
	}
	st, err := num(12)
	if err != nil {
		return Stat{}, fmt.Errorf("stat: stime: %w", err)
	}
	start, err := num(19)
	if err != nil {
		return Stat{}, fmt.Errorf("stat: starttime: %w", err)
	}
	return Stat{PID: pid, Comm: line[open+1 : close], State: f[0], PPID: ppid, UTime: ut, STime: st, StartTime: start}, nil
}

// Status is the subset of /proc/<pid>/status mitool uses.
type Status struct {
	Name  string
	UID   int
	RSSKB uint64
}

// Status reads /proc/<pid>/status.
func (fs FS) Status(pid int) (Status, error) {
	data, err := os.ReadFile(fs.pidPath(pid, "status"))
	if err != nil {
		return Status{}, wrapPID(pid, err)
	}
	var s Status
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		key, val, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		fields := strings.Fields(val)
		if len(fields) == 0 {
			continue
		}
		switch key {
		case "Name":
			s.Name = strings.TrimSpace(val)
		case "Uid":
			s.UID, _ = strconv.Atoi(fields[0])
		case "VmRSS":
			s.RSSKB, _ = strconv.ParseUint(fields[0], 10, 64)
		}
	}
	return s, nil
}

// PSS returns the proportional set size of pid in bytes: shared pages are
// divided between the processes sharing them, so PSS values add up to real
// memory use. Reading another user's process needs root (os.ErrPermission).
func (fs FS) PSS(pid int) (uint64, error) {
	data, err := os.ReadFile(fs.pidPath(pid, "smaps_rollup"))
	if err != nil {
		return 0, wrapPID(pid, err)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "Pss:"); ok {
			f := strings.Fields(rest)
			if len(f) > 0 {
				kb, err := strconv.ParseUint(f[0], 10, 64)
				return kb * 1024, err
			}
		}
	}
	return 0, nil // kernel threads have no mappings
}

// Cmdline returns the argument vector of pid.
func (fs FS) Cmdline(pid int) ([]string, error) {
	data, err := os.ReadFile(fs.pidPath(pid, "cmdline"))
	if err != nil {
		return nil, wrapPID(pid, err)
	}
	data = bytes.TrimRight(data, "\x00")
	if len(data) == 0 {
		return nil, nil
	}
	return strings.Split(string(data), "\x00"), nil
}

// Exe returns the executable path of pid (needs permission on the process).
func (fs FS) Exe(pid int) (string, error) {
	p, err := os.Readlink(fs.pidPath(pid, "exe"))
	if err != nil {
		return "", wrapPID(pid, err)
	}
	return strings.TrimSuffix(p, " (deleted)"), nil
}

// Cgroup returns the unified (v2) cgroup path of pid, or the systemd
// hierarchy on cgroup v1 systems.
func (fs FS) Cgroup(pid int) (string, error) {
	data, err := os.ReadFile(fs.pidPath(pid, "cgroup"))
	if err != nil {
		return "", wrapPID(pid, err)
	}
	var fallback string
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		parts := strings.SplitN(line, ":", 3)
		if len(parts) != 3 {
			continue
		}
		if parts[0] == "0" && parts[1] == "" {
			return parts[2], nil
		}
		if parts[1] == "name=systemd" {
			fallback = parts[2]
		}
	}
	return fallback, nil
}

// MemInfo is system memory from /proc/meminfo, in kB.
type MemInfo struct {
	TotalKB, AvailableKB, SwapTotalKB, SwapFreeKB uint64
}

// MemInfo reads /proc/meminfo.
func (fs FS) MemInfo() (MemInfo, error) {
	data, err := os.ReadFile(fs.path("meminfo"))
	if err != nil {
		return MemInfo{}, err
	}
	var m MemInfo
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			m.TotalKB = v
		case "MemAvailable:":
			m.AvailableKB = v
		case "SwapTotal:":
			m.SwapTotalKB = v
		case "SwapFree:":
			m.SwapFreeKB = v
		}
	}
	if m.TotalKB == 0 {
		return MemInfo{}, errors.New("MemTotal missing from /proc/meminfo")
	}
	return m, nil
}

// CPUTimes are the aggregate counters of the "cpu" line of /proc/stat.
type CPUTimes struct {
	Total, Idle uint64
}

// SystemStat holds what mitool reads from /proc/stat.
type SystemStat struct {
	CPU      CPUTimes
	BootTime time.Time
}

// SystemStat reads /proc/stat.
func (fs FS) SystemStat() (SystemStat, error) {
	data, err := os.ReadFile(fs.path("stat"))
	if err != nil {
		return SystemStat{}, err
	}
	var s SystemStat
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "cpu":
			for i, v := range f[1:] {
				n, _ := strconv.ParseUint(v, 10, 64)
				// guest and guest_nice (8, 9) are already counted in user/nice.
				if i >= 8 {
					break
				}
				s.CPU.Total += n
				if i == 3 || i == 4 { // idle, iowait
					s.CPU.Idle += n
				}
			}
		case "btime":
			sec, err := strconv.ParseInt(f[1], 10, 64)
			if err != nil {
				return SystemStat{}, fmt.Errorf("parse btime: %w", err)
			}
			s.BootTime = time.Unix(sec, 0)
		}
	}
	if s.BootTime.IsZero() {
		return SystemStat{}, errors.New("btime missing from /proc/stat")
	}
	return s, nil
}

// LoadAvg returns the 1, 5 and 15 minute load averages.
func (fs FS) LoadAvg() ([3]float64, error) {
	data, err := os.ReadFile(fs.path("loadavg"))
	if err != nil {
		return [3]float64{}, err
	}
	f := strings.Fields(string(data))
	var out [3]float64
	for i := 0; i < 3 && i < len(f); i++ {
		out[i], _ = strconv.ParseFloat(f[i], 64)
	}
	return out, nil
}

// Elapsed converts a starttime (ticks after boot) into a running duration.
func Elapsed(startTicks uint64, boot time.Time, now time.Time) time.Duration {
	start := boot.Add(time.Duration(startTicks) * time.Second / UserHZ)
	d := now.Sub(start).Round(time.Second)
	if d < 0 {
		return 0
	}
	return d
}

var (
	userMu    sync.Mutex
	userCache = map[int]string{}
)

// UserName resolves a UID to a login name, falling back to the number.
func UserName(uid int) string {
	userMu.Lock()
	defer userMu.Unlock()
	if n, ok := userCache[uid]; ok {
		return n
	}
	name := strconv.Itoa(uid)
	if u, err := user.LookupId(name); err == nil {
		name = u.Username
	}
	userCache[uid] = name
	return name
}
