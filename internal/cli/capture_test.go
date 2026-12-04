package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/state"
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
)

func TestCapture(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	for p, body := range map[string]string{
		"etc/os-release":                        "ID=ubuntu\nVERSION_CODENAME=resolute\n",
		"etc/apt/sources.list.d/docker.sources": "Types: deb\nURIs: https://download.docker.com/linux/ubuntu\nSuites: resolute\nComponents: stable\nSigned-By: /etc/apt/keyrings/docker.asc\n",
		"etc/apt/keyrings/docker.asc":           "-----BEGIN PGP PUBLIC KEY BLOCK-----\nk\n",
	} {
		_ = os.MkdirAll(filepath.Join(root, filepath.Dir(p)), 0o755)
		_ = os.WriteFile(filepath.Join(root, p), []byte(body), 0o644)
	}
	if _, err := state.Init(filepath.Join(home, "mitool-state")); err != nil {
		t.Fatal(err)
	}
	f := &sys.Fake{}
	f.On("dpkg-query", "ripgrep\tamd64\tii \n", 0)
	f.On("apt-mark showmanual", "ripgrep\nobsidian\nacpi\ngrub-pc\ntree\n", 0)
	f.On("apt-cache policy", "obsidian:\n  Installed: 1.0\n  Candidate: 1.0\n  Version table:\n *** 1.0 100\n        100 /var/lib/dpkg/status\n", 0)

	run := func(answers string, tty bool) (int, string) {
		var out, errw bytes.Buffer
		app := &App{UI: ui.New(strings.NewReader(answers), &out, &errw, tty), Sys: f, Root: root,
			Paths: config.PathsFor(home, func(string) string { return "" })}
		r := NewRoot(app)
		r.SetArgs([]string{"capture", "-g", "dev"})
		return report(app.UI, r.ExecuteContext(context.Background())), out.String() + errw.String()
	}

	code, out := run("", false)
	if code != ExitDrift || !strings.Contains(out, "apt repo docker") || strings.Contains(out, "grub-pc") {
		t.Fatalf("listing: %d\n%s", code, out)
	}
	// docker: add · acpi: ignore · obsidian (.deb): later · ripgrep: add all remaining.
	code, out = run("a\ni\nl\nA\n", true)
	if code != 0 {
		t.Fatalf("capture: %d\n%s", code, out)
	}
	_, debPrompt, _ := strings.Cut(out, "package obsidian")
	debPrompt, _, _ = strings.Cut(debPrompt, "\n(")
	if !strings.Contains(debPrompt, "installed from a .deb file") || strings.Contains(debPrompt, "[a]dd") {
		t.Fatalf("a .deb package must not offer add:\n%s", debPrompt)
	}
	g, _ := os.ReadFile(filepath.Join(home, "mitool-state/groups/dev.yaml"))
	ig, _ := os.ReadFile(filepath.Join(home, "mitool-state/ignore.yaml"))
	key, _ := os.ReadFile(filepath.Join(home, "mitool-state/apt-keys/docker.asc"))
	if !strings.Contains(string(g), "name: docker") || !strings.Contains(string(g), "'{codename}'") ||
		!strings.Contains(string(g), "- ripgrep") || !strings.Contains(string(g), "- tree") || strings.Contains(string(g), "obsidian") {
		t.Fatalf("groups/dev.yaml:\n%s\n%s", g, out)
	}
	if !strings.Contains(string(ig), "- acpi") || len(key) == 0 {
		t.Fatalf("ignore.yaml:\n%s key=%q", ig, key)
	}
	// Next time only the item left for later is asked about.
	code, out = run("", false)
	if code != ExitDrift || strings.TrimSpace(out) != "package obsidian" {
		t.Fatalf("second listing: %d %q", code, out)
	}
}
