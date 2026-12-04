package note

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/sys"
)

func vault(t *testing.T) Vault {
	t.Helper()
	root := filepath.Join(t.TempDir(), "my vault")
	for _, d := range []string{"Inbox", "Projects/mitool", ".obsidian", ".trash"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	v, err := Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestCleanFolder(t *testing.T) {
	ok := map[string]string{
		"":                  "",
		"/":                 "",
		"Inbox":             "Inbox",
		" Projects/mitool/": "Projects/mitool",
		`Projects\mitool`:   "Projects/mitool",
		"a//b/./c":          "a/b/c",
	}
	for in, want := range ok {
		if got, err := CleanFolder(in); err != nil || got != want {
			t.Errorf("CleanFolder(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"..", "../x", "a/../../b", "/etc", ".obsidian", "a/.git"} {
		if _, err := CleanFolder(bad); err == nil {
			t.Errorf("CleanFolder(%q) should fail", bad)
		}
	}
}

func TestCleanName(t *testing.T) {
	ok := map[string]string{
		"Ý tưởng mới":       "Ý tưởng mới",
		"Ý tưởng: mitool?":  "Ý tưởng mitool",
		"a/b":               "a b",
		"what? #idea [x]|y": "what idea x y",
		"  spaced   out  ":  "spaced out",
		".hidden":           "hidden",
		"note.md":           "note",
		"trailing dots...":  "trailing dots",
		"tab\there\x00ctrl": "tab herectrl",
		"../../etc/passwd":  "etc passwd",
	}
	for in, want := range ok {
		if got, err := CleanName(in); err != nil || got != want {
			t.Errorf("CleanName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "   ", ".md", "...", " . "} {
		if _, err := CleanName(bad); err == nil {
			t.Errorf("CleanName(%q) should fail", bad)
		}
	}
	long, err := CleanName(strings.Repeat("ư", 150)) // 2 bytes each
	if err != nil || len(long) > MaxNameBytes || !strings.HasPrefix(strings.Repeat("ư", 100), long) {
		t.Errorf("long name not cut on a rune boundary: %d bytes", len(long))
	}
}

func TestResolveStaysInside(t *testing.T) {
	v := vault(t)
	tg, err := v.Resolve("Projects/mitool", "plan")
	if err != nil || tg.Path != filepath.Join(v.Root, "Projects/mitool/plan.md") || tg.Rel() != "Projects/mitool/plan.md" {
		t.Fatalf("Resolve = %+v, %v", tg, err)
	}
	// A not-yet-existing folder below an existing one is fine.
	if _, err := v.Resolve("Inbox/new/deeper", "x"); err != nil {
		t.Fatal(err)
	}
	// A symlinked folder pointing outside the vault is refused.
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(v.Root, "escape")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Resolve("escape", "x"); err == nil {
		t.Fatal("symlink escape must be refused")
	}
	if _, err := v.Resolve("escape/sub", "x"); err == nil {
		t.Fatal("symlink escape through a missing subfolder must be refused")
	}
	// A note that is a symlink is refused (writing would land elsewhere).
	if err := os.Symlink(filepath.Join(outside, "t.md"), filepath.Join(v.Root, "Inbox", "link.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Resolve("Inbox", "link"); err == nil {
		t.Fatal("symlinked note must be refused")
	}
}

func TestCreateNeverOverwrites(t *testing.T) {
	v := vault(t)
	tg, _ := v.Resolve("Inbox", "idea")
	if err := Create(tg, "first", false); err != nil {
		t.Fatal(err)
	}
	if err := Create(tg, "second", false); err == nil {
		t.Fatal("Create must refuse an existing note")
	}
	if got, _ := os.ReadFile(tg.Path); string(got) != "first\n" {
		t.Fatalf("content = %q", got)
	}
	// Missing folder without mkdir fails; with mkdir it is created.
	tg2, _ := v.Resolve("New/Sub", "n")
	if err := Create(tg2, "x", false); err == nil {
		t.Fatal("missing folder must not be created without mkdir")
	}
	if err := Create(tg2, "x", true); err != nil {
		t.Fatal(err)
	}
}

func TestAppendSeparators(t *testing.T) {
	v := vault(t)
	for body, want := range map[string]string{
		"":        "new\n",
		"old":     "old\n\nnew\n",
		"old\n":   "old\n\nnew\n",
		"old\n\n": "old\n\nnew\n",
		"o":       "o\n\nnew\n",
	} {
		tg, _ := v.Resolve("Inbox", "a")
		_ = os.WriteFile(tg.Path, []byte(body), 0o644)
		if err := Append(tg, "new\n\n"); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(tg.Path); string(got) != want {
			t.Errorf("append to %q = %q, want %q", body, got, want)
		}
	}
}

func TestFolders(t *testing.T) {
	got := strings.Join(vault(t).Folders(), ",")
	if got != "Inbox,Projects,Projects/mitool" {
		t.Fatalf("Folders = %s", got)
	}
}

func TestDetectVaults(t *testing.T) {
	home := t.TempDir()
	a, b := filepath.Join(home, "A"), filepath.Join(home, "B")
	_ = os.MkdirAll(a, 0o755)
	_ = os.MkdirAll(b, 0o755)
	cfg := filepath.Join(home, ".config/obsidian/obsidian.json")
	_ = os.MkdirAll(filepath.Dir(cfg), 0o755)
	_ = os.WriteFile(cfg, []byte(`{"vaults":{
		"1":{"path":"`+a+`","ts":100},
		"2":{"path":"`+b+`","ts":200,"open":true},
		"3":{"path":"`+home+`/gone","ts":300}}}`), 0o644)
	got := DetectVaults(home)
	if len(got) != 2 || got[0] != b || got[1] != a {
		t.Fatalf("DetectVaults = %v", got)
	}
	if DetectVaults(t.TempDir()) != nil {
		t.Fatal("no obsidian.json → no vaults")
	}
}

func seed(t *testing.T, v Vault) {
	t.Helper()
	files := map[string]string{
		"Inbox/Docker tips.md":    "use compose\nnothing here\n",
		"Projects/mitool/plan.md": "M4: Note search\nother\nDOCKER again\n",
		".obsidian/workspace.md":  "docker in hidden dir\n",
		"Inbox/readme.txt":        "docker in a non-note\n",
		"Projects/time 10:30.md":  "docker with a colon path\n",
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(v.Root, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func render(ms []Match) string {
	var b strings.Builder
	for _, m := range ms {
		b.WriteString(m.Rel)
		if m.Line > 0 {
			b.WriteString(":" + strings.TrimSpace(m.Text))
		}
		b.WriteString("|")
	}
	return b.String()
}

const wantSearch = "Inbox/Docker tips.md|Projects/mitool/plan.md:DOCKER again|Projects/time 10:30.md:docker with a colon path|"

func TestSearchScan(t *testing.T) {
	v := vault(t)
	seed(t, v)
	f := &sys.Fake{Paths: map[string]bool{}} // no rg
	got, err := v.Search(context.Background(), f, "docker")
	if err != nil {
		t.Fatal(err)
	}
	if render(got) != wantSearch {
		t.Fatalf("scan:\n got %s\nwant %s", render(got), wantSearch)
	}
}

func TestSearchRipgrep(t *testing.T) {
	if _, err := exec.LookPath("rg"); err != nil {
		t.Skip("rg not installed")
	}
	v := vault(t)
	seed(t, v)
	got, err := v.Search(context.Background(), &sys.Exec{}, "docker")
	if err != nil {
		t.Fatal(err)
	}
	if render(got) != wantSearch {
		t.Fatalf("rg:\n got %s\nwant %s", render(got), wantSearch)
	}
	none, err := v.Search(context.Background(), &sys.Exec{}, "zzz-not-there")
	if err != nil || len(none) != 0 {
		t.Fatalf("no match: %v, %v", none, err)
	}
}
