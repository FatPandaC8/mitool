package process

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
)

// ---- signalSender mock helpers -----------------------------------------

type sentSignal struct {
	pid int
	sig syscall.Signal
}

func mockSender(returns error) (func(), *[]sentSignal) {
	var calls []sentSignal
	restore := signalSender
	signalSender = func(pid int, sig syscall.Signal) error {
		calls = append(calls, sentSignal{pid, sig})
		return returns
	}
	cleanup := func() { signalSender = restore }
	return cleanup, &calls
}

// ---- guard tests --------------------------------------------------------

func TestKillProcess_RejectsPID1(t *testing.T) {
	err := KillProcess(1, false)
	if !errors.Is(err, ErrPID1) {
		t.Errorf("KillProcess(1): got %v, want ErrPID1", err)
	}
}

func TestKillProcess_RejectsSelf(t *testing.T) {
	err := KillProcess(os.Getpid(), false)
	if !errors.Is(err, ErrSelf) {
		t.Errorf("KillProcess(self): got %v, want ErrSelf", err)
	}
}

func TestKillProcess_EPERMReturnsPermissionError(t *testing.T) {
	cleanup, _ := mockSender(syscall.EPERM)
	defer cleanup()

	// Use a PID that is not 1 or self; the mock will return EPERM.
	err := KillProcess(2, false)
	if !errors.Is(err, ErrPermission) {
		t.Errorf("EPERM → got %v, want ErrPermission", err)
	}
}

func TestKillProcess_ESRCHReturnsNotExist(t *testing.T) {
	cleanup, _ := mockSender(syscall.ESRCH)
	defer cleanup()

	err := KillProcess(99999, false)
	if err == nil {
		t.Fatal("expected error for non-existent PID, got nil")
	}
	// Should mention the PID.
	if err.Error() == "" {
		t.Error("error message should not be empty")
	}
}

func TestKillProcess_SIGTERMSentFirst(t *testing.T) {
	// Make SIGTERM succeed but also make the process appear to exit immediately
	// by relying on the fact that /proc/99999 almost certainly doesn't exist.
	cleanup, calls := mockSender(nil)
	defer cleanup()

	// PID 99999 almost certainly doesn't exist, so waitForExit returns true.
	_ = KillProcess(99999, false)

	if len(*calls) == 0 {
		t.Fatal("no signals sent")
	}
	if (*calls)[0].sig != syscall.SIGTERM {
		t.Errorf("first signal: got %v, want SIGTERM", (*calls)[0].sig)
	}
}

func TestKillProcess_ForceNotSentWhenProcessExits(t *testing.T) {
	// If the process exits after SIGTERM (non-existent PID → dir gone immediately),
	// SIGKILL should NOT be sent even with force=true.
	cleanup, calls := mockSender(nil)
	defer cleanup()

	_ = KillProcess(99999, true)

	// Only SIGTERM should have been sent.
	if len(*calls) != 1 {
		t.Errorf("expected 1 signal (SIGTERM only), got %d", len(*calls))
	}
}

// ---- wrapSignalErr tests ------------------------------------------------

func TestWrapSignalErr_EPERM(t *testing.T) {
	err := wrapSignalErr(syscall.EPERM, 42, "SIGTERM")
	if !errors.Is(err, ErrPermission) {
		t.Errorf("EPERM wrapping: got %v, want ErrPermission in chain", err)
	}
}

func TestWrapSignalErr_ESRCH(t *testing.T) {
	err := wrapSignalErr(syscall.ESRCH, 42, "SIGTERM")
	if err == nil {
		t.Fatal("expected non-nil error")
	}
	expected := fmt.Sprintf("pid %d does not exist", 42)
	if err.Error() != expected {
		t.Errorf("ESRCH message: got %q, want %q", err.Error(), expected)
	}
}
