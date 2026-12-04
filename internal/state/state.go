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
	Apt      *Apt            `yaml:"apt,omitempty"`
	Dotfiles []Dotfile       `yaml:"dotfiles,omitempty"`
	Scripts  []Script        `yaml:"scripts,omitempty"`
	GitHub   []GitHubAccount `yaml:"github,omitempty"`
}

// Script is the escape hatch for anything mitool has no resource for: a
// shell check (exit 0 = already done; must change nothing) and the shell
// commands that do it. Scripts run last, in declaration order, as your user
// (use sudo inside when needed), from the state repo's directory.
type Script struct {
	Name string `yaml:"name"`
	// Covers names what the script installs (package names, or programs as
	// capture shows them, e.g. ~/.local/bin/gh) so capture stops asking.
	Covers []string `yaml:"covers,omitempty"`
	Check  string   `yaml:"check"`
	Apply  string   `yaml:"apply"`
}

// Apt lists third-party repositories and packages.
type Apt struct {
	Repos    []AptRepo `yaml:"repos,omitempty"`
	Packages []string  `yaml:"packages,omitempty"`
}

// AptRepo is a third-party apt repository, written by apply as
// /etc/apt/sources.list.d/<name>.sources with its key in /etc/apt/keyrings.
type AptRepo struct {
	Name string   `yaml:"name"`
	URIs []string `yaml:"uris"`
	// Suites may contain {codename}, replaced by VERSION_CODENAME from
	// /etc/os-release at apply time.
	Suites        []string `yaml:"suites"`
	Components    []string `yaml:"components,omitempty"`
	Architectures []string `yaml:"architectures,omitempty"`
	// Key is the signing key's file in the state repo (apt-keys/<name>.asc
	// or .gpg). Keys are kept in the repo so a restore does not have to
	// trust whatever a URL serves that day.
	Key string `yaml:"key"`
}

// KeysDir holds apt signing keys inside the state repo.
const KeysDir = "apt-keys"

// IgnoreFile lists what capture should not ask about again.
const IgnoreFile = "ignore.yaml"

// Ignore is ignore.yaml.
type Ignore struct {
	Apt struct {
		Packages []string `yaml:"packages,omitempty"`
		Repos    []string `yaml:"repos,omitempty"`
	} `yaml:"apt,omitempty"`
	Dotfiles []string `yaml:"dotfiles,omitempty"`
	// Binaries are programs installed outside apt (keys as capture shows
	// them, e.g. ~/.local/bin/gh or /opt/Foo).
	Binaries []string `yaml:"binaries,omitempty"`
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
		errs = append(errs, validateApt(name, g.Apt, owner)...)
		for _, sc := range g.Scripts {
			if err := ValidateScript(sc); err != nil {
				errs = append(errs, fmt.Errorf("groups/%s.yaml: %w", name, err))
			}
			key := "script " + sc.Name
			if prev, ok := owner[key]; ok {
				errs = append(errs, fmt.Errorf("%s is listed in both groups/%s.yaml and groups/%s.yaml", key, prev, name))
			}
			owner[key] = name
		}
		for _, a := range g.GitHub {
			if err := ValidateGitHub(a); err != nil {
				errs = append(errs, fmt.Errorf("groups/%s.yaml: %w", name, err))
			}
			key := "github account " + a.Name
			if prev, ok := owner[key]; ok {
				errs = append(errs, fmt.Errorf("%s is listed in both groups/%s.yaml and groups/%s.yaml", key, prev, name))
			}
			owner[key] = name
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
	errs = append(errs, validateGitHubAll(st)...)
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

var (
	repoName = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
	pkgName  = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]+(:[a-z0-9]+)?$`)
)

// ValidatePackage checks a Debian package name (optionally :arch).
func ValidatePackage(p string) error {
	if !pkgName.MatchString(p) {
		return fmt.Errorf("invalid package name %q", p)
	}
	return nil
}

// ValidateRepo checks an apt repository entry.
func ValidateRepo(r AptRepo) error {
	if !repoName.MatchString(r.Name) {
		return fmt.Errorf("apt repo %q: name must be lowercase letters, digits, . _ -", r.Name)
	}
	if len(r.URIs) == 0 || len(r.Suites) == 0 {
		return fmt.Errorf("apt repo %s: uris and suites are required", r.Name)
	}
	for _, u := range r.URIs {
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			return fmt.Errorf("apt repo %s: %q is not an http(s) URI", r.Name, u)
		}
	}
	for _, f := range append(append(append([]string{}, r.Suites...), r.Components...), r.Architectures...) {
		if f == "" || strings.ContainsAny(f, " \t\n#") {
			return fmt.Errorf("apt repo %s: invalid field %q", r.Name, f)
		}
	}
	k := filepath.ToSlash(filepath.Clean(r.Key))
	if !strings.HasPrefix(k, KeysDir+"/") || strings.Contains(k, "..") ||
		(!strings.HasSuffix(k, ".asc") && !strings.HasSuffix(k, ".gpg")) {
		return fmt.Errorf("apt repo %s: key must be a .asc or .gpg file in %s/", r.Name, KeysDir)
	}
	return nil
}

func validateApt(group string, a *Apt, owner map[string]string) []error {
	if a == nil {
		return nil
	}
	var errs []error
	where := "groups/" + group + ".yaml"
	for _, r := range a.Repos {
		if err := ValidateRepo(r); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
		key := "apt repo " + r.Name
		if prev, ok := owner[key]; ok {
			errs = append(errs, fmt.Errorf("%s is listed in both groups/%s.yaml and %s", key, prev, where))
		}
		owner[key] = group
	}
	for _, p := range a.Packages {
		if err := ValidatePackage(p); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		}
		key := "package " + p
		if prev, ok := owner[key]; ok {
			errs = append(errs, fmt.Errorf("%s is listed in both groups/%s.yaml and %s", key, prev, where))
		}
		owner[key] = group
	}
	return errs
}

// PackageEntry is a package with its group.
type PackageEntry struct {
	Name, Group string
}

// RepoEntry is an apt repository with its group.
type RepoEntry struct {
	AptRepo
	Group string
}

// Packages lists every declared package.
func (s *State) Packages() []PackageEntry {
	var out []PackageEntry
	for _, g := range s.Groups {
		if g.Apt != nil {
			for _, p := range g.Apt.Packages {
				out = append(out, PackageEntry{Name: p, Group: g.Name})
			}
		}
	}
	return out
}

// Repos lists every declared apt repository.
func (s *State) Repos() []RepoEntry {
	var out []RepoEntry
	for _, g := range s.Groups {
		if g.Apt != nil {
			for _, r := range g.Apt.Repos {
				out = append(out, RepoEntry{AptRepo: r, Group: g.Name})
			}
		}
	}
	return out
}

// LoadIgnore reads ignore.yaml (missing = empty).
func (r Repo) LoadIgnore() (Ignore, error) {
	var ig Ignore
	data, err := os.ReadFile(filepath.Join(r.Root, IgnoreFile))
	if errors.Is(err, fs.ErrNotExist) {
		return ig, nil
	}
	if err != nil {
		return ig, err
	}
	if err := config.DecodeStrict(data, &ig); err != nil {
		return ig, fmt.Errorf("%s: %w", IgnoreFile, err)
	}
	return ig, nil
}

// ValidateScript checks a script entry.
func ValidateScript(sc Script) error {
	if !repoName.MatchString(sc.Name) {
		return fmt.Errorf("script %q: name must be lowercase letters, digits, . _ -", sc.Name)
	}
	if strings.TrimSpace(sc.Check) == "" || strings.TrimSpace(sc.Apply) == "" {
		return fmt.Errorf("script %s: check and apply are both required (check keeps apply from running twice)", sc.Name)
	}
	return nil
}

// ScriptEntry is a script with its group.
type ScriptEntry struct {
	Script
	Group string
}

// Scripts lists scripts in group order, then declaration order.
func (s *State) Scripts() []ScriptEntry {
	var out []ScriptEntry
	for _, g := range s.Groups {
		for _, sc := range g.Scripts {
			out = append(out, ScriptEntry{Script: sc, Group: g.Name})
		}
	}
	return out
}

// Covered is everything scripts say they install.
func (s *State) Covered() map[string]bool {
	out := map[string]bool{}
	for _, sc := range s.Scripts() {
		for _, c := range sc.Covers {
			out[c] = true
		}
	}
	return out
}

// HasScript reports whether a script name is taken.
func (s *State) HasScript(name string) bool {
	for _, sc := range s.Scripts() {
		if sc.Name == name {
			return true
		}
	}
	return false
}

var nonName = regexp.MustCompile(`[^a-z0-9._-]+`)

// ScriptName turns any label into a valid, unused script name.
func (s *State) ScriptName(label string) string {
	base := strings.Trim(nonName.ReplaceAllString(strings.ToLower(label), "-"), "-.")
	if base == "" {
		base = "script"
	}
	if len(base) > 50 {
		base = base[:50]
	}
	name := base
	for i := 2; s.HasScript(name); i++ {
		name = fmt.Sprintf("%s-%d", base, i)
	}
	return name
}
