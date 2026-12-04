package dotfile

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
)

type env struct {
	home, stateDir string
	repo           state.Repo
	backup         *reconcile.Backup
}

func setup(t *testing.T) *env {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, "mitool-state")
	if _, err := state.Init(root); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(home, ".local/state/mitool")
	return &env{home: home, stateDir: stateDir, repo: state.Repo{Root: root},
		backup: reconcile.NewBackup(stateDir, home, time.Unix(0, 0))}
}

func (e *env) load(t *testing.T) *state.State {
	t.Helper()
	st, err := e.repo.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func (e *env) write(t *testing.T, rel, body string) string {
	t.Helper()
	p := filepath.Join(e.home, rel)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) add(t *testing.T, rel string) Candidate {
	t.Helper()
	c, err := Prepare(e.load(t), e.home, e.stateDir, filepath.Join(e.home, rel))
	if err != nil {
		t.Fatal(err)
	}
	if err := Adopt(e.load(t), e.backup, c, "main"); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestAdoptFileAndDir(t *testing.T) {
	e := setup(t)
	p := e.write(t, ".gitconfig", "[user]\n")
	c := e.add(t, ".gitconfig")
	if to, _ := os.Readlink(p); to != c.Source {
		t.Fatalf("not linked: %q", to)
	}
	if data, _ := os.ReadFile(p); string(data) != "[user]\n" {
		t.Fatal("content lost")
	}
	if st, _ := os.Stat(c.Source); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode not kept: %v", st.Mode())
	}
	if b, _ := os.ReadFile(filepath.Join(e.backup.Root, ".gitconfig")); string(b) != "[user]\n" {
		t.Fatal("original not backed up")
	}

	e.write(t, ".config/fcitx5/profile", "a")
	e.write(t, ".config/fcitx5/conf/x.conf", "b")
	e.add(t, ".config/fcitx5")
	st := e.load(t)
	if len(st.Dotfiles()) != 2 {
		t.Fatalf("manifest = %+v", st.Dotfiles())
	}
	for _, s := range InspectAll(st, e.home) {
		if s.Cond != OK {
			t.Errorf("%s: %s", s.Path, s.Describe())
		}
	}
	if _, err := Prepare(st, e.home, e.stateDir, p); err == nil || !strings.Contains(err.Error(), "already managed") {
		t.Fatalf("second add: %v", err)
	}
}

func TestPrepareRefusals(t *testing.T) {
	e := setup(t)
	st := e.load(t)
	e.write(t, ".ssh/id_ed25519", "k")
	e.write(t, ".config/gh/hosts.yml", "t")
	e.write(t, ".config/gh/config.yml", "c")
	_ = os.Symlink("/etc/hostname", filepath.Join(e.home, ".link"))
	_ = os.MkdirAll(filepath.Join(e.home, "code/.git"), 0o755)
	cases := map[string]string{
		"/etc/hostname":                          "not inside your home",
		e.home:                                   "not inside your home",
		filepath.Join(e.home, ".ssh/id_ed25519"): "private",
		filepath.Join(e.home, ".config/gh"):      "contains ~/.config/gh/hosts.yml",
		filepath.Join(e.home, ".link"):           "is a symlink to /etc/hostname",
		filepath.Join(e.home, "code"):            "git repository",
		e.repo.Root:                              "manages itself",
		filepath.Join(e.home, ".local"):          "contains",
		filepath.Join(e.home, "nope"):            "no such file",
	}
	for arg, want := range cases {
		_, err := Prepare(st, e.home, e.stateDir, arg)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Prepare(%s) = %v; want %q", arg, err, want)
		}
	}
}

func TestPrepareFindsSecrets(t *testing.T) {
	e := setup(t)
	e.write(t, ".bashrc", "export API_TOKEN=abcdefgh12345678\n")
	c, err := Prepare(e.load(t), e.home, e.stateDir, filepath.Join(e.home, ".bashrc"))
	if err != nil || len(c.Findings) != 1 || c.Findings[0].File != "~/.bashrc" {
		t.Fatalf("Prepare = %+v, %v", c, err)
	}
}

func TestConditionsAndPlanApply(t *testing.T) {
	e := setup(t)
	for _, f := range []string{".a", ".b", ".c", ".d", ".e"} {
		e.write(t, f, "repo "+f)
		e.add(t, f)
	}
	// .a stays OK; .b removed; .c points elsewhere; .d real identical copy;
	// .e rewritten by an app.
	_ = os.Remove(filepath.Join(e.home, ".b"))
	_ = os.Remove(filepath.Join(e.home, ".c"))
	_ = os.Symlink("/elsewhere", filepath.Join(e.home, ".c"))
	_ = os.Remove(filepath.Join(e.home, ".d"))
	e.write(t, ".d", "repo .d")
	_ = os.Remove(filepath.Join(e.home, ".e"))
	e.write(t, ".e", "app rewrote this")
	// .f is in the manifest but its repo copy is gone.
	_ = e.repo.AddDotfile("main", "~/.f")

	st := e.load(t)
	want := map[string]Condition{"~/.a": OK, "~/.b": Missing, "~/.c": LinkElsewhere, "~/.d": Same, "~/.e": Differs, "~/.f": SourceMissing}
	for _, s := range InspectAll(st, e.home) {
		if s.Cond != want[s.Path] {
			t.Errorf("%s = %s", s.Path, s.Describe())
		}
	}
	p := Plan(st, e.home)
	if len(p.Actions) != 4 || len(p.Problems) != 1 || p.Problems[0].Subject != "~/.f" {
		t.Fatalf("plan = %+v", p)
	}
	b := reconcile.NewBackup(e.stateDir, e.home, time.Unix(100, 0))
	res := reconcile.Execute(context.Background(), p, &reconcile.Env{Home: e.home, Backup: b}, nil)
	for _, r := range res {
		if r.Err != nil {
			t.Errorf("%s: %v", r.Action.Subject, r.Err)
		}
	}
	for _, s := range InspectAll(e.load(t), e.home) {
		if s.Path != "~/.f" && s.Cond != OK {
			t.Errorf("after apply %s: %s", s.Path, s.Describe())
		}
	}
	if data, _ := os.ReadFile(filepath.Join(b.Root, ".e")); string(data) != "app rewrote this" {
		t.Fatal("the differing local version must be in the backup")
	}
	if p := Plan(e.load(t), e.home); len(p.Actions) != 0 {
		t.Fatalf("second plan not empty: %+v", p.Actions)
	}
}

func TestReadoptRewrittenFile(t *testing.T) {
	e := setup(t)
	e.write(t, ".kderc", "v1")
	c := e.add(t, ".kderc")
	_ = os.Remove(c.Abs)
	e.write(t, ".kderc", "v2 from the app")
	c2, err := Prepare(e.load(t), e.home, e.stateDir, c.Abs)
	if err != nil || !c2.Managed {
		t.Fatalf("Prepare = %+v, %v", c2, err)
	}
	if err := Adopt(e.load(t), e.backup, c2, "ignored"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(c.Source); string(data) != "v2 from the app" {
		t.Fatalf("repo copy = %q", data)
	}
	if s := Inspect(e.repo, e.home, state.DotfileEntry{Dotfile: state.Dotfile{Path: "~/.kderc"}, Group: "main"}); s.Cond != OK {
		t.Fatal(s.Describe())
	}
	if len(e.load(t).Dotfiles()) != 1 {
		t.Fatal("re-adopt must not duplicate the entry")
	}
}

func TestRelease(t *testing.T) {
	e := setup(t)
	e.write(t, ".vimrc", "set nu")
	c := e.add(t, ".vimrc")
	s, _ := e.load(t).FindDotfile("~/.vimrc")
	if err := Release(e.load(t), e.backup, Inspect(e.repo, e.home, s)); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(c.Abs)
	if err != nil || !fi.Mode().IsRegular() {
		t.Fatal("target must be a regular file again")
	}
	if data, _ := os.ReadFile(c.Abs); string(data) != "set nu" {
		t.Fatal("content lost")
	}
	if _, err := os.Lstat(c.Source); err == nil {
		t.Fatal("repo copy must be gone")
	}
	if len(e.load(t).Dotfiles()) != 0 {
		t.Fatal("manifest entry must be gone")
	}
}

func TestDiscover(t *testing.T) {
	e := setup(t)
	e.write(t, ".bashrc", "x")
	e.write(t, ".gitconfig", "x")
	e.write(t, ".config/fcitx5/profile", "x")
	e.write(t, ".config/Code/User/settings.json", "{}")
	e.write(t, ".config/openbox/rc.xml", "x")
	e.write(t, ".ssh/config", "Host x")
	_ = os.Symlink("/etc/hostname", filepath.Join(e.home, ".vimrc"))
	e.add(t, ".config/fcitx5")
	e.add(t, ".config/openbox/rc.xml") // a file inside a known directory
	got := Discover(e.load(t), e.home, []string{"~/.ssh/config"})
	if strings.Join(got, ",") != "~/.bashrc,~/.gitconfig,~/.config/Code/User/settings.json" {
		t.Fatalf("Discover = %v", got)
	}
}
