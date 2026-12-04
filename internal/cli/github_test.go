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
