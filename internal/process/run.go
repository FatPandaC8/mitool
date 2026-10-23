package process

import (
	"fmt"
	"os/exec"
)

// RunResult holds information about a process that was successfully started.
type RunResult struct {
	PID int
	Cmd string
}

// RunProcess starts the given executable with the given args without waiting
// for it to finish. It returns a RunResult with the PID of the started process.
//
// Safety rules:
//   - executable is resolved via exec.LookPath — must be an absolute path or
//     a name on PATH. Shell metacharacters in args are never interpreted.
//   - args are passed directly to execve; no shell is involved.
//
// Errors:
//   - If the executable is not found, a clear "not found" error is returned.
//   - If the process fails to start (bad permissions, etc.) the OS error is
//     wrapped and returned.
func RunProcess(executable string, args []string) (RunResult, error) {
	resolved, err := exec.LookPath(executable)
	if err != nil {
		return RunResult{}, fmt.Errorf("process run: %q not found on PATH: %w", executable, err)
	}

	cmd := exec.Command(resolved, args...)

	if err := cmd.Start(); err != nil {
		return RunResult{}, fmt.Errorf("process run: failed to start %q: %w", executable, err)
	}

	// Detach: we don't wait for the child — the caller's goal is to launch
	// and get the PID. The child is inherited by init if this process exits.
	go func() { _ = cmd.Wait() }()

	return RunResult{
		PID: cmd.Process.Pid,
		Cmd: resolved,
	}, nil
}
