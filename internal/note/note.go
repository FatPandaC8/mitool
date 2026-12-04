// Package note writes and searches Markdown notes in an Obsidian vault.
//
// Every path is resolved inside the vault: folders may not climb out with
// "..", be absolute, be hidden (.obsidian, .trash) or escape through a
// symlink. Notes are never overwritten: a new note is created exclusively,
// an existing one is only appended to.
package note

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"
)

// MaxNameBytes keeps file names under the 255-byte limit of ext4 with room
// for the ".md" suffix.
const MaxNameBytes = 200

// Vault is an Obsidian vault directory.
type Vault struct {
	Root string
}

// Open checks that root is an existing directory.
func Open(root string) (Vault, error) {
	st, err := os.Stat(root)
	if err != nil {
		return Vault{}, fmt.Errorf("vault %s: %w", root, err)
	}
	if !st.IsDir() {
		return Vault{}, fmt.Errorf("vault %s is not a directory", root)
	}
	return Vault{Root: filepath.Clean(root)}, nil
}

// CleanFolder validates a vault-relative folder and returns it cleaned
// ("" is the vault root).
func CleanFolder(folder string) (string, error) {
	folder = strings.TrimSpace(strings.ReplaceAll(folder, `\`, "/"))
	if folder == "" || folder == "/" || folder == "." {
		return "", nil
	}
	if filepath.IsAbs(folder) {
		return "", fmt.Errorf("folder %q must be relative to the vault", folder)
	}
	var parts []string
	for _, p := range strings.Split(folder, "/") {
		p = strings.TrimSpace(p)
		switch {
		case p == "" || p == ".":
			continue
		case p == "..":
			return "", fmt.Errorf("folder %q may not go up with \"..\"", folder)
		case strings.HasPrefix(p, "."):
			return "", fmt.Errorf("folder %q: hidden folders like %s are not for notes", folder, p)
		}
		parts = append(parts, p)
	}
	return filepath.Join(parts...), nil
}

// forbidden are characters Obsidian rejects in file names or that break
// [[links]] (#, ^, [, ], |), plus path separators.
const forbidden = `*"\/<>:|?#^[]`

// CleanName turns a user-typed title into a safe file name without ".md".
func CleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	name = strings.TrimSuffix(name, ".md")
	var b strings.Builder
	space := false
	for _, r := range name {
		switch {
		case strings.ContainsRune(forbidden, r), r == '\t':
			r = ' '
		case r < 0x20 || r == 0x7f:
			continue
		}
		if r == ' ' {
			if space {
				continue
			}
			space, r = true, ' '
		} else {
			space = false
		}
		b.WriteRune(r)
	}
	// Leading dots would hide the file; trailing ones confuse the ".md".
	out := strings.Trim(b.String(), " .")
	if out == "" {
		return "", errors.New("note name is empty")
	}
	for len(out) > MaxNameBytes {
		_, size := utf8.DecodeLastRuneInString(out)
		out = out[:len(out)-size]
	}
	return out, nil
}

// Target is where a note goes.
type Target struct {
	Folder    string // vault-relative, "" = root
	Name      string // cleaned, without .md
	Dir, Path string // absolute
}

// Rel is the note's vault-relative path, for messages.
func (t Target) Rel() string { return filepath.Join(t.Folder, t.Name+".md") }

// Resolve validates folder and name and makes sure the result stays inside
// the vault even through symlinked folders.
func (v Vault) Resolve(folder, name string) (Target, error) {
	f, err := CleanFolder(folder)
	if err != nil {
		return Target{}, err
	}
	n, err := CleanName(name)
	if err != nil {
		return Target{}, err
	}
	t := Target{Folder: f, Name: n, Dir: filepath.Join(v.Root, f)}
	t.Path = filepath.Join(t.Dir, n+".md")
	if err := v.inside(t.Dir); err != nil {
		return Target{}, err
	}
	if st, err := os.Lstat(t.Path); err == nil && st.Mode()&fs.ModeSymlink != 0 {
		return Target{}, fmt.Errorf("%s is a symlink; refusing to write through it", t.Rel())
	}
	return t, nil
}

// inside checks that the deepest existing ancestor of dir resolves into the
// vault.
func (v Vault) inside(dir string) error {
	root, err := filepath.EvalSymlinks(v.Root)
	if err != nil {
		return err
	}
	for d := dir; ; d = filepath.Dir(d) {
		real, err := filepath.EvalSymlinks(d)
		if err == nil {
			if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
				return fmt.Errorf("%s leads outside the vault (to %s)", dir, real)
			}
			return nil
		}
		if !errors.Is(err, fs.ErrNotExist) || d == v.Root || d == filepath.Dir(d) {
			return err
		}
	}
}

// Exists reports whether the target's folder and note already exist.
func (t Target) Exists() (dirExists, noteExists bool) {
	if st, err := os.Stat(t.Dir); err == nil && st.IsDir() {
		dirExists = true
	}
	if _, err := os.Stat(t.Path); err == nil {
		noteExists = true
	}
	return
}

// Create writes a new note; it fails if the note exists (never overwrites).
// Missing folders are created only if mkdir is true.
func Create(t Target, content string, mkdir bool) error {
	if mkdir {
		if err := os.MkdirAll(t.Dir, 0o755); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(t.Path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s already exists; not overwriting it", t.Rel())
		}
		return err
	}
	_, werr := f.WriteString(withNewline(content))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

// Append adds content to an existing note, separated by a blank line.
func Append(t Target, content string) error {
	f, err := os.OpenFile(t.Path, os.O_RDWR|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	sep := ""
	if st, err := f.Stat(); err == nil && st.Size() > 0 {
		last := make([]byte, 2)
		n, _ := f.ReadAt(last[:min(2, int(st.Size()))], max(0, st.Size()-2))
		switch tail := string(last[:n]); {
		case strings.HasSuffix(tail, "\n\n"):
		case strings.HasSuffix(tail, "\n"):
			sep = "\n"
		default:
			sep = "\n\n"
		}
	}
	_, werr := f.WriteString(sep + withNewline(content))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	return werr
}

func withNewline(s string) string {
	s = strings.TrimRight(s, "\n")
	return s + "\n"
}

// Folders lists the vault's folders (relative, sorted), skipping hidden ones.
func (v Vault) Folders() []string {
	var out []string
	_ = filepath.WalkDir(v.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return nil
		}
		if p == v.Root {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return filepath.SkipDir
		}
		if rel, err := filepath.Rel(v.Root, p); err == nil {
			out = append(out, rel)
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// DetectVaults returns the vaults Obsidian knows about (from its own
// obsidian.json), existing ones only, the most recently opened first.
func DetectVaults(home string) []string {
	type entry struct {
		Path string `json:"path"`
		TS   int64  `json:"ts"`
	}
	var all []entry
	for _, p := range []string{
		filepath.Join(home, ".config", "obsidian", "obsidian.json"),
		filepath.Join(home, ".var", "app", "md.obsidian.Obsidian", "config", "obsidian", "obsidian.json"),
	} {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var doc struct {
			Vaults map[string]entry `json:"vaults"`
		}
		if json.Unmarshal(data, &doc) != nil {
			continue
		}
		for _, e := range doc.Vaults {
			if st, err := os.Stat(e.Path); err == nil && st.IsDir() {
				all = append(all, e)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].TS > all[j].TS })
	seen := map[string]bool{}
	var out []string
	for _, e := range all {
		if !seen[e.Path] {
			seen[e.Path] = true
			out = append(out, e.Path)
		}
	}
	return out
}
