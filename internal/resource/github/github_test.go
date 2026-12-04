package github

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// mixed runs git and ssh-keygen for real and fakes gh and ssh (network).
type mixed struct {
	real *sys.Exec
	fake *sys.Fake
}

func (m mixed) Run(ctx context.Context, c sys.Cmd) (sys.Result, error) {
	if c.Name == "gh" || c.Name == "ssh" {
		return m.fake.Run(ctx, c)
	}
	return m.real.Run(ctx, c)
}

func (m mixed) LookPath(name string) (string, error) {
	if name == "gh" || name == "ssh" {
		return m.fake.LookPath(name)
	}
	return m.real.LookPath(name)
}

func setup(t *testing.T, groups string) (Manager, *state.State, *sys.Fake, map[string][]string) {
	t.Helper()
	for _, b := range []string{"git", "ssh-keygen"} {
		if _, err := exec.LookPath(b); err != nil {
			t.Skip(b + " not installed")
		}
	}
	home := t.TempDir()
	root := filepath.Join(home, "mitool-state")
	if _, err := state.Init(root); err != nil {
		t.Fatal(err)
	}
	repo, _ := state.Open(root)
	_ = os.WriteFile(repo.GroupFile("main"), []byte(groups), 0o644)
	st, err := repo.Load()
	if err != nil {
		t.Fatal(err)
	}
	fake := &sys.Fake{}
	onGitHub := map[string][]string{}
	m := Manager{Home: home, ConfigDir: filepath.Join(home, ".config/mitool"), Sys: mixed{real: &sys.Exec{}, fake: fake}, Hostname: "box",
		Keys: func(_ context.Context, login string) ([]string, error) { return onGitHub[login], nil }}
	return m, st, fake, onGitHub
}

func apply(t *testing.T, m Manager, p reconcile.Plan) {
	t.Helper()
	env := &reconcile.Env{Home: m.Home, Sys: m.Sys, Backup: reconcile.NewBackup(filepath.Join(m.Home, ".local/state/mitool"), m.Home, time.Now())}
	for _, r := range reconcile.Execute(context.Background(), p, env, nil) {
		if r.Err != nil {
			t.Fatalf("%s: %s: %v", r.Action.Subject, r.Action.Summary, r.Err)
		}
	}
}

func summaries(p reconcile.Plan) string {
	var out []string
	for _, a := range p.Actions {
		out = append(out, a.Subject+": "+a.Summary)
	}
	for _, pr := range p.Problems {
		out = append(out, "! "+pr.Subject+": "+pr.Msg)
	}
	return strings.Join(out, "\n")
}

func gitGlobal(t *testing.T, home string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"config", "--global"}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, _ := cmd.Output()
	return strings.TrimSpace(string(out))
}

func TestTwoAccounts(t *testing.T) {
	m, st, fake, onGitHub := setup(t, `github:
  - {name: personal, user: me, email: me@example.org, default: true}
  - {name: work, user: me-work, email: me@work.example, author: Me At Work, dirs: [~/work]}
`)
	// The user's own ssh config and git identity exist already.
	_ = os.MkdirAll(filepath.Join(m.Home, ".ssh"), 0o700)
	_ = os.WriteFile(filepath.Join(m.Home, ".ssh/config"), []byte("Host *\n    ServerAliveInterval 60\n"), 0o600)
	_ = os.WriteFile(filepath.Join(m.Home, ".gitconfig"), []byte("[user]\n\tname = Old\n\temail = old@example.org\n[alias]\n\tst = status\n"), 0o644)

	fake.OnFunc("gh ssh-key add", func(c sys.Cmd) (sys.Result, error) {
		if len(c.Env) != 1 || !strings.HasPrefix(c.Env[0], "GH_TOKEN=tok-") {
			t.Errorf("gh ssh-key add env = %v", c.Env)
		}
		data, _ := os.ReadFile(c.Args[2])
		user := map[string]string{"tok-me": "me", "tok-me-work": "me-work"}[strings.TrimPrefix(c.Env[0], "GH_TOKEN=")]
		onGitHub[user] = append(onGitHub[user], string(data))
		return sys.Result{}, nil
	})
	fake.On("gh auth token --hostname github.com --user me", "tok-me\n", 0)
	fake.On("gh auth token --hostname github.com --user me-work", "tok-me-work\n", 0)
	fake.OnFunc("ssh -F none", func(c sys.Cmd) (sys.Result, error) {
		user := "me"
		if strings.Contains(strings.Join(c.Args, " "), "_work") {
			user = "me-work"
		}
		return sys.Result{Stderr: []byte("Hi " + user + "! You've successfully authenticated, but GitHub does not provide shell access.")}, nil
	})

	p := m.Plan(context.Background(), st)
	got := summaries(p)
	for _, want := range []string{
		"github personal: generate SSH key ~/.ssh/id_ed25519_mitool_personal",
		"github personal: add the public key to GitHub account me",
		"github work: generate SSH key",
		"~/.ssh/config: write mitool's github block",
		"git identity: set global user.name/user.email to me <me@example.org> (was Old <old@example.org>)",
		"~/.config/mitool/git/work.gitconfig: write git identity of github account work",
		"git identity in ~/work: use github account work",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("plan lacks %q:\n%s", want, got)
		}
	}
	if len(p.Problems) > 0 {
		t.Fatalf("problems:\n%s", got)
	}
	apply(t, m, p)

	cfg, _ := os.ReadFile(filepath.Join(m.Home, ".ssh/config"))
	for _, want := range []string{"Host github.com github-personal\n    HostName github.com\n    User git\n    IdentityFile ~/.ssh/id_ed25519_mitool_personal", "Host github-work\n    HostName github.com", "# END MITOOL github\n\nHost *\n"} {
		if !strings.Contains(string(cfg), want) {
			t.Errorf("ssh config lacks %q:\n%s", want, cfg)
		}
	}
	if !strings.HasPrefix(string(cfg), BlockBegin) {
		t.Errorf("the block must come first:\n%s", cfg)
	}
	if gitGlobal(t, m.Home, "user.email") != "me@example.org" || gitGlobal(t, m.Home, "alias.st") != "status" {
		t.Error("global identity not set, or other settings lost")
	}
	inc, _ := os.ReadFile(m.IncludeFile("work"))
	if !strings.Contains(string(inc), "name = Me At Work") || !strings.Contains(string(inc), `[url "git@github-work:"]`) {
		t.Errorf("include file:\n%s", inc)
	}
	if v := gitGlobal(t, m.Home, "--get-all", "includeIf.gitdir:~/work/.path"); v != "~/.config/mitool/git/work.gitconfig" {
		t.Errorf("includeIf = %q", v)
	}
	// git really picks the work identity inside ~/work.
	repo := filepath.Join(m.Home, "work/proj")
	_ = os.MkdirAll(repo, 0o755)
	cmd := exec.Command("git", "init", "-q", repo)
	cmd.Env = append(os.Environ(), "HOME="+m.Home)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command("git", "-C", repo, "config", "user.email")
	cmd.Env = append(os.Environ(), "HOME="+m.Home)
	if out, _ := cmd.Output(); strings.TrimSpace(string(out)) != "me@work.example" {
		t.Errorf("identity in ~/work = %q", out)
	}
	// The old files went to the backup.
	if b, _ := filepath.Glob(filepath.Join(m.Home, ".local/state/mitool/backup/*/.gitconfig")); len(b) == 0 {
		t.Error("~/.gitconfig was not backed up")
	}
	if fi, _ := os.Stat(filepath.Join(m.Home, ".ssh/config")); fi.Mode().Perm() != 0o600 {
		t.Errorf("ssh config mode %v", fi.Mode().Perm())
	}

	// Second run: nothing to do.
	if p := m.Plan(context.Background(), st); !p.Empty() {
		t.Fatalf("second plan:\n%s", summaries(p))
	}
}

func TestSingleAccountKeepsExistingKey(t *testing.T) {
	m, st, fake, onGitHub := setup(t, "github:\n  - {name: me, user: me, email: me@example.org, key: ~/.ssh/id_ed25519}\n")
	key := filepath.Join(m.Home, ".ssh/id_ed25519")
	_ = os.MkdirAll(filepath.Dir(key), 0o700)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "x", "-f", key).CombinedOutput(); err != nil {
		t.Fatal(string(out))
	}
	pub, _ := os.ReadFile(key + ".pub")
	onGitHub["me"] = []string{strings.Replace(string(pub), " x", " other-comment", 1)}
	fake.Paths = map[string]bool{} // no gh

	p := m.Plan(context.Background(), st)
	got := summaries(p)
	if strings.Contains(got, "generate") || strings.Contains(got, "add the public key") {
		t.Fatalf("a registered key needs nothing:\n%s", got)
	}
	apply(t, m, p)
	cfg, _ := os.ReadFile(filepath.Join(m.Home, ".ssh/config"))
	if strings.Count(string(cfg), "Host ") != 1 || !strings.Contains(string(cfg), "Host github.com github-me\n") || !strings.Contains(string(cfg), "IdentityFile ~/.ssh/id_ed25519\n") {
		t.Fatalf("one account: one Host entry, github.com plus its alias:\n%s", cfg)
	}

	// Key removed from GitHub, no gh: apply explains how to add it by hand.
	onGitHub["me"] = nil
	p = m.Plan(context.Background(), st)
	env := &reconcile.Env{Home: m.Home, Sys: m.Sys, Backup: reconcile.NewBackup(t.TempDir(), m.Home, time.Now())}
	res := reconcile.Execute(context.Background(), p, env, nil)
	if len(res) != 1 || res[0].Err == nil || !strings.Contains(res[0].Err.Error(), "https://github.com/settings/ssh/new") || !strings.Contains(res[0].Err.Error(), "ssh-ed25519 ") {
		t.Fatalf("%+v", res)
	}
}

func TestReplaceBlock(t *testing.T) {
	block := BlockBegin + "\nHost github.com\n" + BlockEnd + "\n"
	old := "Host a\n" + BlockBegin + "\nHost old\n" + BlockEnd + "\nHost b\n"
	if got := replaceBlock(old, block); got != "Host a\n"+block+"Host b\n" {
		t.Fatalf("in place: %q", got)
	}
	if got := replaceBlock("", block); got != block {
		t.Fatalf("empty: %q", got)
	}
	m := Manager{Home: t.TempDir()}
	_ = os.MkdirAll(filepath.Join(m.Home, ".ssh"), 0o700)
	_ = os.WriteFile(filepath.Join(m.Home, ".ssh/config"), []byte("# BEGIN MITOOL work\nHost github-work\n# END MITOOL work\n"+block), 0o600)
	if got := m.LegacyBlocks(); len(got) != 1 || got[0] != "work" {
		t.Fatalf("legacy = %v", got)
	}
}

func TestRewriteRemote(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/me/x":       "git@github-work:me/x.git",
		"git@github.com:me/x.git":       "git@github-work:me/x.git",
		"ssh://git@github.com/me/x.git": "git@github-work:me/x.git",
		"git@github-personal:me/x.git":  "git@github-work:me/x.git",
		"https://gitlab.com/me/x.git":   "",
		"git@codeberg.org:me/x.git":     "",
	} {
		got, ok := RewriteRemote(in, "github-work")
		if got != want || ok != (want != "") {
			t.Errorf("RewriteRemote(%q) = %q, %v", in, got, ok)
		}
	}
}

func TestPasteKey(t *testing.T) {
	key := filepath.Join(t.TempDir(), "id")
	_ = os.WriteFile(key+".pub", []byte("ssh-ed25519 AAAAkey me@box\n"), 0o644)
	answers := []string{
		"git@github.com: Permission denied (publickey).",
		"Hi someone-else! You've successfully authenticated, but GitHub does not provide shell access.",
		"Hi Me! You've successfully authenticated, but GitHub does not provide shell access.",
	}
	f := &sys.Fake{}
	calls := 0
	f.OnFunc("ssh -F none -T -i "+key, func(sys.Cmd) (sys.Result, error) {
		calls++
		return sys.Result{Stderr: []byte(answers[calls-1])}, nil
	})
	var out strings.Builder
	waits := 0
	login, err := PasteKey(context.Background(), f, &out, key, "me", func(string) (bool, error) { waits++; return true, nil })
	if err != nil || login != "Me" || waits != 3 {
		t.Fatalf("login %q err %v waits %d", login, err, waits)
	}
	for _, want := range []string{"https://github.com/settings/ssh/new (signed in as me)", "ssh-ed25519 AAAAkey me@box",
		"does not accept the key yet: git@github.com: Permission denied", "added to someone-else, not me", "GitHub accepts the key (account Me)"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	// Skipping stops without logging in.
	calls = 0
	if _, err := PasteKey(context.Background(), f, nil, key, "me", func(string) (bool, error) { return false, nil }); !errors.Is(err, ErrSkipped) || calls != 0 {
		t.Fatalf("skip: %v, %d ssh calls", err, calls)
	}
}

func TestUploadWaitsWithoutGh(t *testing.T) {
	m, st, fake, _ := setup(t, "github:\n  - {name: me, user: me, email: me@example.org}\n")
	fake.Paths = map[string]bool{"ssh": true} // no gh
	fake.OnFunc("ssh -F none", func(sys.Cmd) (sys.Result, error) {
		return sys.Result{Stderr: []byte("Hi me! You've successfully authenticated, but GitHub does not provide shell access.")}, nil
	})
	var out strings.Builder
	prompts := 0
	env := &reconcile.Env{Home: m.Home, Sys: m.Sys, Backup: reconcile.NewBackup(t.TempDir(), m.Home, time.Now()), Out: &out,
		Wait: func(string) (bool, error) { prompts++; return true, nil }}
	for _, r := range reconcile.Execute(context.Background(), m.Plan(context.Background(), st), env, nil) {
		if r.Err != nil {
			t.Fatalf("%s: %v", r.Action.Summary, r.Err)
		}
	}
	if prompts != 1 || !strings.Contains(out.String(), "ssh-ed25519 ") {
		t.Fatalf("prompts %d, output:\n%s", prompts, out.String())
	}
}
