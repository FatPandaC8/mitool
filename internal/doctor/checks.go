package doctor

import (
	"fmt"
	"os"
	"os/exec"
)

// Status indicates whether a check passed or failed.
type Status int

const (
	StatusOK   Status = iota // check passed
	StatusWarn               // non-fatal issue
	StatusFail               // something is wrong
)

func (s Status) String() string {
	switch s {
	case StatusOK:
		return "OK  "
	case StatusWarn:
		return "WARN"
	default:
		return "FAIL"
	}
}

// Result is the outcome of a single diagnostic check.
type Result struct {
	Name    string
	Status  Status
	Message string // detail shown to the user; empty means "ok"
}

// Check is the interface that each diagnostic implements.
type Check interface {
	Name() string
	Run() Result
}

// RunAll executes every check in order and returns the results.
func RunAll(checks []Check) []Result {
	results := make([]Result, 0, len(checks))
	for _, c := range checks {
		results = append(results, c.Run())
	}
	return results
}

// DefaultChecks returns the standard set of system diagnostics.
func DefaultChecks() []Check {
	return []Check{
		&configDirCheck{},
		&gitCheck{},
		&sshAgentCheck{},
		&goCheck{},
		&procCheck{},
	}
}

// --- individual checks ---------------------------------------------------

// configDirCheck verifies ~/.config/mitool exists.
type configDirCheck struct{}

func (c *configDirCheck) Name() string { return "mitool config dir" }
func (c *configDirCheck) Run() Result {
	home, err := os.UserHomeDir()
	if err != nil {
		return Result{Name: c.Name(), Status: StatusFail, Message: fmt.Sprintf("cannot determine home dir: %v", err)}
	}
	dir := home + "/.config/mitool"
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return Result{Name: c.Name(), Status: StatusWarn, Message: "not found — run 'mitool init'"}
	}
	return Result{Name: c.Name(), Status: StatusOK}
}

// gitCheck verifies git is available on PATH.
type gitCheck struct{}

func (c *gitCheck) Name() string { return "git" }
func (c *gitCheck) Run() Result {
	path, err := exec.LookPath("git")
	if err != nil {
		return Result{Name: c.Name(), Status: StatusFail, Message: "git not found on PATH — install git"}
	}
	out, err := exec.Command(path, "--version").Output()
	if err != nil {
		return Result{Name: c.Name(), Status: StatusWarn, Message: fmt.Sprintf("git found but --version failed: %v", err)}
	}
	return Result{Name: c.Name(), Status: StatusOK, Message: trim(string(out))}
}

// sshAgentCheck verifies the SSH agent socket is set.
type sshAgentCheck struct{}

func (c *sshAgentCheck) Name() string { return "ssh-agent" }
func (c *sshAgentCheck) Run() Result {
	sock := os.Getenv("SSH_AUTH_SOCK")
	if sock == "" {
		return Result{Name: c.Name(), Status: StatusWarn, Message: "SSH_AUTH_SOCK not set — ssh-agent may not be running"}
	}
	if _, err := os.Stat(sock); err != nil {
		return Result{Name: c.Name(), Status: StatusWarn, Message: fmt.Sprintf("SSH_AUTH_SOCK set but socket not accessible: %v", err)}
	}
	return Result{Name: c.Name(), Status: StatusOK, Message: sock}
}

// goCheck verifies the Go toolchain is installed.
type goCheck struct{}

func (c *goCheck) Name() string { return "go toolchain" }
func (c *goCheck) Run() Result {
	path, err := exec.LookPath("go")
	if err != nil {
		return Result{Name: c.Name(), Status: StatusWarn, Message: "go not found on PATH"}
	}
	out, err := exec.Command(path, "version").Output()
	if err != nil {
		return Result{Name: c.Name(), Status: StatusWarn, Message: fmt.Sprintf("go found but version check failed: %v", err)}
	}
	return Result{Name: c.Name(), Status: StatusOK, Message: trim(string(out))}
}

// procCheck verifies /proc is accessible (Linux-specific).
type procCheck struct{}

func (c *procCheck) Name() string { return "/proc filesystem" }
func (c *procCheck) Run() Result {
	if _, err := os.Stat("/proc/1"); err != nil {
		if os.IsNotExist(err) {
			return Result{Name: c.Name(), Status: StatusFail, Message: "/proc is not mounted — process commands will not work"}
		}
		return Result{Name: c.Name(), Status: StatusWarn, Message: fmt.Sprintf("/proc/1 not accessible: %v", err)}
	}
	return Result{Name: c.Name(), Status: StatusOK}
}

// trim removes trailing newlines/spaces for display.
func trim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}
