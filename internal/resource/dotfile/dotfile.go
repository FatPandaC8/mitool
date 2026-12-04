// Package dotfile manages files under $HOME by keeping them in the state
// repo and putting a symlink in their place.
package dotfile

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/FatPandaC8/mitool/internal/reconcile"
	"github.com/FatPandaC8/mitool/internal/secret"
	"github.com/FatPandaC8/mitool/internal/state"
)

// Condition is how a managed path looks on this machine.
type Condition int

// Conditions.
const (
	OK            Condition = iota // symlink into the repo
	Missing                        // nothing at the path
	LinkElsewhere                  // a symlink pointing somewhere else
	Same                           // a real file/dir identical to the repo copy
	Differs                        // a real file/dir that differs (often an app replaced the link)
	SourceMissing                  // the repo has no copy
)

// Status is the inspected state of one managed dotfile.
type Status struct {
	state.DotfileEntry
	Target string // absolute path in $HOME
	Source string // absolute path in the repo
	Cond   Condition
	LinkTo string // for LinkElsewhere
}

// Describe is a one-line explanation.
func (s Status) Describe() string {
	switch s.Cond {
	case OK:
		return "linked"
	case Missing:
		return "missing (not linked yet)"
	case LinkElsewhere:
		return "symlink to " + s.LinkTo + " instead of the repo"
	case Same:
		return "regular file with the repo's content (not linked)"
	case Differs:
		return "replaced by a regular file that differs from the repo (an app may have rewritten it)"
	case SourceMissing:
		return "the repo has no copy at " + s.Source
	}
	return "unknown"
}

// Hint says how to resolve a non-OK status.
func (s Status) Hint() string {
	switch s.Cond {
	case Missing, LinkElsewhere, Same:
		return "mitool apply"
	case Differs:
		return fmt.Sprintf("keep this machine's version: mitool dotfiles add %s · keep the repo's: mitool apply", s.Path)
	case SourceMissing:
		return fmt.Sprintf("restore it from git history, or stop managing it: mitool dotfiles rm %s", s.Path)
	}
	return ""
}

// Target turns "~/x" into an absolute path.
func Target(home, path string) string {
	return filepath.Join(home, strings.TrimPrefix(path, "~/"))
}

// Inspect looks at one entry.
func Inspect(repo state.Repo, home string, e state.DotfileEntry) Status {
	s := Status{DotfileEntry: e, Target: Target(home, e.Path), Source: repo.DotfileSource(e.Path)}
	if _, err := os.Lstat(s.Source); err != nil {
		s.Cond = SourceMissing
		return s
	}
	st, err := os.Lstat(s.Target)
	switch {
	case err != nil:
		s.Cond = Missing
	case st.Mode()&fs.ModeSymlink != 0:
		to, _ := os.Readlink(s.Target)
		if to == s.Source {
			s.Cond = OK
		} else {
			s.Cond, s.LinkTo = LinkElsewhere, to
		}
	case reconcile.SameTree(s.Target, s.Source):
		s.Cond = Same
	default:
		s.Cond = Differs
	}
	return s
}

// InspectAll inspects every managed dotfile.
func InspectAll(st *state.State, home string) []Status {
	var out []Status
	for _, e := range st.Dotfiles() {
		out = append(out, Inspect(st.Repo, home, e))
	}
	return out
}

// Plan returns the actions that make every dotfile a link into the repo.
func Plan(st *state.State, home string) reconcile.Plan {
	var p reconcile.Plan
	for _, s := range InspectAll(st, home) {
		a := reconcile.Action{Phase: reconcile.PhaseDotfiles, Subject: s.Path, Do: linkAction(s.Source, s.Target)}
		switch s.Cond {
		case OK:
			continue
		case SourceMissing:
			p.Problems = append(p.Problems, reconcile.Problem{Subject: s.Path, Msg: s.Describe()})
			continue
		case Missing:
			a.Summary = "create symlink"
		case LinkElsewhere:
			a.Summary, a.Replaces = "point symlink at the repo", "symlink to "+s.LinkTo
		case Same:
			a.Summary, a.Replaces = "replace with symlink", "identical copy"
		case Differs:
			a.Summary, a.Replaces = "replace with the repo's version", "this machine's version, which differs"
		}
		p.Actions = append(p.Actions, a)
	}
	return p
}

func linkAction(source, target string) func(context.Context, *reconcile.Env) error {
	return func(_ context.Context, env *reconcile.Env) error {
		return Link(env.Backup, source, target)
	}
}

// Link makes target a symlink to source, backing up whatever was there.
func Link(b *reconcile.Backup, source, target string) error {
	var saved string
	if _, err := os.Lstat(target); err == nil {
		s, err := b.Move(target)
		if err != nil {
			return fmt.Errorf("back up %s: %w", target, err)
		}
		saved = s
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	if err := os.Symlink(source, target); err != nil {
		if saved != "" {
			_ = b.Restore(saved, target)
		}
		return err
	}
	return nil
}

// Candidate is a path the user wants to start managing.
type Candidate struct {
	Abs      string // absolute path in $HOME
	Path     string // "~/..." form
	Source   string // where it will live in the repo
	Managed  bool   // already in the manifest
	Group    string // its group when managed
	Relink   bool   // already a symlink to the repo: only the manifest is missing
	Findings []secret.Finding
}

// Prepare validates a path for `dotfiles add` without changing anything.
// stateDir is mitool's own local state (backups), which may not be added.
func Prepare(st *state.State, home, stateDir, arg string) (Candidate, error) {
	abs, err := filepath.Abs(arg)
	if err != nil {
		return Candidate{}, err
	}
	rel, err := filepath.Rel(home, abs)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, "../") {
		return Candidate{}, fmt.Errorf("%s is not inside your home directory; only files under ~ can be dotfiles", abs)
	}
	for _, inside := range []string{st.Repo.Root, stateDir} {
		if r, err := filepath.Rel(inside, abs); err == nil && !strings.HasPrefix(r, "..") {
			return Candidate{}, fmt.Errorf("%s is inside %s, which mitool manages itself", abs, inside)
		}
		if r, err := filepath.Rel(abs, inside); err == nil && !strings.HasPrefix(r, "..") {
			return Candidate{}, fmt.Errorf("%s contains %s, which mitool manages itself", abs, inside)
		}
	}
	c := Candidate{Abs: abs, Path: "~/" + filepath.ToSlash(rel)}
	if err := state.ValidateDotfilePath(c.Path); err != nil {
		return Candidate{}, err
	}
	c.Source = st.Repo.DotfileSource(c.Path)
	if e, ok := st.FindDotfile(c.Path); ok {
		c.Managed, c.Group = true, e.Group
	}
	if why := secret.Denied(rel); why != "" {
		return Candidate{}, fmt.Errorf("refusing to add %s: %s", c.Path, why)
	}

	fi, err := os.Lstat(abs)
	if err != nil {
		return Candidate{}, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		to, _ := os.Readlink(abs)
		if to == c.Source {
			if c.Managed {
				return Candidate{}, fmt.Errorf("%s is already managed (group %s)", c.Path, c.Group)
			}
			c.Relink = true
			return c, nil
		}
		return Candidate{}, fmt.Errorf("%s is a symlink to %s; add the file it points to instead", c.Path, to)
	}
	if !fi.Mode().IsRegular() && !fi.IsDir() {
		return Candidate{}, fmt.Errorf("%s is not a regular file or directory", c.Path)
	}
	if fi.IsDir() {
		if p, why := secret.DeniedIn(abs, rel); why != "" {
			return Candidate{}, fmt.Errorf("refusing to add %s: it contains ~/%s (%s); add the files you need one by one", c.Path, p, why)
		}
		if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
			return Candidate{}, fmt.Errorf("%s is a git repository itself; keep it as its own repo", c.Path)
		}
	}
	if err := checkSpecial(abs); err != nil {
		return Candidate{}, err
	}
	c.Findings, err = secret.Scan(abs, c.Path)
	if err != nil {
		return Candidate{}, err
	}
	return c, nil
}

func checkSpecial(root string) error {
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		t := d.Type()
		if t.IsRegular() || t.IsDir() || t&fs.ModeSymlink != 0 {
			return nil
		}
		return fmt.Errorf("%s is a special file (%s); remove it or add the files around it one by one", p, t)
	})
}

// Adopt moves a prepared path into the repo and links it back. If the repo
// already has a copy (re-adopting a file an app rewrote), that copy goes to
// the backup first; the caller must have asked.
func Adopt(st *state.State, b *reconcile.Backup, c Candidate, group string) error {
	if c.Managed {
		group = c.Group
	}
	if !c.Relink {
		if err := os.MkdirAll(filepath.Dir(c.Source), 0o755); err != nil {
			return err
		}
		tmp := c.Source + ".mitool-new"
		_ = os.RemoveAll(tmp)
		if err := reconcile.CopyTree(c.Abs, tmp); err != nil {
			_ = os.RemoveAll(tmp)
			return fmt.Errorf("copy into the repo: %w", err)
		}
		if _, err := os.Lstat(c.Source); err == nil {
			if _, err := b.Move(c.Source); err != nil {
				_ = os.RemoveAll(tmp)
				return fmt.Errorf("back up the repo's old copy: %w", err)
			}
		}
		if err := os.Rename(tmp, c.Source); err != nil {
			return err
		}
		if err := Link(b, c.Source, c.Abs); err != nil {
			return err
		}
	}
	return st.Repo.AddDotfile(group, c.Path)
}

// Release stops managing a dotfile: the symlink becomes a regular copy of the
// repo's content, the repo copy is removed (git history keeps it) and the
// manifest entry is deleted.
func Release(st *state.State, b *reconcile.Backup, s Status) error {
	if s.Cond == SourceMissing {
		return st.Repo.RemoveDotfile(s.Group, s.Path)
	}
	if s.Cond == OK || s.Cond == Missing {
		tmp := s.Target + ".mitool-new"
		_ = os.RemoveAll(tmp)
		if err := os.MkdirAll(filepath.Dir(s.Target), 0o755); err != nil {
			return err
		}
		if err := reconcile.CopyTree(s.Source, tmp); err != nil {
			_ = os.RemoveAll(tmp)
			return err
		}
		if s.Cond == OK {
			if err := os.Remove(s.Target); err != nil { // the symlink only
				_ = os.RemoveAll(tmp)
				return err
			}
		}
		if err := os.Rename(tmp, s.Target); err != nil {
			return err
		}
	}
	// Other conditions: the path in $HOME is the user's own file now; leave it.
	if _, err := b.Move(s.Source); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return st.Repo.RemoveDotfile(s.Group, s.Path)
}
