package process

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

// KillTimeout is how long to wait for a process to exit after SIGTERM
// before the caller decides whether to escalate to SIGKILL.
const KillTimeout = 5 * time.Second

// ErrPermission is returned when the caller lacks permission to signal
// the target process.
var ErrPermission = errors.New("permission denied — you may need to run with sudo")

// ErrSelf is returned when the caller attempts to kill its own process.
var ErrSelf = errors.New("refusing to kill the calling process")

// ErrPID1 is returned when the caller attempts to kill PID 1 (init/systemd).
var ErrPID1 = errors.New("refusing to kill PID 1 (init/systemd)")

// signalSender is the function used to send signals. Replaced in tests.
var signalSender = func(pid int, sig syscall.Signal) error {
	return syscall.Kill(pid, sig)
}

// KillProcess sends SIGTERM to the given PID and waits up to KillTimeout
// for the process to exit.
//
// If force is true and the process is still alive after KillTimeout,
// SIGKILL is sent.
//
// Safety guards:
//   - Refuses to kill PID 1 (init/systemd).
//   - Refuses to kill the calling process's own PID.
//   - Translates EPERM to ErrPermission with a clear message.
func KillProcess(pid int, force bool) error {
	if pid == 1 {
		return ErrPID1
	}
	if pid == os.Getpid() {
		return ErrSelf
	}

	// SIGTERM
	if err := signalSender(pid, syscall.SIGTERM); err != nil {
		return wrapSignalErr(err, pid, "SIGTERM")
	}

	// Wait for exit.
	if waitForExit(pid, KillTimeout) {
		return nil
	}

	if !force {
		return fmt.Errorf(
			"process %d did not exit within %s after SIGTERM — use --force to send SIGKILL",
			pid, KillTimeout,
		)
	}

	// SIGKILL (only when --force is explicitly requested).
	if err := signalSender(pid, syscall.SIGKILL); err != nil {
		return wrapSignalErr(err, pid, "SIGKILL")
	}
	return nil
}

// waitForExit polls /proc/[pid] until the directory disappears or timeout.
// Returns true if the process exited before the deadline.
func waitForExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	procDir := fmt.Sprintf("/proc/%d", pid)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(procDir); os.IsNotExist(err) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}

// wrapSignalErr converts syscall.EPERM to ErrPermission and leaves other
// errors as-is with context.
func wrapSignalErr(err error, pid int, sig string) error {
	if errors.Is(err, syscall.EPERM) {
		return fmt.Errorf("send %s to pid %d: %w", sig, pid, ErrPermission)
	}
	if errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("pid %d does not exist", pid)
	}
	return fmt.Errorf("send %s to pid %d: %w", sig, pid, err)
}
