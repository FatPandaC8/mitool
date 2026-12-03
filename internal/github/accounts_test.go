package github

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/sys"
)

func newManager(t *testing.T, f *sys.Fake) *Manager {
	home := t.TempDir()
	return &Manager{Home: home, AccountsFile: filepath.Join(home, ".config", "mitool", "accounts.yaml"), Sys: f}
}

// fakeKeygen makes the fake ssh-keygen create the key files.
func fakeKeygen(f *sys.Fake) {
	f.OnFunc("ssh-keygen", func(c sys.Cmd) (sys.Result, error) {
		for i, a := range c.Args {
			if a == "-f" {
				p := c.Args[i+1]
				os.WriteFile(p, []byte("PRIVATE"), 0o600)
				os.WriteFile(p+".pub", []byte("ssh-ed25519 AAAA test\n"), 0o644)
			}
		}
		return sys.Result{}, nil
	})
}

func TestAddWorksWithoutInitAndPrefixNamesDoNotCollide(t *testing.T) {
	f := &sys.Fake{}
	fakeKeygen(f)
	m := newManager(t, f)
	ctx := context.Background()
	for _, n := range []string{"work2", "work"} {
		if _, err := m.Add(ctx, Account{Name: n, Username: "u", Email: n + "@x"}); err != nil {
			t.Fatalf("add %s: %v", n, err)
		}
	}
	cfg, _ := os.ReadFile(filepath.Join(m.Home, ".ssh", "config"))
	if strings.Count(string(cfg), "Host github-") != 2 {
		t.Fatalf("expected two host blocks:\n%s", cfg)
	}
	if _, err := m.Remove("work"); err != nil {
		t.Fatal(err)
	}
	cfg, _ = os.ReadFile(filepath.Join(m.Home, ".ssh", "config"))
	if !strings.Contains(string(cfg), "Host github-work2") || strings.Contains(string(cfg), "Host github-work\n") {
		t.Fatalf("removing 'work' must keep 'work2':\n%s", cfg)
	}
	accs, _ := m.List()
	if len(accs) != 1 || accs[0].Name != "work2" || accs[0].Email != "work2@x" {
		t.Fatalf("accounts = %+v", accs)
	}
}

func TestAddRollsBackOnFailure(t *testing.T) {
	f := &sys.Fake{}
	fakeKeygen(f)
	m := newManager(t, f)
	// Make saving fail: the accounts file path is a directory.
	os.MkdirAll(m.AccountsFile, 0o755)
	if _, err := m.Add(context.Background(), Account{Name: "x", Email: "e"}); err == nil {
		t.Fatal("expected failure")
	}
	if _, err := os.Stat(filepath.Join(m.Home, ".ssh", "mitool_x")); !os.IsNotExist(err) {
		t.Error("key file should have been removed on failure")
	}
	cfg, _ := os.ReadFile(filepath.Join(m.Home, ".ssh", "config"))
	if strings.Contains(string(cfg), "github-x") {
		t.Error("ssh config block should have been removed on failure")
	}
}

func TestTestRequiresGreeting(t *testing.T) {
	f := &sys.Fake{}
	fakeKeygen(f)
	m := newManager(t, f)
	ctx := context.Background()
	m.Add(ctx, Account{Name: "w", Email: "e"})

	// Regression: the old code reported success whenever ssh printed anything.
	f.OnFunc("ssh -T", func(c sys.Cmd) (sys.Result, error) {
		if c.Args[len(c.Args)-1] != "git@github-w" {
			t.Errorf("wrong host %v", c.Args)
		}
		r := sys.Result{Stderr: []byte("ssh: Could not resolve hostname"), ExitCode: 255}
		return r, &sys.ExitError{Cmd: c, Code: 255}
	})
	if _, err := m.Test(ctx, "w"); err == nil {
		t.Fatal("a failed ssh must not be reported as success")
	}
	f.OnFunc("ssh -T", func(c sys.Cmd) (sys.Result, error) {
		r := sys.Result{Stderr: []byte("Hi u! You've successfully authenticated, but GitHub does not provide shell access.")}
		return r, &sys.ExitError{Cmd: c, Code: 1}
	})
	if _, err := m.Test(ctx, "w"); err != nil {
		t.Fatalf("greeting should count as success: %v", err)
	}
}

func TestValidateName(t *testing.T) {
	for _, bad := range []string{"", "../x", "a b", "-x"} {
		if ValidateName(bad) == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if ValidateName("work_2") != nil {
		t.Error("work_2 should be valid")
	}
}
