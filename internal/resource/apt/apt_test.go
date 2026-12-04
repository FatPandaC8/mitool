package apt

import (
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
)

const dockerSources = `Types: deb
URIs: https://download.docker.com/linux/ubuntu
Suites: resolute
Components: stable
Architectures: amd64
Signed-By: /etc/apt/keyrings/docker.asc
`

const ubuntuSources = `Types: deb
URIs: http://archive.ubuntu.com/ubuntu
Suites: resolute resolute-updates resolute-backports
Components: main universe restricted multiverse
Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg

Types: deb
URIs: http://security.ubuntu.com/ubuntu/
Suites: resolute-security
Components: main universe restricted multiverse
Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg
`

const policyOut = `ripgrep:
  Installed: 15.1.0-1ubuntu1
  Candidate: 15.1.0-1ubuntu1
  Version table:
 *** 15.1.0-1ubuntu1 500
        500 http://archive.ubuntu.com/ubuntu resolute/universe amd64 Packages
        100 /var/lib/dpkg/status
obsidian:
  Installed: 1.15.1
  Candidate: 1.15.1
  Version table:
 *** 1.15.1 100
        100 /var/lib/dpkg/status
docker-ce:
  Installed: (none)
  Candidate: 5:29.10.1-1~ubuntu.26.04~resolute
  Version table:
     5:29.10.1-1~ubuntu.26.04~resolute 500
        500 https://download.docker.com/linux/ubuntu resolute/stable amd64 Packages
ghost:
  Installed: (none)
  Candidate: (none)
  Version table:
`

func fixture(t *testing.T) FS {
	t.Helper()
	root := t.TempDir()
	files := map[string]string{
		"/etc/os-release":                        "ID=ubuntu\nVERSION_CODENAME=resolute\n",
		"/etc/apt/sources.list.d/ubuntu.sources": ubuntuSources,
		"/etc/apt/sources.list.d/docker.sources": dockerSources,
		"/etc/apt/keyrings/docker.asc":           "-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n",
		"/etc/apt/sources.list.d/old.list":       "deb [arch=amd64 signed-by=/usr/share/keyrings/old.gpg] https://example.org/apt stable main # comment\n# deb https://disabled.example/ x y\n",
		"/usr/share/keyrings/old.gpg":            "\x99binary",
		"/etc/apt/sources.list.d/ppa.list":       "deb https://ppa.launchpadcontent.net/x/y/ubuntu resolute main\n",
		"/etc/apt/sources.list.d/chrome.sources": "Types: deb\nURIs: https://dl.google.com/linux/chrome/deb/\nSuites: stable\nComponents: main\nSigned-By:\n -----BEGIN PGP PUBLIC KEY BLOCK-----\n .\n abc\n -----END PGP PUBLIC KEY BLOCK-----\n",
		"/etc/apt/sources.list.d/off.sources":    "Enabled: no\nTypes: deb\nURIs: https://off.example/\nSuites: x\nSigned-By: /k.gpg\n",
	}
	for p, body := range files {
		full := filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return FS{Root: root}
}

func TestParseSources(t *testing.T) {
	srcs, err := fixture(t).Sources()
	if err != nil {
		t.Fatal(err)
	}
	byFile := map[string][]Source{}
	for _, s := range srcs {
		byFile[filepath.Base(s.File)] = append(byFile[filepath.Base(s.File)], s)
	}
	if u := byFile["ubuntu.sources"]; len(u) != 2 || !Official(u[0]) || !Official(u[1]) {
		t.Fatalf("ubuntu = %+v", u)
	}
	d := byFile["docker.sources"][0]
	if d.SignedBy != "/etc/apt/keyrings/docker.asc" || d.Suites[0] != "resolute" || Official(d) {
		t.Fatalf("docker = %+v", d)
	}
	o := byFile["old.list"]
	if len(o) != 1 || o[0].SignedBy != "/usr/share/keyrings/old.gpg" || o[0].Architectures[0] != "amd64" || strings.Join(o[0].Components, " ") != "main" {
		t.Fatalf("old.list = %+v", o)
	}
	if c := byFile["chrome.sources"][0]; !c.InlineKey() {
		t.Fatalf("inline key not recognised: %q", c.SignedBy)
	}
	if !byFile["off.sources"][0].Disabled || !PPA(byFile["ppa.list"][0]) {
		t.Fatal("disabled / PPA detection")
	}
}

func TestParsePolicy(t *testing.T) {
	p := ParsePolicy(policyOut)
	if !p["ripgrep"].Available() || p["ripgrep"].LocalOnly {
		t.Errorf("ripgrep = %+v", p["ripgrep"])
	}
	if !p["obsidian"].LocalOnly {
		t.Errorf("obsidian (a .deb installed by hand) must be LocalOnly: %+v", p["obsidian"])
	}
	if !p["docker-ce"].Available() || p["docker-ce"].LocalOnly {
		t.Errorf("docker-ce = %+v", p["docker-ce"])
	}
	if p["ghost"].Available() {
		t.Error("ghost has no candidate")
	}
}

func TestNoiseAndCodename(t *testing.T) {
	for _, n := range []string{"grub-pc", "grub-efi-amd64-signed", "shim-signed", "linux-image-generic", "libdevmapper-event1.02.1", "libssl3t64"} {
		if !Noise(n) {
			t.Errorf("%s should be noise", n)
		}
	}
	for _, n := range []string{"ripgrep", "libreoffice", "libreoffice-calc", "libgtk-3-dev", "fcitx5-unikey", "golang-1.26"} {
		if Noise(n) {
			t.Errorf("%s should not be noise", n)
		}
	}
	got := codenameSuites([]string{"resolute", "resolute-security", "stable", "resolutely"}, "resolute")
	if strings.Join(got, ",") != "{codename},{codename}-security,stable,resolutely" {
		t.Fatalf("codenameSuites = %v", got)
	}
}

func repoState(t *testing.T, repos []state.AptRepo, pkgs ...string) *state.State {
	t.Helper()
	root := filepath.Join(t.TempDir(), "state")
	if _, err := state.Init(root); err != nil {
		t.Fatal(err)
	}
	r := state.Repo{Root: root}
	for _, rp := range repos {
		_ = os.MkdirAll(filepath.Join(root, state.KeysDir), 0o755)
		_ = os.WriteFile(filepath.Join(root, rp.Key), []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n"), 0o644)
		if err := r.AddRepo("main", rp); err != nil {
			t.Fatal(err)
		}
	}
	if len(pkgs) > 0 {
		if err := r.AddPackages("main", pkgs...); err != nil {
			t.Fatal(err)
		}
	}
	st, err := r.Load()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestDiscoverRepos(t *testing.T) {
	fs := fixture(t)
	p := Planner{FS: fs}
	st := repoState(t, nil)
	cands, err := p.DiscoverRepos(st, state.Ignore{})
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]RepoCandidate{}
	for _, c := range cands {
		byName[c.Repo.Name] = c
	}
	if _, ok := byName["ubuntu"]; ok {
		t.Fatal("official archives must be skipped")
	}
	d := byName["docker"]
	if d.Repo.Suites[0] != "{codename}" || d.Repo.Key != "apt-keys/docker.asc" || !strings.Contains(d.Warning, "Ubuntu-specific") || d.Problem != "" {
		t.Fatalf("docker = %+v", d)
	}
	if o := byName["old"]; o.Repo.Key != "apt-keys/old.gpg" || string(o.KeyData) != "\x99binary" {
		t.Fatalf("old = %+v", o)
	}
	if c := byName["chrome"]; c.Repo.Key != "apt-keys/chrome.asc" || !strings.HasPrefix(string(c.KeyData), "-----BEGIN") {
		t.Fatalf("chrome inline key = %+v", c)
	}
	if !strings.Contains(byName["ppa"].Warning, "PPA") {
		t.Fatal("PPA warning")
	}
	if _, ok := byName["off"]; ok {
		t.Fatal("disabled sources must be skipped")
	}
	for _, c := range cands {
		if err := state.ValidateRepo(c.Repo); err != nil {
			t.Errorf("candidate %s does not validate: %v", c.Repo.Name, err)
		}
	}

	// Declared or ignored repos are not proposed again.
	st = repoState(t, []state.AptRepo{d.Repo})
	ig := state.Ignore{}
	ig.Apt.Repos = []string{"ppa"}
	cands, _ = p.DiscoverRepos(st, ig)
	for _, c := range cands {
		if c.Repo.Name == "docker" || c.Repo.Name == "docker-2" || c.Repo.Name == "ppa" {
			t.Errorf("%s proposed again", c.Repo.Name)
		}
	}
}

const dpkgOut = "ca-certificates\tall\tii \nripgrep\tamd64\tii \nbash\tamd64\tii \nold\tamd64\trc \nwine\ti386\tii \n"

func TestPlanAndApply(t *testing.T) {
	fs := fixture(t)
	vscode := state.AptRepo{Name: "vscode", URIs: []string{"https://packages.microsoft.com/repos/code"}, Suites: []string{"stable"}, Components: []string{"main"}, Key: "apt-keys/vscode.asc"}
	docker := state.AptRepo{Name: "docker", URIs: []string{"https://download.docker.com/linux/ubuntu/"}, Suites: []string{"{codename}"}, Components: []string{"stable"}, Key: "apt-keys/docker.asc"}
	st := repoState(t, []state.AptRepo{vscode, docker}, "ripgrep", "wine:i386", "code", "ghost", "docker-ce")

	f := &sys.Fake{}
	f.On("dpkg-query", dpkgOut, 0)
	f.On("apt-cache policy", policyOut+"code:\n  Installed: (none)\n  Candidate: 1.0\n", 0)
	f.On("apt-get install -y code docker-ce", "", 100) // the batch fails…
	f.On("apt-get install -y docker-ce", "", 100)      // …because of docker-ce
	p := Planner{FS: fs, Sys: f}

	plan, err := p.Plan(context.Background(), st)
	if err != nil {
		t.Fatal(err)
	}
	var summaries []string
	for _, a := range plan.Actions {
		summaries = append(summaries, a.Subject+": "+a.Summary)
	}
	want := []string{
		"apt repo vscode: add /etc/apt/sources.list.d/vscode.sources and its key",
		"apt: refresh package lists (apt-get update)",
		"3 package(s): install code ghost docker-ce",
	}
	if strings.Join(summaries, "\n") != strings.Join(want, "\n") {
		t.Fatalf("plan:\n%s", strings.Join(summaries, "\n"))
	}

	home := t.TempDir()
	env := &reconcile.Env{Home: home, Sys: f, Backup: reconcile.NewBackup(filepath.Join(home, "st"), home, time.Unix(0, 0))}
	res := reconcile.Execute(context.Background(), plan, env, nil)
	if res[0].Err != nil || res[1].Err != nil {
		t.Fatalf("repo/update failed: %v %v", res[0].Err, res[1].Err)
	}
	ierr := res[2].Err
	if ierr == nil || !strings.Contains(ierr.Error(), "not available from any configured repository: ghost") ||
		!strings.Contains(ierr.Error(), "failed to install: docker-ce") {
		t.Fatalf("install error = %v", ierr)
	}
	for _, c := range []string{
		"sudo install -D -m 0644 " + filepath.Join(st.Repo.Root, "apt-keys/vscode.asc") + " " + fs.Root + "/etc/apt/keyrings/vscode.asc",
		"sudo apt-get update",
		"sudo apt-get install -y code",
	} {
		if !f.Ran(c) {
			t.Errorf("did not run %q; ran:\n%s", c, strings.Join(f.Commands(), "\n"))
		}
	}
	for _, c := range f.Calls {
		if (c.Name == "apt-get" || c.Name == "install") && !c.Sudo {
			t.Errorf("%s must run with sudo", c.String())
		}
	}
}

func TestPlanNothingToDo(t *testing.T) {
	fs := fixture(t)
	f := &sys.Fake{}
	f.On("dpkg-query", dpkgOut, 0)
	st := repoState(t, nil, "ripgrep", "bash")
	plan, err := Planner{FS: fs, Sys: f}.Plan(context.Background(), st)
	if err != nil || !plan.Empty() {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
}

func TestUntracked(t *testing.T) {
	fs := fixture(t)
	gz := filepath.Join(fs.Root, "var/log/installer/initial-status.gz")
	_ = os.MkdirAll(filepath.Dir(gz), 0o755)
	out, _ := os.Create(gz)
	zw := gzip.NewWriter(out)
	_, _ = zw.Write([]byte("Package: bash\nStatus: install ok installed\n\nPackage: vim-tiny\nStatus: install ok installed\n"))
	_ = zw.Close()
	_ = out.Close()

	f := &sys.Fake{}
	f.On("apt-mark showmanual", "bash\nvim-tiny\nripgrep\ngrub-pc\nlibfoo1\ncode\nacpi\n", 0)
	st := repoState(t, nil, "code")
	ig := state.Ignore{}
	ig.Apt.Packages = []string{"acpi"}
	got, err := Planner{FS: fs, Sys: f}.Untracked(context.Background(), st, ig)
	if err != nil || strings.Join(got, ",") != "ripgrep" {
		t.Fatalf("Untracked = %v, %v", got, err)
	}
}

func TestRender(t *testing.T) {
	r := state.AptRepo{Name: "docker", URIs: []string{"https://download.docker.com/linux/debian"}, Suites: []string{"{codename}"}, Components: []string{"stable"}, Architectures: []string{"amd64"}, Key: "apt-keys/docker.asc"}
	got := Render(r, "dev", "trixie")
	for _, want := range []string{"Suites: trixie\n", "Signed-By: /etc/apt/keyrings/docker.asc\n", "Architectures: amd64\n", "group dev"} {
		if !strings.Contains(got, want) {
			t.Errorf("render lacks %q:\n%s", want, got)
		}
	}
	parsed := ParseDeb822("x", []byte(got))
	if len(parsed) != 1 || !parsed[0].Covers(r, "trixie") {
		t.Fatalf("rendered file does not cover the repo: %+v", parsed)
	}
}

func TestRepoKeyComparedByContent(t *testing.T) {
	fs := fixture(t)
	// vscode configured by its own package: key at a path mitool does not use.
	_ = os.WriteFile(filepath.Join(fs.Root, "etc/apt/sources.list.d/vscode.sources"),
		[]byte("Types: deb\nURIs: https://packages.microsoft.com/repos/code\nSuites: stable\nComponents: main\nSigned-By: /usr/share/keyrings/microsoft.gpg\n"), 0o644)
	_ = os.WriteFile(filepath.Join(fs.Root, "usr/share/keyrings/microsoft.gpg"), []byte("-----BEGIN PGP PUBLIC KEY BLOCK-----\nx\n"), 0o644)
	vscode := state.AptRepo{Name: "vscode", URIs: []string{"https://packages.microsoft.com/repos/code"}, Suites: []string{"stable"}, Components: []string{"main"}, Key: "apt-keys/vscode.gpg"}
	st := repoState(t, []state.AptRepo{vscode})
	p := Planner{FS: fs, Sys: &sys.Fake{}}
	plan, err := p.Plan(context.Background(), st)
	if err != nil || !plan.Empty() {
		t.Fatalf("same key at another path must be fine: %+v %v", plan, err)
	}
	// Another file with a different key: a problem, not a conflicting file.
	_ = os.WriteFile(filepath.Join(fs.Root, "usr/share/keyrings/microsoft.gpg"), []byte("other"), 0o644)
	_ = os.Rename(filepath.Join(fs.Root, "etc/apt/sources.list.d/vscode.sources"), filepath.Join(fs.Root, "etc/apt/sources.list.d/code.sources"))
	plan, _ = p.Plan(context.Background(), st)
	if len(plan.Actions) != 0 || len(plan.Problems) != 1 || !strings.Contains(plan.Problems[0].Msg, "code.sources") {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPlanInstallsCACertificatesForHTTPS(t *testing.T) {
	fs := fixture(t)
	f := &sys.Fake{}
	f.On("dpkg-query", "bash\tamd64\tii \n", 0) // a minimal system
	vscode := state.AptRepo{Name: "vscode", URIs: []string{"https://packages.microsoft.com/repos/code"}, Suites: []string{"stable"}, Components: []string{"main"}, Key: "apt-keys/vscode.asc"}
	plan, err := Planner{FS: fs, Sys: f}.Plan(context.Background(), repoState(t, []state.AptRepo{vscode}))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range plan.Actions {
		got = append(got, a.Subject)
	}
	if strings.Join(got, ",") != "apt,ca-certificates,apt repo vscode,apt" {
		t.Fatalf("actions = %v", got)
	}
}
