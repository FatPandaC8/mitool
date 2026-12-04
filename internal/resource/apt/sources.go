// Package apt manages third-party apt repositories and packages.
package apt

import (
	"bufio"
	"bytes"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FatPandaC8/mitool/internal/state"
)

// FS is the root apt files are read from ("" = /), for tests.
type FS struct {
	Root string
}

func (fs FS) path(p string) string { return filepath.Join(fs.Root+"/", p) }

// Paths apply writes to (relative to FS.Root).
const (
	SourcesDir = "/etc/apt/sources.list.d"
	KeyringDir = "/etc/apt/keyrings"
)

// SourceFile is where apply writes a repository.
func SourceFile(name string) string { return SourcesDir + "/" + name + ".sources" }

// KeyFile is where apply installs a repository's key.
func KeyFile(r state.AptRepo) string { return KeyringDir + "/" + r.Name + filepath.Ext(r.Key) }

// Source is one apt source entry (a deb822 stanza or a one-line entry).
type Source struct {
	File          string
	Types         []string
	URIs          []string
	Suites        []string
	Components    []string
	Architectures []string
	SignedBy      string // a key file path, or an inline armored key
	Disabled      bool
}

// InlineKey reports whether Signed-By holds the key itself.
func (s Source) InlineKey() bool { return strings.Contains(s.SignedBy, "BEGIN PGP") }

// ParseDeb822 parses a .sources file.
func ParseDeb822(file string, data []byte) []Source {
	var out []Source
	fields := map[string]string{}
	last := ""
	flush := func() {
		if len(fields) == 0 {
			return
		}
		s := Source{File: file,
			Types: strings.Fields(fields["types"]), URIs: strings.Fields(fields["uris"]),
			Suites: strings.Fields(fields["suites"]), Components: strings.Fields(fields["components"]),
			Architectures: strings.Fields(fields["architectures"]), SignedBy: strings.TrimSpace(fields["signed-by"]),
			Disabled: strings.EqualFold(strings.TrimSpace(fields["enabled"]), "no"),
		}
		if len(s.URIs) > 0 {
			out = append(out, s)
		}
		fields, last = map[string]string{}, ""
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "#"):
			continue
		case strings.TrimSpace(line) == "":
			flush()
		case (line[0] == ' ' || line[0] == '\t') && last != "":
			v := strings.TrimSpace(line)
			if v == "." {
				v = ""
			}
			fields[last] += "\n" + v
		default:
			k, v, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			last = strings.ToLower(strings.TrimSpace(k))
			fields[last] = strings.TrimSpace(v)
		}
	}
	flush()
	return out
}

// ParseList parses one-line format (sources.list, *.list).
func ParseList(file string, data []byte) []Source {
	var out []Source
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if i := strings.Index(line, "#"); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		f := strings.Fields(line)
		if len(f) < 3 || (f[0] != "deb" && f[0] != "deb-src") {
			continue
		}
		s := Source{File: file, Types: []string{f[0]}}
		rest := f[1:]
		if strings.HasPrefix(rest[0], "[") {
			opts := []string{}
			for len(rest) > 0 {
				tok := rest[0]
				rest = rest[1:]
				opts = append(opts, strings.Trim(tok, "[]"))
				if strings.HasSuffix(tok, "]") {
					break
				}
			}
			for _, o := range opts {
				k, v, _ := strings.Cut(o, "=")
				switch k {
				case "arch":
					s.Architectures = strings.Split(v, ",")
				case "signed-by":
					s.SignedBy = v
				}
			}
		}
		if len(rest) < 2 {
			continue
		}
		s.URIs, s.Suites, s.Components = []string{rest[0]}, []string{rest[1]}, rest[2:]
		out = append(out, s)
	}
	return out
}

// Sources reads every configured source.
func (fs FS) Sources() ([]Source, error) {
	var out []Source
	if data, err := os.ReadFile(fs.path("/etc/apt/sources.list")); err == nil {
		out = append(out, ParseList("/etc/apt/sources.list", data)...)
	}
	files, err := filepath.Glob(fs.path(SourcesDir + "/*"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		name := SourcesDir + "/" + filepath.Base(f)
		switch filepath.Ext(f) {
		case ".sources":
			out = append(out, ParseDeb822(name, data)...)
		case ".list":
			out = append(out, ParseList(name, data)...)
		}
	}
	return out, nil
}

// OSRelease is what mitool needs from /etc/os-release.
type OSRelease struct {
	ID, Codename string
}

// OSRelease reads /etc/os-release.
func (fs FS) OSRelease() OSRelease {
	var o OSRelease
	data, err := os.ReadFile(fs.path("/etc/os-release"))
	if err != nil {
		return o
	}
	for _, line := range strings.Split(string(data), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		switch k {
		case "ID":
			o.ID = v
		case "VERSION_CODENAME":
			o.Codename = v
		}
	}
	return o
}

// ExpandSuites replaces {codename}.
func ExpandSuites(suites []string, codename string) []string {
	out := make([]string, len(suites))
	for i, s := range suites {
		out[i] = strings.ReplaceAll(s, "{codename}", codename)
	}
	return out
}

// normURI makes URIs comparable (trailing slash, scheme case).
func normURI(u string) string {
	return strings.ToLower(strings.TrimRight(u, "/"))
}

// Covers reports whether s already provides repo r (same URI, all suites).
func (s Source) Covers(r state.AptRepo, codename string) bool {
	if s.Disabled {
		return false
	}
	deb := len(s.Types) == 0
	for _, t := range s.Types {
		deb = deb || t == "deb"
	}
	if !deb {
		return false
	}
	match := false
	for _, a := range s.URIs {
		for _, b := range r.URIs {
			match = match || normURI(a) == normURI(b)
		}
	}
	if !match {
		return false
	}
	have := map[string]bool{}
	for _, su := range s.Suites {
		have[su] = true
	}
	for _, su := range ExpandSuites(r.Suites, codename) {
		if !have[su] {
			return false
		}
	}
	return true
}

// Render is the .sources file apply writes for r.
func Render(r state.AptRepo, group, codename string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Managed by mitool (group %s). Change it in the state repo, then run mitool apply.\n", group)
	fmt.Fprintf(&b, "Types: deb\nURIs: %s\nSuites: %s\n", strings.Join(r.URIs, " "), strings.Join(ExpandSuites(r.Suites, codename), " "))
	if len(r.Components) > 0 {
		fmt.Fprintf(&b, "Components: %s\n", strings.Join(r.Components, " "))
	}
	if len(r.Architectures) > 0 {
		fmt.Fprintf(&b, "Architectures: %s\n", strings.Join(r.Architectures, " "))
	}
	fmt.Fprintf(&b, "Signed-By: %s\n", KeyFile(r))
	return b.String()
}

var officialHosts = []string{"archive.ubuntu.com", "security.ubuntu.com", "ports.ubuntu.com", "deb.debian.org", "security.debian.org", "ftp.debian.org", "archive.debian.org"}

// Official reports whether s is one of the distribution's own archives,
// which the installer sets up and capture leaves alone.
func Official(s Source) bool {
	if strings.Contains(s.SignedBy, "ubuntu-archive-keyring") || strings.Contains(s.SignedBy, "debian-archive-keyring") {
		return true
	}
	for _, u := range s.URIs {
		pu, err := url.Parse(u)
		if err != nil {
			continue
		}
		h := pu.Hostname()
		for _, o := range officialHosts {
			if h == o || strings.HasSuffix(h, "."+o) || (strings.HasPrefix(h, "ftp.") && strings.HasSuffix(h, ".debian.org")) {
				return true
			}
		}
	}
	return false
}

// PPA reports whether s is an Ubuntu PPA (which will not work on Debian).
func PPA(s Source) bool {
	for _, u := range s.URIs {
		if strings.Contains(u, "ppa.launchpadcontent.net") || strings.Contains(u, "ppa.launchpad.net") {
			return true
		}
	}
	return false
}
