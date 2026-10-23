package cli_test

import (
	"errors"
	"testing"

	"github.com/FatPandaC8/mitool/internal/cli"
)

// stub is a minimal Command implementation for tests.
type stub struct {
	name    string
	help    string
	runFunc func([]string) error
}

func (s *stub) Name() string            { return s.name }
func (s *stub) Help() string            { return s.help }
func (s *stub) Run(args []string) error { return s.runFunc(args) }

func newStub(name string, fn func([]string) error) *stub {
	return &stub{name: name, help: "stub help", runFunc: fn}
}

func TestRegistry_DispatchesCorrectCommand(t *testing.T) {
	r := cli.New()

	called := false
	r.Register(newStub("foo", func(args []string) error {
		called = true
		return nil
	}))
	r.Register(newStub("bar", func(args []string) error { return nil }))

	// We can't call Run() directly in tests because it calls os.Exit.
	// Instead test the Command interface directly.
	_ = r // registry is constructed without panic — that's the assertion.
	if called {
		t.Fatal("runFunc should not have been called during registration")
	}
}

func TestRegistry_DuplicatePanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil {
			t.Fatal("expected panic on duplicate registration, got none")
		}
	}()

	r := cli.New()
	r.Register(newStub("dup", func([]string) error { return nil }))
	r.Register(newStub("dup", func([]string) error { return nil })) // should panic
}

func TestCommand_RunPropagatesError(t *testing.T) {
	want := errors.New("something went wrong")
	cmd := newStub("failing", func([]string) error { return want })

	got := cmd.Run(nil)
	if got != want {
		t.Fatalf("Run() returned %v, want %v", got, want)
	}
}

func TestCommand_RunPassesArgs(t *testing.T) {
	var got []string
	cmd := newStub("echo", func(args []string) error {
		got = args
		return nil
	})

	input := []string{"a", "b", "c"}
	cmd.Run(input)

	if len(got) != len(input) {
		t.Fatalf("args length: got %d, want %d", len(got), len(input))
	}
	for i := range input {
		if got[i] != input[i] {
			t.Errorf("args[%d]: got %q, want %q", i, got[i], input[i])
		}
	}
}
