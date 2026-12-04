// Package sys is the only place where mitool runs external programs.
//
// Keeping every exec (apt, sudo, git, gh, ssh-keygen, …) behind Runner gives
// three guarantees: tests can substitute a Fake and never touch the machine,
// `plan` provably changes nothing, and sudo is invoked from exactly one spot.
package sys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Cmd describes one external command.
type Cmd struct {
	Name string
	Args []string
	// Sudo runs the command through sudo unless mitool already runs as root.
	Sudo bool
	Dir  string
	// Env entries are appended to the inherited environment.
	Env   []string
	Stdin []byte
	// Interactive connects the command to the terminal (for sudo passwords,
	// `gh auth login`, editors). Output is then not captured.
	Interactive bool
}

// String renders the command as the user would type it.
func (c Cmd) String() string {
	parts := make([]string, 0, len(c.Args)+2)
	if c.Sudo {
		parts = append(parts, "sudo")
	}
	parts = append(parts, quote(c.Name))
	for _, a := range c.Args {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

// Key is the command without sudo, used for matching in fakes.
func (c Cmd) Key() string {
	c.Sudo = false
	return c.String()
}

func quote(s string) string {
	if s == "" {
		return "''"
	}
	if strings.ContainsAny(s, " \t\n'\"$`\\|&;<>()*?[]#~") {
		return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return s
}

// Result is the outcome of a finished command.
type Result struct {
	Stdout   []byte
	Stderr   []byte
	ExitCode int
}

// ExitError reports a command that ran but exited non-zero.
type ExitError struct {
	Cmd    Cmd
	Code   int
	Stderr string
}

func (e *ExitError) Error() string {
	msg := fmt.Sprintf("`%s` exited with status %d", e.Cmd.String(), e.Code)
	if s := strings.TrimSpace(e.Stderr); s != "" {
		msg += ": " + lastLines(s, 3)
	}
	return msg
}

func lastLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

// IsExit reports whether err is an ExitError, and its code.
func IsExit(err error) (int, bool) {
	var ee *ExitError
	if errors.As(err, &ee) {
		return ee.Code, true
	}
	return 0, false
}

// Runner executes commands.
type Runner interface {
	Run(ctx context.Context, c Cmd) (Result, error)
	LookPath(name string) (string, error)
}

// Exec runs real processes.
type Exec struct {
	// Log, when set, receives every command line before it runs.
	Log func(format string, a ...any)
}

// Run executes c. A non-zero exit returns the Result and an *ExitError.
func (e *Exec) Run(ctx context.Context, c Cmd) (Result, error) {
	name, args, env := argv(c, os.Geteuid())
	if e.Log != nil {
		e.Log("run: %s", c.String())
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = c.Dir
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	var stdout, stderr bytes.Buffer
	if c.Interactive {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	} else {
		if c.Stdin != nil {
			cmd.Stdin = bytes.NewReader(c.Stdin)
		}
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
	}
	err := cmd.Run()
	res := Result{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			res.ExitCode = ee.ExitCode()
			return res, &ExitError{Cmd: c, Code: res.ExitCode, Stderr: stderr.String()}
		}
		if errors.Is(err, exec.ErrNotFound) {
			return res, fmt.Errorf("%s is not installed or not on PATH", name)
		}
		return res, fmt.Errorf("run `%s`: %w", c.String(), err)
	}
	return res, nil
}

// LookPath reports where an executable lives.
func (e *Exec) LookPath(name string) (string, error) { return exec.LookPath(name) }

// Has reports whether an executable is available.
func Has(r Runner, name string) bool {
	_, err := r.LookPath(name)
	return err == nil
}

// Output runs c and returns trimmed stdout.
func Output(ctx context.Context, r Runner, c Cmd) (string, error) {
	res, err := r.Run(ctx, c)
	return strings.TrimSpace(string(res.Stdout)), err
}

// argv is the program, arguments and extra environment that run c. sudo is
// added for non-root users; since sudo resets the environment, variables
// then travel through env(1).
func argv(c Cmd, euid int) (string, []string, []string) {
	if !c.Sudo || euid == 0 {
		return c.Name, c.Args, c.Env
	}
	pre := []string{c.Name}
	if len(c.Env) > 0 {
		pre = append(append([]string{"env"}, c.Env...), c.Name)
	}
	return "sudo", append(pre, c.Args...), nil
}
