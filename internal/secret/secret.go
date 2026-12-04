// Package secret keeps credentials out of the state repo, which is pushed to
// a git remote. Two layers:
//
//   - a deny-list of paths that hold keys or credentials by nature (private
//     SSH keys, GnuPG, token files): these are refused outright;
//   - a content scan for well-known token formats, private key blocks and
//     password-like assignments: findings are shown redacted and the user
//     must type "yes" to add the file anyway.
package secret

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var sshKeyName = regexp.MustCompile(`^id_(rsa|dsa|ecdsa|ed25519)(_sk)?$`)

// Denied returns why a path (relative to $HOME, slash-separated) may never
// be stored in the state repo, or "".
func Denied(rel string) string {
	rel = filepath.ToSlash(filepath.Clean(rel))
	base := filepath.Base(rel)
	switch {
	case rel == ".ssh":
		return "~/.ssh holds private keys; add single files like ~/.ssh/config instead"
	case strings.HasPrefix(rel, ".ssh/"):
		sub := strings.TrimPrefix(rel, ".ssh/")
		if sub == "config" || sub == "known_hosts" || sub == "authorized_keys" ||
			strings.HasSuffix(sub, ".pub") || strings.HasPrefix(sub, "config.d/") {
			return ""
		}
		return "files in ~/.ssh other than config, known_hosts and *.pub are private keys; mitool sets up keys itself (`mitool github`)"
	}
	for prefix, why := range map[string]string{
		".gnupg":                     "GnuPG private keys",
		".password-store":            "pass password store",
		".local/share/keyrings":      "desktop keyring (passwords)",
		".local/share/kwalletd":      "KDE wallet (passwords)",
		".pki":                       "certificate store",
		".config/gh/hosts.yml":       "GitHub CLI login token",
		".docker/config.json":        "registry credentials",
		".aws":                       "AWS credentials",
		".kube":                      "Kubernetes credentials",
		".netrc":                     "login credentials",
		".git-credentials":           "git credentials",
		".pgpass":                    "PostgreSQL passwords",
		".config/rclone/rclone.conf": "cloud storage tokens",
		".mozilla":                   "browser profile (saved passwords, cookies)",
		".config/google-chrome":      "browser profile (saved passwords, cookies)",
		".config/chromium":           "browser profile (saved passwords, cookies)",
	} {
		if rel == prefix || strings.HasPrefix(rel, prefix+"/") {
			return why
		}
	}
	switch {
	case base == ".env" || strings.HasPrefix(base, ".env."):
		return "environment files usually hold secrets"
	case sshKeyName.MatchString(base):
		return "private SSH key"
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".kdbx", ".keystore", ".jks"} {
		if strings.HasSuffix(base, ext) {
			return "key or password database (" + ext + ")"
		}
	}
	return ""
}

// Finding is a suspected secret in a file.
type Finding struct {
	File string // path as given to Scan, plus the relative part for trees
	Line int
	Kind string
	Text string // the line with the secret redacted
}

func (f Finding) String() string {
	return fmt.Sprintf("%s:%d: %s: %s", f.File, f.Line, f.Kind, f.Text)
}

type rule struct {
	kind string
	re   *regexp.Regexp
	// group is the submatch holding the secret (0 = whole match).
	group int
}

var rules = []rule{
	{"private key", regexp.MustCompile(`-----BEGIN ([A-Z0-9]+ )*PRIVATE KEY( BLOCK)?-----`), 0},
	{"GitHub token", regexp.MustCompile(`\b(gh[pousr]_[A-Za-z0-9]{36,}|github_pat_[A-Za-z0-9_]{40,})\b`), 0},
	{"GitLab token", regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`), 0},
	{"AWS access key", regexp.MustCompile(`\b(AKIA|ASIA)[0-9A-Z]{16}\b`), 0},
	{"Slack token", regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}\b`), 0},
	{"Google API key", regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`), 0},
	{"API key", regexp.MustCompile(`\bsk-(ant-|proj-)?[A-Za-z0-9_-]{20,}\b`), 0},
	{"Stripe key", regexp.MustCompile(`\b[rs]k_live_[0-9A-Za-z]{20,}\b`), 0},
	{"npm token", regexp.MustCompile(`\bnpm_[A-Za-z0-9]{36}\b`), 0},
	{"password or token", regexp.MustCompile(
		`(?i)\b[a-z0-9_.-]*(password|passwd|secret|token|api[_-]?key|access[_-]?key|private[_-]?key|auth)[a-z0-9_.-]*\s*[:=]\s*["']?([^\s"'#,;]{8,})`), 2},
}

// placeholder values are not secrets: variables, templates, paths.
func placeholder(v string) bool {
	return strings.HasPrefix(v, "$") || strings.HasPrefix(v, "%") || strings.HasPrefix(v, "<") ||
		strings.HasPrefix(v, "{") || strings.HasPrefix(v, "/") || strings.HasPrefix(v, "~") ||
		strings.Contains(v, "{{") || strings.EqualFold(v, "true") || strings.EqualFold(v, "false") ||
		strings.EqualFold(v, "required") || strings.EqualFold(v, "optional")
}

func redact(s string) string {
	n := len([]rune(s))
	if n <= 4 {
		return "****"
	}
	return string([]rune(s)[:4]) + fmt.Sprintf("…(%d chars)", n)
}

// ScanReader scans text; binary input (a NUL byte early on) is skipped.
func ScanReader(name string, r io.Reader) ([]Finding, error) {
	br := bufio.NewReaderSize(r, 64*1024)
	head, _ := br.Peek(8000)
	if bytes.IndexByte(head, 0) >= 0 {
		return nil, nil
	}
	var out []Finding
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		for _, rl := range rules {
			m := rl.re.FindStringSubmatchIndex(line)
			if m == nil {
				continue
			}
			start, end := m[2*rl.group], m[2*rl.group+1]
			secret := line[start:end]
			if rl.group > 0 && placeholder(secret) {
				continue
			}
			text := line[:start] + redact(secret) + line[end:]
			if rl.kind == "private key" {
				text = strings.TrimSpace(line)
			}
			if len(text) > 160 {
				text = text[:157] + "..."
			}
			out = append(out, Finding{File: name, Line: n, Kind: rl.kind, Text: strings.TrimSpace(text)})
			break
		}
	}
	return out, sc.Err()
}

// Scan scans a file or, recursively, a directory. display is the name
// used in findings for path ("~/.bashrc").
func Scan(path, display string) ([]Finding, error) {
	var out []Finding
	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		name := display
		if p != path {
			rel, _ := filepath.Rel(path, p)
			name = filepath.Join(display, rel)
		}
		found, err := ScanReader(name, f)
		out = append(out, found...)
		return err
	})
	return out, err
}

// DeniedIn walks a directory (relative to home as rel) and returns the first
// denied entry inside it, so adding ~/.config whole cannot smuggle in
// ~/.config/gh/hosts.yml.
func DeniedIn(abs, rel string) (string, string) {
	var path, why string
	_ = filepath.WalkDir(abs, func(p string, d fs.DirEntry, err error) error {
		if err != nil || why != "" {
			return filepath.SkipAll
		}
		r, _ := filepath.Rel(abs, p)
		full := filepath.Join(rel, r)
		if w := Denied(full); w != "" {
			path, why = full, w
			return filepath.SkipAll
		}
		return nil
	})
	return path, why
}
