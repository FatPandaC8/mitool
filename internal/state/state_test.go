package state

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newRepo(t *testing.T) Repo {
	t.Helper()
	root := filepath.Join(t.TempDir(), "mitool-state")
	created, err := Init(root)
	if err != nil || !created {
		t.Fatalf("Init = %v, %v", created, err)
	}
	r, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestInit(t *testing.T) {
	r := newRepo(t)
	if st, _ := os.Stat(r.Root); st.Mode().Perm() != 0o700 {
		t.Fatalf("repo mode = %v, want 0700", st.Mode().Perm())
	}
	if again, err := Init(r.Root); err != nil || again {
		t.Fatalf("second Init = %v, %v; want no-op", again, err)
	}
	// A non-empty foreign directory is refused.
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "x"), nil, 0o644)
	if _, err := Init(dir); err == nil {
		t.Fatal("Init on a non-empty dir must fail")
	}
	// An empty clone (only .git) is fine.
	clone := t.TempDir()
	_ = os.Mkdir(filepath.Join(clone, ".git"), 0o755)
	if _, err := Init(clone); err != nil {
		t.Fatal(err)
	}
}

func TestOpenVersion(t *testing.T) {
	r := newRepo(t)
	_ = os.WriteFile(filepath.Join(r.Root, ManifestFile), []byte("version: 9\n"), 0o644)
	if _, err := Open(r.Root); err == nil || !strings.Contains(err.Error(), "upgrade mitool") {
		t.Fatalf("err = %v", err)
	}
	_ = os.WriteFile(filepath.Join(r.Root, ManifestFile), []byte("version: 1\ntypo: x\n"), 0o644)
	if _, err := Open(r.Root); err == nil {
		t.Fatal("unknown keys must be rejected")
	}
}

func TestEditKeepsComments(t *testing.T) {
	r := newRepo(t)
	orig := "# my desktop setup\ndotfiles:\n  - path: ~/.bashrc # shell\n"
	_ = os.WriteFile(r.GroupFile("desktop"), []byte(orig), 0o644)
	if err := r.AddDotfile("desktop", "~/.config/fcitx5"); err != nil {
		t.Fatal(err)
	}
	if err := r.AddDotfile("desktop", "~/.config/fcitx5"); err != nil { // idempotent
		t.Fatal(err)
	}
	data, _ := os.ReadFile(r.GroupFile("desktop"))
	s := string(data)
	if !strings.Contains(s, "# my desktop setup") || !strings.Contains(s, "# shell") || strings.Count(s, "fcitx5") != 1 {
		t.Fatalf("edited file:\n%s", s)
	}
	st, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	if got := len(st.Dotfiles()); got != 2 {
		t.Fatalf("dotfiles = %d", got)
	}
	if err := r.RemoveDotfile("desktop", "~/.bashrc"); err != nil {
		t.Fatal(err)
	}
	if err := r.RemoveDotfile("desktop", "~/.bashrc"); err == nil {
		t.Fatal("removing a missing entry must fail")
	}
	data, _ = os.ReadFile(r.GroupFile("desktop"))
	if strings.Contains(string(data), "bashrc") || !strings.Contains(string(data), "# my desktop setup") {
		t.Fatalf("after remove:\n%s", data)
	}
}

func TestAddCreatesGroupFile(t *testing.T) {
	r := newRepo(t)
	if err := r.AddDotfile("main", "~/.gitconfig"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(r.GroupFile("main"))
	if string(data) != "dotfiles:\n  - path: ~/.gitconfig\n" {
		t.Fatalf("new group file = %q", data)
	}
	for _, bad := range []string{"Main", "../x", "", "a b"} {
		if err := r.AddDotfile(bad, "~/.x"); err == nil {
			t.Errorf("group %q accepted", bad)
		}
	}
	for _, bad := range []string{"/etc/x", "~/", "~/../x", "~/a/../b", ".bashrc"} {
		if err := r.AddDotfile("main", bad); err == nil {
			t.Errorf("path %q accepted", bad)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	r := newRepo(t)
	_ = os.WriteFile(r.GroupFile("a"), []byte("dotfiles:\n  - path: ~/.x\n"), 0o644)
	_ = os.WriteFile(r.GroupFile("b"), []byte("dotfiles:\n  - path: ~/.x\n"), 0o644)
	_ = os.WriteFile(r.GroupFile("c"), []byte("dotfile:\n  - path: ~/.y\n"), 0o644)
	_, err := r.Load()
	if err == nil {
		t.Fatal("expected errors")
	}
	for _, want := range []string{"both groups/a.yaml and groups/b.yaml", "groups/c.yaml"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q:\n%v", want, err)
		}
	}
}

func TestGitHubRepo(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/me/state.git":   "me/state",
		"https://github.com/me/state":       "me/state",
		"git@github.com:me/state.git":       "me/state",
		"git@github-work:me/my.state.git":   "me/my.state",
		"ssh://git@github.com/me/state.git": "me/state",
		"https://gitlab.com/me/state.git":   "",
		"git@codeberg.org:me/state.git":     "",
	} {
		got, ok := GitHubRepo(in)
		if got != want || ok != (want != "") {
			t.Errorf("GitHubRepo(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
}
