// Package state is the state repo: a git repository (default ~/mitool-state)
// that describes this machine so it can be rebuilt after a reinstall.
//
//	mitool.yaml      version of the layout
//	groups/*.yaml    what to restore, split by purpose (one file per group)
//	dotfiles/        dotfile contents, at their path relative to $HOME
//
// Group files are meant to be read and edited by hand; mitool edits them
// through the YAML node tree so comments and order survive.
package state

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/FatPandaC8/mitool/internal/config"
)

// Layout names.
const (
	ManifestFile = "mitool.yaml"
	GroupsDir    = "groups"
	DotfilesDir  = "dotfiles"
	Version      = 1
)

// ErrNotRepo is returned when a directory is not a state repo.
var ErrNotRepo = errors.New("not a mitool state repo")

// Manifest is mitool.yaml.
type Manifest struct {
	Version int `yaml:"version"`
}

// Group is one groups/<name>.yaml file. New resource types add fields here.
type Group struct {
	Dotfiles []Dotfile `yaml:"dotfiles,omitempty"`
}

// Dotfile is a file or directory under $HOME kept in the repo and
// symlinked back. Path is written "~/..." in the manifest.
type Dotfile struct {
	Path string `yaml:"path"`
}

// Repo is a state repo on disk.
type Repo struct {
	Root string
}

// State is a loaded repo: every group, in name order.
type State struct {
	Repo   Repo
	Groups []NamedGroup
}

// NamedGroup is a group with its name.
type NamedGroup struct {
	Name string
	Group
}

// GroupFile returns the file of group name.
func (r Repo) GroupFile(name string) string {
	return filepath.Join(r.Root, GroupsDir, name+".yaml")
}

// DotfileSource is where the repo keeps the content of a "~/..." path.
func (r Repo) DotfileSource(path string) string {
	return filepath.Join(r.Root, DotfilesDir, strings.TrimPrefix(path, "~/"))
}

// Open checks that root is a state repo.
func Open(root string) (Repo, error) {
	data, err := os.ReadFile(filepath.Join(root, ManifestFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Repo{}, fmt.Errorf("%s: %w (no %s)", root, ErrNotRepo, ManifestFile)
	}
	if err != nil {
		return Repo{}, err
	}
	var m Manifest
	if err := config.DecodeStrict(data, &m); err != nil {
		return Repo{}, fmt.Errorf("%s: %w", ManifestFile, err)
	}
	if m.Version != Version {
		return Repo{}, fmt.Errorf("%s: version %d is not supported by this mitool (wants %d); upgrade mitool", ManifestFile, m.Version, Version)
	}
	return Repo{Root: root}, nil
}

// Init creates the layout in root (which may exist but must then be empty
// or already a state repo). It is idempotent and reports whether it
// created anything.
func Init(root string) (bool, error) {
	if _, err := Open(root); err == nil {
		return false, nil
	} else if !errors.Is(err, ErrNotRepo) {
		return false, err
	}
	if entries, err := os.ReadDir(root); err == nil {
		for _, e := range entries {
			if e.Name() != ".git" {
				return false, fmt.Errorf("%s already exists and is not empty; choose another --path", root)
			}
		}
	}
	// 0700: the repo holds private configuration.
	for _, d := range []string{root, filepath.Join(root, GroupsDir), filepath.Join(root, DotfilesDir)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return false, err
		}
	}
	if err := os.Chmod(root, 0o700); err != nil {
		return false, err
	}
	files := map[string]string{
		ManifestFile:                        fmt.Sprintf("# mitool state repo: see https://github.com/FatPandaC8/mitool/blob/main/docs/manifest.md\nversion: %d\n", Version),
		filepath.Join(DotfilesDir, ".keep"): "",
		"README.md": `# mitool state

This repository describes one machine so ` + "`mitool bootstrap`" + ` can rebuild it.

- ` + "`groups/*.yaml`" + `: what to restore, one file per purpose
- ` + "`dotfiles/`" + `: dotfile contents, symlinked back into $HOME

Keep this repository **private**.
`,
	}
	for name, body := range files {
		p := filepath.Join(root, name)
		if _, err := os.Stat(p); err == nil {
			continue
		}
		if err := config.WriteFileAtomic(p, []byte(body), 0o644); err != nil {
			return false, err
		}
	}
	return true, nil
}

var groupName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

// ValidateGroup checks a group name (it becomes a file name).
func ValidateGroup(name string) error {
	if !groupName.MatchString(name) {
		return fmt.Errorf("invalid group %q: use lowercase letters, digits, - and _", name)
	}
	return nil
}

// Load reads every group file.
func (r Repo) Load() (*State, error) {
	files, err := filepath.Glob(filepath.Join(r.Root, GroupsDir, "*.yaml"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	st := &State{Repo: r}
	owner := map[string]string{}
	var errs []error
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".yaml")
		if err := ValidateGroup(name); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", f, err))
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var g Group
		if err := config.DecodeStrict(data, &g); err != nil {
			errs = append(errs, fmt.Errorf("groups/%s.yaml: %w", name, err))
			continue
		}
		for _, d := range g.Dotfiles {
			if err := ValidateDotfilePath(d.Path); err != nil {
				errs = append(errs, fmt.Errorf("groups/%s.yaml: %w", name, err))
			}
			if prev, ok := owner[d.Path]; ok {
				errs = append(errs, fmt.Errorf("%s is listed in both groups/%s.yaml and groups/%s.yaml", d.Path, prev, name))
			}
			owner[d.Path] = name
		}
		st.Groups = append(st.Groups, NamedGroup{Name: name, Group: g})
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return st, nil
}

// ValidateDotfilePath checks the "~/relative" form used in the manifest.
func ValidateDotfilePath(p string) error {
	rel, ok := strings.CutPrefix(p, "~/")
	if !ok {
		return fmt.Errorf("dotfile %q must start with ~/", p)
	}
	if rel == "" || filepath.Clean(rel) != rel || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("dotfile %q is not a clean path below ~", p)
	}
	return nil
}

// DotfileEntry is a dotfile with the group declaring it.
type DotfileEntry struct {
	Dotfile
	Group string
}

// Dotfiles lists every dotfile of every group.
func (s *State) Dotfiles() []DotfileEntry {
	var out []DotfileEntry
	for _, g := range s.Groups {
		for _, d := range g.Dotfiles {
			out = append(out, DotfileEntry{Dotfile: d, Group: g.Name})
		}
	}
	return out
}

// FindDotfile returns the entry for path, if managed.
func (s *State) FindDotfile(path string) (DotfileEntry, bool) {
	for _, e := range s.Dotfiles() {
		if e.Path == path {
			return e, true
		}
	}
	return DotfileEntry{}, false
}
