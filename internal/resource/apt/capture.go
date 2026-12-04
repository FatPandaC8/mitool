package apt

import (
	"bufio"
	"compress/gzip"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/FatPandaC8/mitool/internal/state"
)

// Baseline returns the packages the installer put on this system
// (/var/log/installer/initial-status.gz, written by Debian and Ubuntu
// installers). Missing log = empty baseline.
func (fs FS) Baseline() map[string]bool {
	out := map[string]bool{}
	f, err := os.Open(fs.path("/var/log/installer/initial-status.gz"))
	if err != nil {
		return out
	}
	defer func() { _ = f.Close() }()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	pkg := ""
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "Package: "):
			pkg = strings.TrimPrefix(line, "Package: ")
		case strings.HasPrefix(line, "Status: ") && strings.HasSuffix(line, " installed") && pkg != "":
			out[pkg] = true
		}
	}
	return out
}

var (
	noisePrefixes = []string{"grub-", "grub2-", "shim", "linux-image-", "linux-headers-", "linux-modules-", "linux-generic", "initramfs-", "os-prober"}
	soname        = regexp.MustCompile(`^lib[a-z0-9+.-]*[0-9][a-z0-9+.-]*$`)
)

// Noise reports packages capture does not propose: bootloader and kernel
// packages (installer-specific, differ per machine) and runtime libraries
// (dependencies that got marked manual). Add them by hand if you want them.
func Noise(name string) bool {
	for _, p := range noisePrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return soname.MatchString(name) && !strings.HasSuffix(name, "-dev")
}

// RepoCandidate is a configured repository not in the state repo yet.
type RepoCandidate struct {
	Repo   state.AptRepo
	Source Source
	// KeyData is the key to store in the state repo; nil when it cannot be
	// captured (then Problem says why).
	KeyData []byte
	Problem string
	Warning string
}

var badName = regexp.MustCompile(`[^a-z0-9._-]+`)

func repoName(file string) string {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(file), filepath.Ext(file)))
	base = strings.Trim(badName.ReplaceAllString(base, "-"), "-.")
	if base == "" {
		base = "repo"
	}
	return base
}

// DiscoverRepos lists third-party repositories configured on this machine
// but not declared (and not ignored).
func (p Planner) DiscoverRepos(st *state.State, ig state.Ignore) ([]RepoCandidate, error) {
	srcs, err := p.FS.Sources()
	if err != nil {
		return nil, err
	}
	osr := p.FS.OSRelease()
	ignored := map[string]bool{}
	for _, n := range ig.Apt.Repos {
		ignored[n] = true
	}
	declared := st.Repos()
	used := map[string]bool{}
	for _, r := range declared {
		used[r.Name] = true
	}
	var out []RepoCandidate
	for _, s := range srcs {
		if s.Disabled || Official(s) || !hasDeb(s) {
			continue
		}
		covered := false
		for _, r := range declared {
			covered = covered || s.Covers(r.AptRepo, osr.Codename)
		}
		if covered {
			continue
		}
		name := repoName(s.File)
		if ignored[name] {
			continue
		}
		for i := 2; used[name]; i++ {
			name = fmt.Sprintf("%s-%d", repoName(s.File), i)
		}
		used[name] = true
		c := RepoCandidate{Source: s, Repo: state.AptRepo{
			Name: name, URIs: s.URIs, Suites: codenameSuites(s.Suites, osr.Codename),
			Components: s.Components, Architectures: s.Architectures,
		}}
		switch {
		case s.SignedBy == "":
			c.Problem = "no Signed-By key (old apt-key style); re-add the repository with a keyring file, then capture again"
		case s.InlineKey():
			c.KeyData = []byte(strings.TrimSpace(s.SignedBy) + "\n")
		default:
			data, err := os.ReadFile(p.FS.path(s.SignedBy))
			if err != nil {
				c.Problem = fmt.Sprintf("cannot read its key %s: %v", s.SignedBy, err)
			}
			c.KeyData = data
		}
		ext := ".gpg"
		if strings.Contains(string(c.KeyData), "BEGIN PGP") {
			ext = ".asc"
		}
		c.Repo.Key = state.KeysDir + "/" + name + ext
		if PPA(s) {
			c.Warning = "Ubuntu PPA: it will not work on Debian"
		} else if osr.ID == "ubuntu" && strings.Contains(strings.Join(s.URIs, " "), "/ubuntu") {
			c.Warning = "the URL is Ubuntu-specific; on Debian change /ubuntu to /debian in groups/<group>.yaml"
		}
		out = append(out, c)
	}
	return out, nil
}

func hasDeb(s Source) bool {
	for _, t := range s.Types {
		if t == "deb" {
			return true
		}
	}
	return len(s.Types) == 0
}

// codenameSuites turns the running release's codename into {codename} so
// the entry follows the release on the next machine.
func codenameSuites(suites []string, codename string) []string {
	out := make([]string, len(suites))
	for i, s := range suites {
		if codename != "" && (s == codename || strings.HasPrefix(s, codename+"-")) {
			s = "{codename}" + strings.TrimPrefix(s, codename)
		}
		out[i] = s
	}
	return out
}

// SaveKey writes a captured key into the state repo.
func SaveKey(st *state.State, c RepoCandidate) error {
	dst := filepath.Join(st.Repo.Root, c.Repo.Key)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, c.KeyData, 0o644)
}
