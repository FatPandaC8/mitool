package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
)

type noteEnv struct {
	home, vault string
	out, errw   *bytes.Buffer
}

// newNoteEnv makes a temp HOME with a vault that Obsidian "knows".
func newNoteEnv(t *testing.T) *noteEnv {
	t.Helper()
	home := t.TempDir()
	vault := filepath.Join(home, "Notes vault")
	if err := os.MkdirAll(filepath.Join(vault, "Inbox"), 0o755); err != nil {
		t.Fatal(err)
	}
	obs := filepath.Join(home, ".config/obsidian/obsidian.json")
	_ = os.MkdirAll(filepath.Dir(obs), 0o755)
	_ = os.WriteFile(obs, []byte(`{"vaults":{"x":{"path":"`+vault+`","ts":1}}}`), 0o644)
	return &noteEnv{home: home, vault: vault}
}

func (e *noteEnv) run(t *testing.T, input string, tty bool, args ...string) error {
	t.Helper()
	e.out, e.errw = &bytes.Buffer{}, &bytes.Buffer{}
	app := &App{
		UI:    ui.New(strings.NewReader(input), e.out, e.errw, tty),
		Sys:   &sys.Fake{Paths: map[string]bool{}}, // no rg, no editors
		Paths: config.PathsFor(e.home, func(string) string { return "" }),
	}
	root := NewRoot(app)
	root.SetArgs(append([]string{"note"}, args...))
	root.SetOut(e.out)
	root.SetErr(e.errw)
	return root.ExecuteContext(context.Background())
}

func (e *noteEnv) setVault(t *testing.T) {
	t.Helper()
	cfg := config.Default()
	cfg.Note.Vault = e.vault
	if err := config.Save(filepath.Join(e.home, ".config/mitool/config.yaml"), cfg); err != nil {
		t.Fatal(err)
	}
}

func (e *noteEnv) read(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(e.vault, rel))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestNoteFirstRunPicksDetectedVaultAndSaves(t *testing.T) {
	e := newNoteEnv(t)
	// choose vault 1, save it: yes
	if err := e.run(t, "1\ny\n", true, "-d", "Inbox", "-n", "first", "hello"); err != nil {
		t.Fatalf("%v\n%s", err, e.errw)
	}
	if got := e.read(t, "Inbox/first.md"); got != "hello\n" {
		t.Fatalf("note = %q", got)
	}
	cfg, err := config.Load(filepath.Join(e.home, ".config/mitool/config.yaml"))
	if err != nil || cfg.Note.Vault != "~/Notes vault" {
		t.Fatalf("vault not saved: %+v %v", cfg.Note, err)
	}
}

func TestNoteFirstRunDeclineSaveStillWrites(t *testing.T) {
	e := newNoteEnv(t)
	if err := e.run(t, "1\nn\n", true, "-d", "", "-n", "x", "body"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(e.home, ".config/mitool/config.yaml")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("config must not be written when the user says no")
	}
	if e.read(t, "x.md") != "body\n" {
		t.Fatal("note not written")
	}
}

func TestNoteNoVaultNonInteractive(t *testing.T) {
	e := newNoteEnv(t)
	err := e.run(t, "content", false, "-d", "Inbox", "-n", "x")
	if err == nil || !strings.Contains(err.Error(), "no vault configured") || !strings.Contains(err.Error(), "Notes vault") {
		t.Fatalf("err = %v", err)
	}
}

func TestNotePromptsForMissingParts(t *testing.T) {
	e := newNoteEnv(t)
	e.setVault(t)
	// folder, name, content as argument
	if err := e.run(t, "Inbox\nmy idea\n", true, "an idea"); err != nil {
		t.Fatalf("%v\n%s", err, e.errw)
	}
	if e.read(t, "Inbox/my idea.md") != "an idea\n" {
		t.Fatal("note not written")
	}
	if !strings.Contains(e.errw.String(), "Folders: Inbox") {
		t.Fatalf("folder hint missing: %s", e.errw)
	}
}

func TestNoteNewFolderAsksFirst(t *testing.T) {
	e := newNoteEnv(t)
	e.setVault(t)
	err := e.run(t, "n\n", true, "-d", "Projects/new", "-n", "x", "c")
	if !errors.Is(err, ui.ErrAborted) {
		t.Fatalf("err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.vault, "Projects")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("folder created despite no")
	}
	if err := e.run(t, "y\n", true, "-d", "Projects/new", "-n", "x", "c"); err != nil {
		t.Fatal(err)
	}
	if e.read(t, "Projects/new/x.md") != "c\n" {
		t.Fatal("note not written")
	}
}

func TestNoteExistingAsksToAppend(t *testing.T) {
	e := newNoteEnv(t)
	e.setVault(t)
	_ = os.WriteFile(filepath.Join(e.vault, "Inbox/log.md"), []byte("old\n"), 0o644)
	if err := e.run(t, "n\n", true, "-d", "Inbox", "-n", "log", "new"); !errors.Is(err, ui.ErrAborted) {
		t.Fatalf("err = %v", err)
	}
	if e.read(t, "Inbox/log.md") != "old\n" {
		t.Fatal("note changed despite no")
	}
	if err := e.run(t, "y\n", true, "-d", "Inbox", "-n", "log", "new"); err != nil {
		t.Fatal(err)
	}
	if got := e.read(t, "Inbox/log.md"); got != "old\n\nnew\n" {
		t.Fatalf("note = %q", got)
	}
}

func TestNotePipedContent(t *testing.T) {
	e := newNoteEnv(t)
	e.setVault(t)
	if err := e.run(t, "line 1\nline 2\n", false, "-d", "Inbox", "-n", "piped"); err != nil {
		t.Fatal(err)
	}
	if e.read(t, "Inbox/piped.md") != "line 1\nline 2\n" {
		t.Fatal("piped content not written")
	}
	// Piped, but a confirmation would be needed: refused, nothing written.
	err := e.run(t, "x", false, "-d", "Inbox", "-n", "piped")
	if !errors.Is(err, ui.ErrNotInteractive) {
		t.Fatalf("append without a terminal: err = %v", err)
	}
	// Piped without -d/-n.
	if err := e.run(t, "x", false); err == nil || !strings.Contains(err.Error(), "-d FOLDER -n NAME") {
		t.Fatalf("err = %v", err)
	}
}

func TestNoteRefusesEscapes(t *testing.T) {
	e := newNoteEnv(t)
	e.setVault(t)
	for _, d := range []string{"../outside", "/etc", ".obsidian"} {
		if err := e.run(t, "", true, "-d", d, "-n", "x", "c"); err == nil {
			t.Errorf("folder %q accepted", d)
		}
	}
	if err := e.run(t, "", true, "-d", "Inbox", "-n", "../../evil", "c"); err != nil {
		t.Fatal(err)
	}
	if e.read(t, "Inbox/evil.md") != "c\n" {
		t.Fatal("sanitized name not used")
	}
}

func TestNoteSearch(t *testing.T) {
	e := newNoteEnv(t)
	e.setVault(t)
	_ = os.WriteFile(filepath.Join(e.vault, "Inbox/a.md"), []byte("Buy milk\n"), 0o644)
	if err := e.run(t, "", false, "search", "MILK"); err != nil {
		t.Fatal(err)
	}
	if got := e.out.String(); got != "Inbox/a.md:1: Buy milk\n" {
		t.Fatalf("search output = %q", got)
	}
}
