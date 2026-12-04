package process

import (
	"errors"
	"fmt"
	"os"
	"syscall"
	"testing"
	"time"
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

// fakeGroup simulates processes that exit on the signals listed in dies.
func fakeGroup(t *testing.T, dies map[int]syscall.Signal) *[]sentSignal {
	t.Helper()
	alive := map[int]bool{}
	for p := range dies {
		alive[p] = true
	}
	cleanup, calls := mockSender(nil)
	restoreAlive, restoreGrace, restoreTimeout := isAlive, GroupGrace, groupTimeout
	GroupGrace, groupTimeout = 10*time.Millisecond, 10*time.Millisecond
	sender := signalSender
	signalSender = func(pid int, sig syscall.Signal) error {
		if want, ok := dies[pid]; ok && (sig == want || sig == syscall.SIGKILL) {
			alive[pid] = false
		}
		return sender(pid, sig)
	}
	isAlive = func(pid int) bool { return alive[pid] }
	t.Cleanup(func() {
		cleanup()
		isAlive, GroupGrace, groupTimeout = restoreAlive, restoreGrace, restoreTimeout
	})
	return calls
}

func TestKillGroup_OrphansGetSignalled(t *testing.T) {
	// 10 is the root; 11 and 12 survive their parent until signalled.
	calls := fakeGroup(t, map[int]syscall.Signal{10: syscall.SIGTERM, 11: syscall.SIGTERM, 12: syscall.SIGTERM})
	left, err := KillGroup([]int{10}, []int{10, 11, 12}, false)
	if err != nil || len(left) != 0 {
		t.Fatalf("left=%v err=%v", left, err)
	}
	if (*calls)[0].pid != 10 {
		t.Fatalf("root must be signalled first: %v", *calls)
	}
	if len(*calls) != 3 {
		t.Fatalf("calls = %v", *calls)
	}
}

func TestKillGroup_ForceOnlyWhenAsked(t *testing.T) {
	stubborn := map[int]syscall.Signal{20: syscall.SIGKILL}
	fakeGroup(t, stubborn)
	left, _ := KillGroup([]int{20}, []int{20}, false)
	if len(left) != 1 {
		t.Fatalf("without force a SIGTERM-ignoring process must survive: %v", left)
	}
	calls := fakeGroup(t, stubborn)
	left, _ = KillGroup([]int{20}, []int{20}, true)
	if len(left) != 0 || (*calls)[len(*calls)-1].sig != syscall.SIGKILL {
		t.Fatalf("force: left=%v calls=%v", left, *calls)
	}
}

func TestKillGroup_NeverSignalsSelfOrInit(t *testing.T) {
	calls := fakeGroup(t, map[int]syscall.Signal{})
	_, _ = KillGroup([]int{1, os.Getpid()}, nil, true)
	if len(*calls) != 0 {
		t.Fatalf("signalled %v", *calls)
	}
}
