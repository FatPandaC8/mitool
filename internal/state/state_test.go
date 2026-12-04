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

func TestAptEditsAndValidation(t *testing.T) {
	r := newRepo(t)
	_ = os.WriteFile(r.GroupFile("dev"), []byte("# dev tools\ndotfiles:\n  - path: ~/.tmux.conf\n"), 0o644)
	if err := r.AddPackages("dev", "ripgrep", "fd-find", "ripgrep"); err != nil {
		t.Fatal(err)
	}
	repo := AptRepo{Name: "docker", URIs: []string{"https://download.docker.com/linux/debian"},
		Suites: []string{"{codename}"}, Components: []string{"stable"}, Architectures: []string{"amd64"}, Key: "apt-keys/docker.asc"}
	if err := r.AddRepo("dev", repo); err != nil {
		t.Fatal(err)
	}
	if err := r.AddRepo("dev", repo); err == nil {
		t.Fatal("duplicate repo accepted")
	}
	data, _ := os.ReadFile(r.GroupFile("dev"))
	s := string(data)
	for _, want := range []string{"# dev tools", "- ripgrep", "- fd-find", "suites: ['{codename}']", "components: [stable]"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	st, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Packages()) != 2 || len(st.Repos()) != 1 || st.Repos()[0].Suites[0] != "{codename}" {
		t.Fatalf("loaded %+v %+v", st.Packages(), st.Repos())
	}

	if err := r.AddPackages("dev", "Bad Name"); err == nil {
		t.Error("bad package name accepted")
	}
	bad := repo
	bad.Name, bad.Key = "x", "../../etc/passwd"
	if err := r.AddRepo("dev", bad); err == nil {
		t.Error("key outside apt-keys accepted")
	}
	bad.Key, bad.URIs = "apt-keys/x.asc", []string{"file:///tmp"}
	if err := r.AddRepo("dev", bad); err == nil {
		t.Error("non-http URI accepted")
	}

	_ = os.WriteFile(r.GroupFile("other"), []byte("apt:\n  packages: [ripgrep]\n"), 0o644)
	if _, err := r.Load(); err == nil || !strings.Contains(err.Error(), "package ripgrep is listed in both") {
		t.Fatalf("duplicate package across groups: %v", err)
	}
}

func TestIgnore(t *testing.T) {
	r := newRepo(t)
	if ig, err := r.LoadIgnore(); err != nil || len(ig.Apt.Packages) != 0 {
		t.Fatal(ig, err)
	}
	if err := r.IgnoreItems([]string{"apt", "packages"}, "grub-pc", "acpi"); err != nil {
		t.Fatal(err)
	}
	if err := r.IgnoreItems([]string{"apt", "repos"}, "ppa-foo"); err != nil {
		t.Fatal(err)
	}
	if err := r.IgnoreItems([]string{"apt", "packages"}, "acpi"); err != nil {
		t.Fatal(err)
	}
	ig, err := r.LoadIgnore()
	if err != nil || strings.Join(ig.Apt.Packages, ",") != "grub-pc,acpi" || ig.Apt.Repos[0] != "ppa-foo" {
		t.Fatalf("%+v %v", ig, err)
	}
}

func TestScripts(t *testing.T) {
	r := newRepo(t)
	sc := Script{Name: "obsidian", Check: "test -x /usr/bin/obsidian", Apply: "curl -fsSLo /tmp/o.deb https://example.org/o.deb\nsudo apt-get install -y /tmp/o.deb\n"}
	if err := r.AddScript("desktop", sc); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(r.GroupFile("desktop"))
	if !strings.Contains(string(data), "apply: |\n      curl -fsSLo") {
		t.Fatalf("multi-line apply should be a block scalar:\n%s", data)
	}
	st, err := r.Load()
	if err != nil || len(st.Scripts()) != 1 || st.Scripts()[0].Apply != sc.Apply {
		t.Fatalf("%+v %v", st.Scripts(), err)
	}
	if got := st.ScriptName("Obsidian"); got != "obsidian-2" {
		t.Fatalf("ScriptName = %q", got)
	}
	if got := st.ScriptName("~/.local/bin/gh"); got != "local-bin-gh" {
		t.Fatalf("ScriptName = %q", got)
	}
	if err := r.AddScript("desktop", Script{Name: "x", Check: "", Apply: "y"}); err == nil {
		t.Fatal("a script without check must be refused")
	}
	if err := r.IgnoreItems([]string{"binaries"}, "~/.local/bin/gh"); err != nil {
		t.Fatal(err)
	}
	if ig, _ := r.LoadIgnore(); len(ig.Binaries) != 1 {
		t.Fatalf("%+v", ig)
	}
}

func TestGitHubAccounts(t *testing.T) {
	r := newRepo(t)
	if err := r.AddGitHub("main", GitHubAccount{Name: "personal", User: "me", Email: "me@example.org"}); err != nil {
		t.Fatal(err)
	}
	st, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	if d, ok := st.DefaultGitHub(); !ok || d.Name != "personal" || d.KeyPath() != "~/.ssh/id_ed25519_mitool_personal" || d.AuthorName() != "me" {
		t.Fatalf("single account must be the default: %+v %v", d, ok)
	}
	if err := r.AddGitHub("main", GitHubAccount{Name: "work", User: "me-work", Email: "me@work.example", Dirs: []string{"~/work"}, Key: "~/.ssh/id_work"}); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(r.GroupFile("main"))
	if !strings.Contains(string(data), "dirs: [~/work]") || !strings.Contains(string(data), "key: ~/.ssh/id_work") {
		t.Fatalf("group file:\n%s", data)
	}
	st, _ = r.Load()
	if _, ok := st.DefaultGitHub(); ok {
		t.Fatal("two accounts and none marked default: no default")
	}
	for _, bad := range []GitHubAccount{
		{Name: "x", User: "-bad", Email: "a@b"},
		{Name: "x", User: "ok", Email: "not-an-email"},
		{Name: "x", User: "ok", Email: "a@b", Key: "/etc/key"},
		{Name: "x", User: "ok", Email: "a@b", Default: true, Dirs: []string{"~/w"}},
		{Name: "x", User: "ok", Email: "a@b", Author: "Evil\n[core]"},
		{Name: "X", User: "ok", Email: "a@b"},
	} {
		if err := r.AddGitHub("main", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	_ = os.WriteFile(r.GroupFile("other"), []byte("github:\n  - {name: a, user: a, email: a@x, default: true}\n  - {name: b, user: b, email: b@x, default: true, key: ~/.ssh/id_work}\n"), 0o644)
	_, err = r.Load()
	for _, want := range []string{"only one github account can be the default", "use the same key ~/.ssh/id_work"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("error lacks %q: %v", want, err)
		}
	}
}
