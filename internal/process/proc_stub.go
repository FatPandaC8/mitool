//go:build !linux

package process

import (
	"errors"
	"time"
)

// ErrUnsupportedPlatform is returned on non-Linux systems where /proc
// is not available.
var ErrUnsupportedPlatform = errors.New(
	"process: /proc-based process inspection is only supported on Linux",
)

func parseStat(pid int) (rawStat, error)          { return rawStat{}, ErrUnsupportedPlatform }
func parseStatBytes(data []byte) (rawStat, error) { return rawStat{}, ErrUnsupportedPlatform }
func processOwner(pid int) string                 { return "?" }
func readBootTime() (time.Time, error)            { return time.Time{}, ErrUnsupportedPlatform }
func processElapsed(startTimeTicks uint64, bootTime time.Time, clkTck uint64) time.Duration {
	return 0
}

type rawStat struct {
	PID       int
	Comm      string
	State     string
	UTime     uint64
	STime     uint64
	StartTime uint64
}
