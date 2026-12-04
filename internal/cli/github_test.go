package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
)

func TestGithubCommands(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	if _, err := state.Init(filepath.Join(home, "mitool-state")); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		var out, errw bytes.Buffer
		app := &App{UI: ui.New(strings.NewReader(""), &out, &errw, false), Sys: &sys.Exec{},
			Paths: config.PathsFor(home, func(string) string { return "" })}
		r := NewRoot(app)
		r.SetArgs(args)
		return report(app.UI, r.ExecuteContext(context.Background())), out.String() + errw.String()
	}
	if code, out := run("github", "add", "personal", "--user", "me", "--email", "me@example.org"); code != 0 {
		t.Fatalf("%d %s", code, out)
	}
	code, out := run("github", "add", "work", "--user", "me-work", "--email", "me@work.example", "--dir", filepath.Join(home, "work"))
	if code != 0 || !strings.Contains(out, "personal is now marked default: true") {
		t.Fatalf("%d %s", code, out)
	}
	g, _ := os.ReadFile(filepath.Join(home, "mitool-state/groups/main.yaml"))
	if !strings.Contains(string(g), "default: true") || !strings.Contains(string(g), "dirs: [~/work]") {
		t.Fatalf("groups/main.yaml:\n%s", g)
	}
	// A second default is refused before anything is written.
	if code, out := run("github", "add", "other", "--user", "x", "--email", "x@x.org", "--default"); code == 0 || !strings.Contains(out, "only one github account can be the default") {
		t.Fatalf("%d %s", code, out)
	}
	if g2, _ := os.ReadFile(filepath.Join(home, "mitool-state/groups/main.yaml")); !bytes.Equal(g, g2) {
		t.Fatal("a refused add changed the group file")
	}
	code, out = run("github", "ls")
	if code != 0 || !strings.Contains(out, "github-work") || !strings.Contains(out, "everywhere else") {
		t.Fatalf("%d %s", code, out)
	}

	repo := filepath.Join(home, "proj")
	for _, args := range [][]string{{"init", "-q", repo}, {"-C", repo, "remote", "add", "origin", "https://github.com/acme/proj"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
	}
	wd, _ := os.Getwd()
	defer func() { _ = os.Chdir(wd) }()
	_ = os.Chdir(repo)
	if code, out := run("github", "use", "work"); code != 0 || !strings.Contains(out, "git@github-work:acme/proj.git") {
		t.Fatalf("%d %s", code, out)
	}
	if out, _ := exec.Command("git", "-C", repo, "config", "--local", "user.email").Output(); strings.TrimSpace(string(out)) != "me@work.example" {
		t.Fatalf("local email = %q", out)
	}
}

func TestInitConfigOutsideHome(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home, elsewhere := t.TempDir(), t.TempDir()
	var out, errw bytes.Buffer
	app := &App{UI: ui.New(strings.NewReader(""), &out, &errw, false), Sys: &sys.Exec{},
		Paths: config.PathsFor(home, func(k string) string {
			if k == "XDG_CONFIG_HOME" {
				return elsewhere
			}
			return ""
		})}
	r := NewRoot(app)
	r.SetArgs([]string{"init"})
	if code := report(app.UI, r.ExecuteContext(context.Background())); code != 0 || !strings.Contains(errw.String(), "outside your home directory") {
		t.Fatalf("%d\n%s%s", code, out.String(), errw.String())
	}
	if _, err := os.Stat(filepath.Join(home, "mitool-state/mitool.yaml")); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrapPrivateRepoOverSSH(t *testing.T) {
	home := t.TempDir()
	f := &sys.Fake{}
	f.On("git ls-remote", "", 128) // needs a login
	f.OnFunc("ssh-keygen", func(c sys.Cmd) (sys.Result, error) {
		key := c.Args[len(c.Args)-1]
		_ = os.WriteFile(key, []byte("private"), 0o600)
		return sys.Result{}, os.WriteFile(key+".pub", []byte("ssh-ed25519 AAAAnew u@box\n"), 0o644)
	})
	logins := 0
	f.OnFunc("ssh -F none", func(sys.Cmd) (sys.Result, error) {
		logins++
		if logins <= 2 { // before the paste, then after the first Enter
			return sys.Result{Stderr: []byte("git@github.com: Permission denied (publickey).")}, nil
		}
		return sys.Result{Stderr: []byte("Hi me! You've successfully authenticated, but GitHub does not provide shell access.")}, nil
	})
	var cloned sys.Cmd
	f.OnFunc("git clone", func(c sys.Cmd) (sys.Result, error) {
		cloned = c
		_, err := state.Init(c.Args[2])
		return sys.Result{}, err
	})
	var out, errw bytes.Buffer
	// Answers: create the key? y; Enter before it is on GitHub; Enter again.
	app := &App{UI: ui.New(strings.NewReader("y\n\n\n"), &out, &errw, true), Sys: f,
		Paths: config.PathsFor(home, func(string) string { return "" })}
	r := NewRoot(app)
	r.SetArgs([]string{"bootstrap", "me/state"})
	if code := report(app.UI, r.ExecuteContext(context.Background())); code != 0 {
		t.Fatalf("%d\n%s%s", code, out.String(), errw.String())
	}
	all := out.String() + errw.String()
	for _, want := range []string{"me/state needs a login", "ssh-ed25519 AAAAnew u@box", "does not accept the key yet", "signed in to GitHub as me", "nothing to do"} {
		if !strings.Contains(all, want) {
			t.Errorf("output lacks %q:\n%s", want, all)
		}
	}
	if cloned.Args[1] != "git@github.com:me/state.git" || len(cloned.Env) != 1 || !strings.Contains(cloned.Env[0], ".ssh/id_ed25519") {
		t.Fatalf("clone = %+v", cloned)
	}
	if fi, err := os.Stat(filepath.Join(home, ".ssh")); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("~/.ssh: %v %v", fi, err)
	}
}

func TestBootstrapAliasURL(t *testing.T) {
	home := t.TempDir()
	key := filepath.Join(home, ".ssh/id_ed25519")
	_ = os.MkdirAll(filepath.Dir(key), 0o700)
	_ = os.WriteFile(key, []byte("k"), 0o600)
	_ = os.WriteFile(key+".pub", []byte("ssh-ed25519 AAAA u@box\n"), 0o644)
	f := &sys.Fake{}
	f.On("git ls-remote", "", 128) // ssh: Could not resolve hostname github-personal
	f.On("ssh -F none", "Hi me! You've successfully authenticated, but GitHub does not provide shell access.", 1)
	f.OnFunc("git clone", func(c sys.Cmd) (sys.Result, error) {
		if c.Args[1] != "git@github.com:me/state.git" {
			t.Errorf("clone from %s", c.Args[1])
		}
		_, err := state.Init(c.Args[2])
		return sys.Result{}, err
	})
	var out, errw bytes.Buffer
	app := &App{UI: ui.New(strings.NewReader(""), &out, &errw, true), Sys: f, Paths: config.PathsFor(home, func(string) string { return "" })}
	r := NewRoot(app)
	r.SetArgs([]string{"bootstrap", "git@github-personal:me/state.git"})
	if code := report(app.UI, r.ExecuteContext(context.Background())); code != 0 {
		t.Fatalf("%d\n%s%s", code, out.String(), errw.String())
	}
	if !strings.Contains(strings.Join(f.Commands(), "\n"), "remote set-url origin git@github-personal:me/state.git") {
		t.Fatalf("origin not set back to the alias:\n%s", strings.Join(f.Commands(), "\n"))
	}
}
