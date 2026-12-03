package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadMissingReturnsDefault(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.State.Path != DefaultStateDir || cfg.Version != 1 {
		t.Fatalf("got %+v", cfg)
	}
}

func TestLoadRejectsUnknownKeys(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.yaml")
	os.WriteFile(p, []byte("version: 1\nnote:\n  valt: ~/vault\n"), 0o644)
	_, err := Load(p)
	if err == nil || !strings.Contains(err.Error(), "valt") {
		t.Fatalf("want unknown-field error mentioning the typo, got %v", err)
	}
}

func TestSaveThenLoadThroughSymlink(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "repo", "config.yaml")
	os.MkdirAll(filepath.Dir(real), 0o755)
	os.WriteFile(real, []byte("version: 1\n"), 0o644)
	link := filepath.Join(dir, "cfg", "config.yaml")
	os.MkdirAll(filepath.Dir(link), 0o755)
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	cfg := Default()
	cfg.Note.Vault = "~/vault"
	if err := Save(link, cfg); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("Save replaced the symlink instead of writing its target")
	}
	got, err := Load(link)
	if err != nil || got.Note.Vault != "~/vault" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestPathsForXDG(t *testing.T) {
	env := map[string]string{"XDG_CONFIG_HOME": "/x/cfg", "XDG_STATE_HOME": "relative/ignored"}
	p := PathsFor("/home/u", func(k string) string { return env[k] })
	if p.ConfigFile != "/x/cfg/mitool/config.yaml" {
		t.Errorf("ConfigFile = %s", p.ConfigFile)
	}
	if p.StateDir != "/home/u/.local/state/mitool" {
		t.Errorf("relative XDG values must be ignored, StateDir = %s", p.StateDir)
	}
}

func TestExpandContract(t *testing.T) {
	home := "/home/u"
	for in, want := range map[string]string{"~": home, "~/a/b": "/home/u/a/b", "/etc/x": "/etc/x"} {
		if got := Expand(in, home); got != want {
			t.Errorf("Expand(%q) = %q", in, got)
		}
	}
	if got := Contract("/home/u/.zshrc", home); got != "~/.zshrc" {
		t.Errorf("Contract = %q", got)
	}
	if got := Contract("/home/user2/x", home); got != "/home/user2/x" {
		t.Errorf("Contract outside home = %q", got)
	}
}
