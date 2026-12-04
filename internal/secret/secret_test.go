package secret

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDenied(t *testing.T) {
	denied := []string{
		".ssh", ".ssh/id_ed25519", ".ssh/work_key", ".gnupg", ".gnupg/pubring.kbx",
		".config/gh/hosts.yml", ".aws/credentials", ".netrc", ".git-credentials",
		"projects/app/.env", ".env.local", "certs/server.pem", "keys/x.key", "db.kdbx",
		"backup/id_rsa", ".mozilla/firefox/x/logins.json",
	}
	for _, p := range denied {
		if Denied(p) == "" {
			t.Errorf("%s should be denied", p)
		}
	}
	allowed := []string{
		".ssh/config", ".ssh/known_hosts", ".ssh/id_ed25519.pub", ".ssh/config.d/work",
		".bashrc", ".gitconfig", ".config/gh/config.yml", ".config/fcitx5/profile",
		".environment", "notes/keynote.md",
	}
	for _, p := range allowed {
		if why := Denied(p); why != "" {
			t.Errorf("%s denied: %s", p, why)
		}
	}
}

// Test tokens are assembled at run time so the source holds no literal that
// looks like a real credential (and push protection stays quiet).
func tok(prefix string, n int) string { return prefix + strings.Repeat("A1b2", n/4+1)[:n] }

func TestScanReader(t *testing.T) {
	cases := []struct {
		line, kind string
	}{
		{"export GITHUB_TOKEN=" + tok("gh"+"p_", 36), "GitHub token"},
		{"aws_key = " + strings.ToUpper(tok("AK"+"IA", 16)), "AWS access key"},
		{"-----BEGIN OPENSSH " + "PRIVATE KEY-----", "private key"},
		{"api_key: " + tok("sk-"+"proj-", 30), "API key"},
		{`password = "hunter2hunter2"`, "password or token"},
		{"export DB_PASSWORD='s3cr3t-value'", "password or token"},
	}
	for _, c := range cases {
		got, err := ScanReader("f", strings.NewReader("ok line\n"+c.line+"\n"))
		if err != nil || len(got) != 1 || got[0].Kind != c.kind || got[0].Line != 2 {
			t.Errorf("%q: got %+v", c.line, got)
			continue
		}
		if c.kind != "private key" && strings.Contains(got[0].Text, c.line[len(c.line)-6:]) {
			t.Errorf("%q not redacted: %s", c.line, got[0].Text)
		}
	}
	clean := []string{
		"password = $PASSWORD",
		"token: {{ .Token }}",
		"# set your api_key in ~/.config/x",
		"PasswordAuthentication no",
		"auth_method = optional",
		"use_keyring = true",
		"key_file = /run/secrets/key",
	}
	for _, l := range clean {
		if got, _ := ScanReader("f", strings.NewReader(l)); len(got) != 0 {
			t.Errorf("false positive on %q: %+v", l, got)
		}
	}
	bin := "\x00\x01" + tok("gh"+"p_", 36)
	if got, _ := ScanReader("f", strings.NewReader(bin)); len(got) != 0 {
		t.Error("binary files are skipped")
	}
}

func TestScanTreeAndDeniedIn(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "gh"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "a.conf"), []byte("x=1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "gh", "b.conf"), []byte("token="+tok("gh"+"o_", 36)+"\n"), 0o644)
	got, err := Scan(dir, "~/.config")
	if err != nil || len(got) != 1 || got[0].File != "~/.config/gh/b.conf" {
		t.Fatalf("Scan = %+v, %v", got, err)
	}
	_ = os.WriteFile(filepath.Join(dir, "gh", "hosts.yml"), []byte("x"), 0o644)
	if p, why := DeniedIn(dir, ".config"); p != ".config/gh/hosts.yml" || why == "" {
		t.Fatalf("DeniedIn = %q, %q", p, why)
	}
}
