package sys

import (
	"context"
	"errors"
	"strings"
	"sync"
)

// Fake is a Runner for tests. It records every command and answers from
// registered responses; unmatched commands succeed with empty output.
type Fake struct {
	mu        sync.Mutex
	Calls     []Cmd
	responses []fakeResponse
	// Paths lists executables LookPath should find. nil means "everything".
	Paths map[string]bool
}

type fakeResponse struct {
	prefix string
	res    Result
	fn     func(Cmd) (Result, error)
}

// On registers a response for commands whose Key() starts with prefix.
// Later registrations win over earlier ones.
func (f *Fake) On(prefix, stdout string, exitCode int) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses = append(f.responses, fakeResponse{prefix: prefix, res: Result{Stdout: []byte(stdout), ExitCode: exitCode}})
	return f
}

// OnFunc registers a dynamic response.
func (f *Fake) OnFunc(prefix string, fn func(Cmd) (Result, error)) *Fake {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.responses = append(f.responses, fakeResponse{prefix: prefix, fn: fn})
	return f
}

// Run implements Runner.
func (f *Fake) Run(_ context.Context, c Cmd) (Result, error) {
	f.mu.Lock()
	f.Calls = append(f.Calls, c)
	var match *fakeResponse
	key := c.Key()
	for i := len(f.responses) - 1; i >= 0; i-- {
		if strings.HasPrefix(key, f.responses[i].prefix) {
			match = &f.responses[i]
			break
		}
	}
	f.mu.Unlock()
	if match == nil {
		return Result{}, nil
	}
	if match.fn != nil {
		return match.fn(c)
	}
	if match.res.ExitCode != 0 {
		return match.res, &ExitError{Cmd: c, Code: match.res.ExitCode, Stderr: string(match.res.Stderr)}
	}
	return match.res, nil
}

// LookPath implements Runner.
func (f *Fake) LookPath(name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Paths == nil || f.Paths[name] {
		return "/usr/bin/" + name, nil
	}
	return "", errors.New(name + ": not found")
}

// Commands returns the recorded command lines (with sudo shown).
func (f *Fake) Commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.Calls))
	for i, c := range f.Calls {
		out[i] = c.String()
	}
	return out
}

// Ran reports whether any recorded command starts with prefix (sudo shown).
func (f *Fake) Ran(prefix string) bool {
	for _, c := range f.Commands() {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}
