//go:build linux

package process

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// MemInfo holds system memory statistics read from /proc/meminfo.
type MemInfo struct {
	TotalKB     uint64
	AvailableKB uint64
}

// ReadMemInfo reads /proc/meminfo and returns total and available memory.
func ReadMemInfo() (MemInfo, error) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return MemInfo{}, fmt.Errorf("process: open /proc/meminfo: %w", err)
	}
	defer func() { _ = f.Close() }() // read-only

	var m MemInfo
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		val, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			m.TotalKB = val
		case "MemAvailable:":
			m.AvailableKB = val
		}
	}

	if m.TotalKB == 0 {
		return MemInfo{}, fmt.Errorf("process: MemTotal not found in /proc/meminfo")
	}

	return m, scanner.Err()
}

// readProcessRSS reads VmRSS from /proc/[pid]/status and returns it in bytes.
func readProcessRSS(pid int) uint64 {
	path := fmt.Sprintf("/proc/%d/status", pid)
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer func() { _ = f.Close() }() // read-only

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "VmRSS:") {
			fields := strings.Fields(line)
			if len(fields) < 2 {
				break
			}
			kb, err := strconv.ParseUint(fields[1], 10, 64)
			if err != nil {
				break
			}
			return kb * 1024 // convert kB → bytes
		}
	}
	return 0
}
