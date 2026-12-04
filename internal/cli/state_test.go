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
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
)

// machine is a temp HOME driven through the real command tree and real git.
type machine struct {
	t         *testing.T
	home      string
	out, errw bytes.Buffer
}

func newMachine(t *testing.T) *machine {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	t.Setenv("HOME", home) // git reads its identity from $HOME/.gitconfig
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("XDG_CONFIG_HOME", "")
	return &machine{t: t, home: home}
}

// run executes mitool with the given answers on a pretend terminal and
// returns the exit code.
func (m *machine) run(answers string, args ...string) int {
	m.t.Helper()
	m.out.Reset()
	m.errw.Reset()
	u := ui.New(strings.NewReader(answers), &m.out, &m.errw, true)
	app := &App{UI: u, Sys: &sys.Exec{}, Paths: config.PathsFor(m.home, func(string) string { return "" })}
	root := NewRoot(app)
	root.SetArgs(args)
	return report(u, root.ExecuteContext(context.Background()))
}

func (m *machine) mustRun(answers string, args ...string) {
	m.t.Helper()
	if code := m.run(answers, args...); code != 0 {
		m.t.Fatalf("mitool %s: exit %d\n%s%s", strings.Join(args, " "), code, m.out.String(), m.errw.String())
	}
}

func (m *machine) write(rel, body string) {
	p := filepath.Join(m.home, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		m.t.Fatal(err)
	}
}

func (m *machine) git(args ...string) {
	m.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Env = append(os.Environ(), "HOME="+m.home)
	if out, err := cmd.CombinedOutput(); err != nil {
		m.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func isLink(t *testing.T, p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode()&os.ModeSymlink != 0
}

func TestStateRepoLifecycle(t *testing.T) {
	remote := filepath.Join(t.TempDir(), "remote.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", remote).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}

	old := newMachine(t)
	old.git("config", "--global", "user.name", "t")
	old.git("config", "--global", "user.email", "t@example.com")

	if code := old.run("", "doctor"); code != ExitOK || !strings.Contains(old.out.String(), "none yet") {
		t.Fatalf("doctor before init: %d\n%s", code, old.out.String())
	}
	old.mustRun("", "init", "--remote", remote)
	if !isLink(t, filepath.Join(old.home, ".config/mitool/config.yaml")) {
		t.Fatal("config must be managed by init")
	}

	old.write(".bashrc", "alias ll='ls -l'\nexport GH_TOKEN=abcdefgh12345678\n")
	old.write(".config/fcitx5/profile", "[Profile]\n")
	// The secret prompt needs a typed "yes"; "y" is not enough.
	if code := old.run("y\n", "dotfiles", "add", filepath.Join(old.home, ".bashrc")); code == 0 || isLink(t, filepath.Join(old.home, ".bashrc")) {
		t.Fatalf("a secret must not be added without typing yes (exit %d)", code)
	}
	old.mustRun("yes\n", "dotfiles", "add", filepath.Join(old.home, ".bashrc"), filepath.Join(old.home, ".gitconfig"), filepath.Join(old.home, ".config/fcitx5"))
	if code := old.run("", "dotfiles", "add", filepath.Join(old.home, ".gitconfig")); code == 0 {
		t.Fatal("adding twice must fail")
	}

	if code := old.run("", "doctor"); code != ExitOK || !strings.Contains(old.out.String(), "not committed") {
		t.Fatalf("doctor: %d\n%s", code, old.out.String())
	}
	old.git("-C", filepath.Join(old.home, "mitool-state"), "add", "-A")
	old.git("-C", filepath.Join(old.home, "mitool-state"), "commit", "-qm", "dotfiles")
	old.git("-C", filepath.Join(old.home, "mitool-state"), "push", "-q", "-u", "origin", "HEAD")

	// An app replaces a symlink with a modified regular file: drift.
	gc := filepath.Join(old.home, ".gitconfig")
	data, _ := os.ReadFile(gc)
	_ = os.Remove(gc)
	old.write(".gitconfig", string(data)+"[core]\n")
	if code := old.run("", "doctor"); code != ExitDrift {
		t.Fatalf("doctor with drift: exit %d\n%s", code, old.out.String())
	}
	if code := old.run("", "plan"); code != ExitDrift || !strings.Contains(old.out.String(), "~ ~/.gitconfig") {
		t.Fatalf("plan: %d\n%s", code, old.out.String())
	}
	if code := old.run("n\n", "apply"); code != ExitError || isLink(t, gc) {
		t.Fatal("apply must change nothing when declined")
	}
	old.mustRun("y\n", "apply")
	if !isLink(t, gc) {
		t.Fatal("apply must restore the link")
	}
	if code := old.run("", "plan"); code != ExitOK {
		t.Fatalf("plan after apply: %d\n%s", code, old.out.String())
	}

	// A fresh install restores everything from the remote.
	fresh := newMachine(t)
	fresh.write(".bashrc", "# skel\n")
	fresh.mustRun("y\n", "bootstrap", remote)
	for _, p := range []string{".bashrc", ".gitconfig", ".config/fcitx5", ".config/mitool/config.yaml"} {
		if !isLink(t, filepath.Join(fresh.home, p)) {
			t.Errorf("%s not restored", p)
		}
	}
	if fi, _ := os.Stat(filepath.Join(fresh.home, "mitool-state")); fi.Mode().Perm() != 0o700 {
		t.Errorf("clone mode = %v", fi.Mode().Perm())
	}
	if code := fresh.run("", "doctor"); code != ExitOK {
		t.Fatalf("doctor after bootstrap: %d\n%s", code, fresh.out.String())
	}

	// Stop managing a dotfile.
	fresh.mustRun("y\n", "dotfiles", "rm", "~/.bashrc")
	if isLink(t, filepath.Join(fresh.home, ".bashrc")) {
		t.Fatal("rm must leave a regular file")
	}
}

func TestStateCommandsWithoutRepo(t *testing.T) {
	m := newMachine(t)
	for _, args := range [][]string{{"plan"}, {"apply"}, {"dotfiles", "ls"}} {
		if code := m.run("", args...); code != ExitError || !strings.Contains(m.errw.String(), "mitool init") {
			t.Errorf("%v: exit %d, %s", args, code, m.errw.String())
		}
	}
}

func TestRepoURL(t *testing.T) {
	for in, want := range map[string]string{
		"you/mitool-state":                        "https://github.com/you/mitool-state.git",
		"you/mitool-state.git":                    "https://github.com/you/mitool-state.git",
		"git@github.com:you/mitool-state.git":     "git@github.com:you/mitool-state.git",
		"https://github.com/you/mitool-state.git": "https://github.com/you/mitool-state.git",
		"/srv/state.git":                          "/srv/state.git",
	} {
		if got := repoURL(in); got != want {
			t.Errorf("repoURL(%q) = %q, want %q", in, got, want)
		}
	}
}
