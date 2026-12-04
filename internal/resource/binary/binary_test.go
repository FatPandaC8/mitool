package binary

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/FatPandaC8/mitool/internal/sys"
)

func TestFind(t *testing.T) {
	home, root := t.TempDir(), t.TempDir()
	write := func(p, body string, mode os.FileMode) {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), mode); err != nil {
			t.Fatal(err)
		}
	}
	bin := filepath.Join(home, ".local/bin")
	write(filepath.Join(bin, "gh"), "\x7fELF", 0o755)
	write(filepath.Join(bin, "fastapi"), "#!/usr/bin/python3\nimport x\n", 0o755)
	write(filepath.Join(bin, "pytest"), "#!/usr/bin/env python3\n", 0o755)
	write(filepath.Join(bin, "notes.txt"), "x", 0o644)
	write(filepath.Join(bin, "mitool"), "\x7fELF", 0o755)
	write(filepath.Join(home, ".local/lib/node_modules/npm/bin/npm-cli.js"), "x", 0o755)
	_ = os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", filepath.Join(bin, "npm"))
	write(filepath.Join(home, "go/bin/gopls"), "\x7fELF", 0o755)
	write(filepath.Join(root, "usr/local/bin/ollama"), "\x7fELF", 0o755)
	write(filepath.Join(root, "opt/Obsidian/obsidian"), "x", 0o755)
	write(filepath.Join(root, "opt/OpenCode/opencode"), "x", 0o755)
	write(filepath.Join(root, "opt/containerd/lib/README"), "x", 0o644)  // runtime dir, no program
	write(filepath.Join(root, "usr/local/bin/mitool"), "\x7fELF", 0o755) // mitool itself: never reported

	f := &sys.Fake{}
	f.On("dpkg-query -S", "obsidian: /opt/Obsidian\n", 1)
	found := Finder{Home: home, Root: root, Sys: f, Self: filepath.Join(root, "usr/local/bin/mitool")}.Find(context.Background(), []string{"~/go/bin"})
	var keys []string
	for _, x := range found {
		keys = append(keys, x.Key)
	}
	want := "~/.local/bin/gh,python:~/.local/bin,node:~/.local/bin,/usr/local/bin/ollama,/opt/OpenCode"
	if strings.Join(keys, ",") != want {
		t.Fatalf("keys = %v", keys)
	}
	for _, x := range found {
		switch x.Key {
		case "python:~/.local/bin":
			if len(x.Members) != 2 || !strings.Contains(x.Label, "fastapi, pytest") {
				t.Errorf("python group = %+v", x)
			}
		case "~/.local/bin/gh":
			if x.Check != `test -x "$HOME/.local/bin/gh"` {
				t.Errorf("check = %s", x.Check)
			}
		case "/opt/OpenCode":
			if x.Check != "test -d /opt/OpenCode" {
				t.Errorf("check = %s", x.Check)
			}
		}
	}
}
