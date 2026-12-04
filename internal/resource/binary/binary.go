// Package binary finds programs installed outside apt (downloaded
// binaries, pip --user scripts, npm/pnpm globals, /opt apps) so capture can
// make sure they are not forgotten on the next install.
package binary

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// Found is one capture item: a program, or a group of programs with the
// same origin.
type Found struct {
	Key     string   // stable id for ignore.yaml, e.g. ~/.local/bin/gh
	Label   string   // what capture shows
	Members []string // the files, for groups
	// Check is a shell test that is true when it is installed again.
	Check string
}

// Finder scans the usual places. Root prefixes system paths (tests).
type Finder struct {
	Home string
	Root string
	Sys  sys.Runner
	Self string // mitool's own executable, never reported
}

func (f Finder) short(p string) string { return config.Contract(p, f.Home) }

// shellPath writes p for a check script ($HOME instead of the home path).
func (f Finder) shellPath(p string) string {
	if rel, err := filepath.Rel(f.Home, p); err == nil && !strings.HasPrefix(rel, "..") {
		return `"$HOME/` + filepath.ToSlash(rel) + `"`
	}
	return `"` + p + `"`
}

// Find returns everything found, minus ignored keys.
func (f Finder) Find(ctx context.Context, ignored []string) []Found {
	skip := map[string]bool{}
	for _, k := range ignored {
		skip[k] = true
	}
	var out []Found
	for _, d := range []string{filepath.Join(f.Home, ".local/bin"), filepath.Join(f.Home, "bin")} {
		out = append(out, f.userBin(d)...)
	}
	out = append(out, f.toolDir(filepath.Join(f.Home, "go/bin"), "Go programs (go install)")...)
	out = append(out, f.toolDir(filepath.Join(f.Home, ".cargo/bin"), "Rust toolchain and cargo installs")...)
	out = append(out, f.unowned(ctx)...)
	kept := out[:0]
	for _, x := range out {
		if !skip[x.Key] {
			kept = append(kept, x)
		}
	}
	return kept
}

func executable(fi os.FileInfo) bool { return fi.Mode().IsRegular() && fi.Mode().Perm()&0o111 != 0 }

// userBin classifies ~/.local/bin: pip --user scripts and npm/pnpm global
// links are grouped (one item each); other programs are listed one by one.
func (f Finder) userBin(dir string) []Found {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var python, node, uvpy []string
	var out []Found
	self, _ := filepath.EvalSymlinks(f.Self)
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if target, err := os.Readlink(p); err == nil {
			abs := target
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(dir, target)
			}
			switch {
			case strings.Contains(abs, "/node_modules/"):
				node = append(node, e.Name())
				continue
			case strings.Contains(abs, "/uv/python/"):
				uvpy = append(uvpy, e.Name())
				continue
			case strings.Contains(abs, "/mitool-state/"):
				continue // a managed dotfile
			}
		}
		fi, err := os.Stat(p)
		if err != nil || !executable(fi) {
			continue
		}
		if real, _ := filepath.EvalSymlinks(p); real == self || e.Name() == "mitool" {
			continue
		}
		if isPythonScript(p) {
			python = append(python, e.Name())
			continue
		}
		out = append(out, Found{Key: f.short(p), Label: f.short(p), Check: "test -x " + f.shellPath(p)})
	}
	if len(python) > 0 {
		out = append(out, f.group("python:"+f.short(dir), "Python scripts in "+f.short(dir)+" (pip install --user)", dir, python))
	}
	if len(node) > 0 {
		out = append(out, f.group("node:"+f.short(dir), "npm/pnpm global commands in "+f.short(dir), dir, node))
	}
	if len(uvpy) > 0 {
		out = append(out, f.group("uv-python:"+f.short(dir), "uv-managed Python in "+f.short(dir), dir, uvpy))
	}
	return out
}

func (f Finder) group(key, label, dir string, names []string) Found {
	sort.Strings(names)
	shown := names
	if len(shown) > 6 {
		shown = append(shown[:6:6], "…")
	}
	return Found{Key: key, Label: label + ": " + strings.Join(shown, ", "), Members: names,
		Check: "test -x " + f.shellPath(filepath.Join(dir, names[0]))}
}

// toolDir reports a toolchain's bin directory as one item.
func (f Finder) toolDir(dir, label string) []Found {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		return nil
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return []Found{f.group(f.short(dir), label+" in "+f.short(dir), dir, names)}
}

func isPythonScript(p string) bool {
	fh, err := os.Open(p)
	if err != nil {
		return false
	}
	defer func() { _ = fh.Close() }()
	head := make([]byte, 128)
	n, _ := fh.Read(head)
	line, _, _ := bytes.Cut(head[:n], []byte("\n"))
	return bytes.HasPrefix(line, []byte("#!")) && bytes.Contains(line, []byte("python"))
}

// hasProgram reports whether dir holds an executable file at most depth
// levels down. Unreadable or empty directories (e.g. /opt/containerd, which
// containerd creates for itself) are not applications.
func hasProgram(dir string, depth int) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		if e.Type().IsRegular() {
			if fi, err := e.Info(); err == nil && executable(fi) {
				return true
			}
		} else if e.IsDir() && depth > 1 && hasProgram(p, depth-1) {
			return true
		}
	}
	return false
}

// unowned lists /usr/local/bin programs and /opt applications that no
// package owns.
func (f Finder) unowned(ctx context.Context) []Found {
	var cands []string
	self, _ := filepath.EvalSymlinks(f.Self)
	if entries, err := os.ReadDir(filepath.Join(f.Root+"/", "usr/local/bin")); err == nil {
		for _, e := range entries {
			p := filepath.Join(f.Root+"/", "usr/local/bin", e.Name())
			if real, _ := filepath.EvalSymlinks(p); self != "" && real == self {
				continue
			}
			if fi, err := os.Stat(p); err == nil && executable(fi) {
				cands = append(cands, "/usr/local/bin/"+e.Name())
			}
		}
	}
	if entries, err := os.ReadDir(filepath.Join(f.Root+"/", "opt")); err == nil {
		for _, e := range entries {
			if e.IsDir() && hasProgram(filepath.Join(f.Root+"/", "opt", e.Name()), 2) {
				cands = append(cands, "/opt/"+e.Name())
			}
		}
	}
	if len(cands) == 0 {
		return nil
	}
	owned := map[string]bool{}
	if f.Sys != nil && sys.Has(f.Sys, "dpkg-query") {
		// Exit status 1 just means some paths are not owned: parse anyway.
		res, _ := f.Sys.Run(ctx, sys.Cmd{Name: "dpkg-query", Args: append([]string{"-S"}, cands...)})
		for _, line := range strings.Split(string(res.Stdout), "\n") {
			if _, path, ok := strings.Cut(line, ": "); ok {
				owned[strings.TrimSpace(path)] = true
			}
		}
	}
	var out []Found
	for _, c := range cands {
		if !owned[c] {
			check := "test -x " + c
			if strings.HasPrefix(c, "/opt/") {
				check = "test -d " + c
			}
			out = append(out, Found{Key: c, Label: c, Check: check})
		}
	}
	return out
}
