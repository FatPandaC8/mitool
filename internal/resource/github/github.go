// Package github sets up the state repo's GitHub accounts on this machine:
// one SSH key per account (generated here, never stored in the repo), a
// managed block in ~/.ssh/config, the git identity that goes with each
// account, and the key's registration on GitHub.
//
// Every account is reachable at the ssh host github-<name>; the default
// account (the only one, or the one marked default) is also github.com.
// Repositories under an account's dirs are switched to it by a git include
// file (user + url.insteadOf).
package github

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// Managed block markers in ~/.ssh/config.
const (
	BlockBegin = "# BEGIN MITOOL github (written by mitool apply from the state repo; edit the state repo instead)"
	BlockEnd   = "# END MITOOL github"
)

// Manager plans and applies the accounts.
type Manager struct {
	Home      string
	ConfigDir string // ~/.config/mitool: include files go to <ConfigDir>/git
	Sys       sys.Runner
	Hostname  string // used in the key's title on GitHub
	// Keys returns the public keys GitHub lists for a login. nil: fetch
	// https://github.com/<login>.keys.
	Keys func(ctx context.Context, login string) ([]string, error)
}

// Host is the ssh host an account is reached at.
func Host(st *state.State, a state.GitHubAccount) string {
	if d, ok := st.DefaultGitHub(); ok && d.Name == a.Name {
		return "github.com"
	}
	return "github-" + a.Name
}

func (m Manager) abs(p string) string { return config.Expand(p, m.Home) }

// IncludeFile is the git include file for an account with dirs.
func (m Manager) IncludeFile(name string) string {
	return filepath.Join(m.ConfigDir, "git", name+".gitconfig")
}

// SSHBlock is the managed ~/.ssh/config block for the accounts.
func SSHBlock(st *state.State) string {
	accs := st.GitHub()
	if len(accs) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(BlockBegin + "\n")
	if d, ok := st.DefaultGitHub(); ok {
		// The default account also answers to its own alias, so
		// git@github-<name>:owner/repo works for every account.
		fmt.Fprintf(&b, "Host github.com github-%s\n    HostName github.com\n    User git\n    IdentityFile %s\n    IdentitiesOnly yes\n", d.Name, d.KeyPath())
	}
	for _, a := range accs {
		if Host(st, a.GitHubAccount) == "github.com" {
			continue
		}
		fmt.Fprintf(&b, "Host github-%s\n    HostName github.com\n    User git\n    IdentityFile %s\n    IdentitiesOnly yes\n", a.Name, a.KeyPath())
	}
	b.WriteString(BlockEnd + "\n")
	return b.String()
}

// replaceBlock puts block into content: in place of the old block, or at
// the top (ssh uses the first value it finds, so the block must come before
// any Host * the user has).
func replaceBlock(content, block string) string {
	lines := strings.SplitAfter(content, "\n")
	start, end := -1, -1
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if start < 0 && strings.HasPrefix(t, "# BEGIN MITOOL github (") {
			start = i
		} else if start >= 0 && t == BlockEnd {
			end = i
			break
		}
	}
	if start >= 0 && end >= 0 {
		return strings.Join(lines[:start], "") + block + strings.Join(lines[end+1:], "")
	}
	if content == "" {
		return block
	}
	return block + "\n" + content
}

// includeContent is an account's git include file.
func includeContent(st *state.State, a state.GitHubAccount) string {
	s := fmt.Sprintf("# written by mitool apply for github account %s; edit the state repo instead\n[user]\n\tname = %s\n\temail = %s\n", a.Name, a.AuthorName(), a.Email)
	if h := Host(st, a); h != "github.com" {
		s += fmt.Sprintf("[url \"git@%s:\"]\n\tinsteadOf = git@github.com:\n\tinsteadOf = ssh://git@github.com/\n", h)
	}
	return s
}

func gitdirKey(dir string) string {
	return "includeIf.gitdir:" + strings.TrimSuffix(dir, "/") + "/.path"
}

func (m Manager) git(ctx context.Context, args ...string) (string, error) {
	return sys.Output(ctx, m.Sys, sys.Cmd{Name: "git", Args: append([]string{"config", "--global"}, args...), Env: []string{"HOME=" + m.Home}})
}

// getGlobal returns all values of a global git setting ("" if unset).
func (m Manager) getGlobal(ctx context.Context, key string) ([]string, error) {
	out, err := m.git(ctx, "--get-all", key)
	if code, ok := sys.IsExit(err); ok && code == 1 {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return strings.Split(out, "\n"), nil
}

// Plan returns what apply would change. It reads GitHub's public key list
// over the network; when that fails the account is reported as a problem.
func (m Manager) Plan(ctx context.Context, st *state.State) reconcile.Plan {
	var p reconcile.Plan
	accs := st.GitHub()
	if len(accs) == 0 {
		return p
	}
	if !sys.Has(m.Sys, "ssh-keygen") || !sys.Has(m.Sys, "git") {
		p.Problems = append(p.Problems, reconcile.Problem{Subject: "github", Msg: "needs ssh-keygen and git (apt packages openssh-client and git)"})
		return p
	}
	for _, a := range accs {
		m.planKey(ctx, &p, a.GitHubAccount)
	}
	m.planSSHConfig(&p, st)
	m.planIdentity(ctx, &p, st)
	return p
}

func (m Manager) planKey(ctx context.Context, p *reconcile.Plan, a state.GitHubAccount) {
	subject := "github " + a.Name
	key := m.abs(a.KeyPath())
	_, privErr := os.Stat(key)
	_, pubErr := os.Stat(key + ".pub")
	switch {
	case errors.Is(privErr, fs.ErrNotExist):
		if pubErr == nil {
			p.Problems = append(p.Problems, reconcile.Problem{Subject: subject, Msg: a.KeyPath() + ".pub exists without its private key: move it away"})
			return
		}
		p.Actions = append(p.Actions, reconcile.Action{Phase: reconcile.PhaseGit, Subject: subject,
			Summary: "generate SSH key " + a.KeyPath(), Do: func(ctx context.Context, env *reconcile.Env) error { return m.generate(ctx, a) }})
		p.Actions = append(p.Actions, m.uploadAction(a))
		return
	case privErr != nil:
		p.Problems = append(p.Problems, reconcile.Problem{Subject: subject, Msg: privErr.Error()})
		return
	case pubErr != nil:
		p.Problems = append(p.Problems, reconcile.Problem{Subject: subject,
			Msg: fmt.Sprintf("%s.pub is missing: ssh-keygen -y -f %s > %s.pub", a.KeyPath(), a.KeyPath(), a.KeyPath())})
		return
	}
	on, err := m.registered(ctx, a)
	switch {
	case err != nil:
		p.Problems = append(p.Problems, reconcile.Problem{Subject: subject, Msg: "could not check the key on GitHub: " + err.Error()})
	case !on:
		p.Actions = append(p.Actions, m.uploadAction(a))
	}
}

func (m Manager) generate(ctx context.Context, a state.GitHubAccount) error {
	key := m.abs(a.KeyPath())
	if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
		return err
	}
	_, err := m.Sys.Run(ctx, sys.Cmd{Name: "ssh-keygen", Args: []string{"-q", "-t", "ed25519", "-N", "", "-C", a.Email, "-f", key}})
	return err
}

// pubKeyBody is "type base64" from a public key line (the comment varies).
func pubKeyBody(line string) string {
	f := strings.Fields(line)
	if len(f) < 2 {
		return ""
	}
	return f[0] + " " + f[1]
}

func (m Manager) registered(ctx context.Context, a state.GitHubAccount) (bool, error) {
	data, err := os.ReadFile(m.abs(a.KeyPath()) + ".pub")
	if err != nil {
		return false, err
	}
	want := pubKeyBody(string(data))
	keys := m.Keys
	if keys == nil {
		keys = fetchKeys
	}
	listed, err := keys(ctx, a.User)
	if err != nil {
		return false, err
	}
	for _, k := range listed {
		if pubKeyBody(k) == want {
			return true, nil
		}
	}
	return false, nil
}

func fetchKeys(ctx context.Context, login string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://github.com/"+login+".keys", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("GitHub has no user %s", login)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("github.com/%s.keys: %s", login, resp.Status)
	}
	var out []string
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 1<<20))
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" {
			out = append(out, l)
		}
	}
	return out, sc.Err()
}

func (m Manager) uploadAction(a state.GitHubAccount) reconcile.Action {
	return reconcile.Action{Phase: reconcile.PhaseGit, Subject: "github " + a.Name,
		Summary: "add the public key to GitHub account " + a.User,
		Do:      func(ctx context.Context, env *reconcile.Env) error { return m.upload(ctx, env, a) }}
}

// upload registers the key: through gh when it is logged in as the
// account's own login (so a gh with several accounts picks the right one),
// otherwise by showing the key and waiting while the user pastes it on
// github.com.
func (m Manager) upload(ctx context.Context, env *reconcile.Env, a state.GitHubAccount) error {
	key := m.abs(a.KeyPath())
	if sys.Has(m.Sys, "gh") {
		token, err := sys.Output(ctx, m.Sys, sys.Cmd{Name: "gh", Args: []string{"auth", "token", "--hostname", "github.com", "--user", a.User}})
		if err == nil && token != "" {
			title := "mitool " + a.Name
			if m.Hostname != "" {
				title += " " + m.Hostname
			}
			if _, err := m.Sys.Run(ctx, sys.Cmd{Name: "gh", Args: []string{"ssh-key", "add", key + ".pub", "--title", title, "--type", "authentication"},
				Env: []string{"GH_TOKEN=" + token}}); err != nil {
				return fmt.Errorf("%w\n(if the token lacks the admin:public_key scope: gh auth refresh -h github.com -s admin:public_key)", err)
			}
			return m.verify(ctx, a)
		}
	}
	if env != nil && env.Wait != nil {
		_, err := PasteKey(ctx, m.Sys, env.Out, key, a.User, env.Wait)
		return err
	}
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		return err
	}
	return fmt.Errorf("add the key at https://github.com/settings/ssh/new (signed in as %s), then run mitool apply again:\n%s", a.User, strings.TrimSpace(string(pub)))
}

var greeting = regexp.MustCompile(`Hi ([A-Za-z0-9-]+)! You've successfully authenticated`)

// Login logs in to GitHub over ssh with key alone (no ssh config, no other
// identities) and returns the account the key belongs to, or "" and what
// ssh said. It records GitHub's host key in known_hosts (accept-new), so the
// first git clone does not ask.
func Login(ctx context.Context, r sys.Runner, key string) (login, out string) {
	res, _ := r.Run(ctx, sys.Cmd{Name: "ssh", Args: []string{"-F", "none", "-T", "-i", key,
		"-o", "IdentitiesOnly=yes", "-o", "BatchMode=yes", "-o", "ConnectTimeout=15", "-o", "StrictHostKeyChecking=accept-new", "git@github.com"}})
	out = strings.TrimSpace(string(res.Stdout) + string(res.Stderr))
	if g := greeting.FindStringSubmatch(out); g != nil {
		return g[1], out
	}
	return "", out
}

// ErrSkipped is returned when the user chose not to add the key now.
var ErrSkipped = errors.New("skipped")

// PasteKey shows the public key of key and waits while the user adds it on
// github.com, then checks with ssh that GitHub accepts it (as wantUser, when
// given). wait shows a prompt and returns false when the user skips.
func PasteKey(ctx context.Context, r sys.Runner, w io.Writer, key, wantUser string, wait func(prompt string) (bool, error)) (string, error) {
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		return "", err
	}
	as := ""
	if wantUser != "" {
		as = " (signed in as " + wantUser + ")"
	}
	if w == nil {
		w = io.Discard
	}
	fmt.Fprintf(w, "\nAdd this SSH key to GitHub: open https://github.com/settings/ssh/new%s,\npaste the line below as the key (any title), and save.\n\n%s\n\n", as, strings.TrimSpace(string(pub)))
	for {
		ok, err := wait("Press Enter once it is saved on GitHub (s = skip)")
		if err != nil {
			return "", err
		}
		if !ok {
			return "", fmt.Errorf("%w: the key is not on GitHub yet; add it and run this again", ErrSkipped)
		}
		login, out := Login(ctx, r, key)
		switch {
		case login == "":
			fmt.Fprintf(w, "GitHub does not accept the key yet: %s\n", lastLine(out))
		case wantUser != "" && !strings.EqualFold(login, wantUser):
			fmt.Fprintf(w, "The key was added to %s, not %s: remove it there and add it while signed in as %s.\n", login, wantUser, wantUser)
		default:
			fmt.Fprintf(w, "GitHub accepts the key (account %s).\n", login)
			return login, nil
		}
	}
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if l := strings.TrimSpace(lines[len(lines)-1]); l != "" {
		return l
	}
	return "no answer from github.com"
}

// verify checks that GitHub accepts the account's key as that account.
func (m Manager) verify(ctx context.Context, a state.GitHubAccount) error {
	login, out := Login(ctx, m.Sys, m.abs(a.KeyPath()))
	switch {
	case login == "":
		return fmt.Errorf("the key was added, but logging in with it failed (a passphrase not loaded with ssh-add?): %s", out)
	case !strings.EqualFold(login, a.User):
		return fmt.Errorf("the key logs in as %s, not %s", login, a.User)
	}
	return nil
}

// sshConfigPath is ~/.ssh/config, or what it links to (a managed dotfile).
func (m Manager) sshConfigPath() string {
	p := filepath.Join(m.Home, ".ssh", "config")
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (m Manager) planSSHConfig(p *reconcile.Plan, st *state.State) {
	path := m.sshConfigPath()
	cur, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		p.Problems = append(p.Problems, reconcile.Problem{Subject: "~/.ssh/config", Msg: err.Error()})
		return
	}
	want := replaceBlock(string(cur), SSHBlock(st))
	if want == string(cur) {
		return
	}
	a := reconcile.Action{Phase: reconcile.PhaseGit, Subject: "~/.ssh/config", Summary: "write mitool's github block",
		Do: func(ctx context.Context, env *reconcile.Env) error {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				return err
			}
			perm := os.FileMode(0o600)
			if fi, err := os.Stat(path); err == nil {
				perm = fi.Mode().Perm()
				if _, err := env.Backup.Copy(path); err != nil {
					return err
				}
			}
			return config.WriteFileAtomic(path, []byte(want), perm)
		}}
	if len(cur) > 0 {
		a.Replaces = "~/.ssh/config"
	}
	p.Actions = append(p.Actions, a)
}

// globalConfig is the file `git config --global` edits, for the backup.
func (m Manager) globalConfig() string {
	p := filepath.Join(m.Home, ".gitconfig")
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return ""
}

// backupOnce copies path to the backup the first time an action of this
// plan edits it: a file that did not exist when the plan was made, or was
// already saved, needs no copy.
type backupOnce struct {
	path string // "" when there was nothing to save
	done bool
}

func (b *backupOnce) save(env *reconcile.Env) error {
	if b.path == "" || b.done {
		return nil
	}
	b.done = true
	_, err := env.Backup.Copy(b.path)
	return err
}

func (m Manager) planIdentity(ctx context.Context, p *reconcile.Plan, st *state.State) {
	replaces := ""
	gitconfig := &backupOnce{path: m.globalConfig()}
	if gitconfig.path != "" {
		replaces = "~/.gitconfig"
	}
	if d, ok := st.DefaultGitHub(); ok {
		name, err1 := m.getGlobal(ctx, "user.name")
		email, err2 := m.getGlobal(ctx, "user.email")
		if err := errors.Join(err1, err2); err != nil {
			p.Problems = append(p.Problems, reconcile.Problem{Subject: "git identity", Msg: err.Error()})
		} else if strings.Join(name, "\n") != d.AuthorName() || strings.Join(email, "\n") != d.Email {
			summary := fmt.Sprintf("set global user.name/user.email to %s <%s>", d.AuthorName(), d.Email)
			if len(name)+len(email) > 0 {
				summary += fmt.Sprintf(" (was %s <%s>)", strings.Join(name, ","), strings.Join(email, ","))
			}
			p.Actions = append(p.Actions, reconcile.Action{Phase: reconcile.PhaseGit, Subject: "git identity", Summary: summary, Replaces: replaces,
				Do: func(ctx context.Context, env *reconcile.Env) error {
					if err := gitconfig.save(env); err != nil {
						return err
					}
					for _, kv := range [][2]string{{"user.name", d.AuthorName()}, {"user.email", d.Email}} {
						if _, err := m.git(ctx, "--replace-all", kv[0], kv[1]); err != nil {
							return err
						}
					}
					return nil
				}})
		}
	}
	for _, a := range st.GitHub() {
		if len(a.Dirs) == 0 {
			continue
		}
		m.planInclude(ctx, p, st, a.GitHubAccount, replaces, gitconfig)
	}
}

func (m Manager) planInclude(ctx context.Context, p *reconcile.Plan, st *state.State, a state.GitHubAccount, replaces string, gitconfig *backupOnce) {
	file := m.IncludeFile(a.Name)
	want := includeContent(st, a)
	if cur, err := os.ReadFile(file); err != nil || string(cur) != want {
		sub := config.Contract(file, m.Home)
		act := reconcile.Action{Phase: reconcile.PhaseGit, Subject: sub, Summary: "write git identity of github account " + a.Name,
			Do: func(ctx context.Context, env *reconcile.Env) error {
				if _, err := os.Stat(file); err == nil {
					if _, err := env.Backup.Copy(file); err != nil {
						return err
					}
				}
				if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
					return err
				}
				return config.WriteFileAtomic(file, []byte(want), 0o644)
			}}
		if err == nil {
			act.Replaces = sub
		}
		p.Actions = append(p.Actions, act)
	}
	ref := config.Contract(file, m.Home)
	for _, d := range a.Dirs {
		key := gitdirKey(d)
		have, err := m.getGlobal(ctx, key)
		if err != nil {
			p.Problems = append(p.Problems, reconcile.Problem{Subject: "git " + key, Msg: err.Error()})
			continue
		}
		if contains(have, ref) {
			continue
		}
		p.Actions = append(p.Actions, reconcile.Action{Phase: reconcile.PhaseGit, Subject: "git identity in " + d,
			Summary: "use github account " + a.Name + " for repositories under " + d, Replaces: replaces,
			Do: func(ctx context.Context, env *reconcile.Env) error {
				if err := gitconfig.save(env); err != nil {
					return err
				}
				_, err := m.git(ctx, "--add", key, ref)
				return err
			}})
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// LegacyBlocks lists account names from pre-0.8 ssh config blocks
// (# BEGIN MITOOL <name>), which mitool no longer manages.
func (m Manager) LegacyBlocks() []string {
	data, err := os.ReadFile(m.sshConfigPath())
	if err != nil {
		return nil
	}
	var out []string
	for _, l := range strings.Split(string(data), "\n") {
		if n, ok := strings.CutPrefix(strings.TrimSpace(l), "# BEGIN MITOOL "); ok && !strings.HasPrefix(n, "github (") {
			out = append(out, n)
		}
	}
	return out
}

// RewriteRemote converts a GitHub remote (https, ssh, or a host alias) into
// git@<host>:owner/repo.git.
func RewriteRemote(url, host string) (string, bool) {
	var path string
	switch {
	case strings.HasPrefix(url, "https://github.com/"):
		path = strings.TrimPrefix(url, "https://github.com/")
	case strings.HasPrefix(url, "git@github.com:"):
		path = strings.TrimPrefix(url, "git@github.com:")
	case strings.HasPrefix(url, "ssh://git@github.com/"):
		path = strings.TrimPrefix(url, "ssh://git@github.com/")
	case strings.HasPrefix(url, "git@github-") && strings.Contains(url, ":"):
		path = url[strings.Index(url, ":")+1:]
	default:
		return "", false
	}
	path = strings.TrimSuffix(path, "/")
	if !strings.HasSuffix(path, ".git") {
		path += ".git"
	}
	return "git@" + host + ":" + path, true
}
