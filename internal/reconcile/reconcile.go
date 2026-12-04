// Package reconcile turns the difference between the state repo and this
// machine into a plan of actions, and runs it.
//
// Rules (from the design):
//   - actions run in fixed phases: apt repos, apt packages, dotfiles,
//     ssh/git, scripts;
//   - apply is additive: it creates and fixes, it never uninstalls;
//   - nothing is deleted: whatever an action replaces is first moved to a
//     timestamped backup under ~/.local/state/mitool/backup;
//   - a failing action does not stop the others; everything is journaled.
package reconcile

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/FatPandaC8/mitool/internal/sys"
)

// Phase orders actions.
type Phase int

// Phases, in execution order.
const (
	PhaseAptRepos Phase = iota + 1
	PhaseAptPackages
	PhaseDotfiles
	PhaseGit
	PhaseScripts
)

func (p Phase) String() string {
	switch p {
	case PhaseAptRepos:
		return "apt repositories"
	case PhaseAptPackages:
		return "apt packages"
	case PhaseDotfiles:
		return "dotfiles"
	case PhaseGit:
		return "ssh & git"
	case PhaseScripts:
		return "scripts"
	}
	return fmt.Sprintf("phase %d", int(p))
}

// Env is what actions may use.
type Env struct {
	Home    string
	Sys     sys.Runner
	Backup  *Backup
	Journal *Journal
	// Wait, when set (a terminal is attached), shows prompt and waits for
	// the user: true to go on, false to skip. Out is where actions talk to
	// the user while they run.
	Wait func(prompt string) (bool, error)
	Out  io.Writer
}

// Action is one change.
type Action struct {
	Phase   Phase
	Subject string // what it touches, e.g. "~/.gitconfig"
	Summary string // what it does, e.g. "create symlink"
	// Replaces describes what is moved to the backup first, if anything.
	Replaces string
	Sudo     bool
	Do       func(ctx context.Context, env *Env) error
}

// Problem is something wrong that no action can fix.
type Problem struct {
	Subject, Msg string
}

// Plan is the ordered list of actions.
type Plan struct {
	Actions  []Action
	Problems []Problem
}

// Add appends another plan.
func (p *Plan) Add(o Plan) {
	p.Actions = append(p.Actions, o.Actions...)
	p.Problems = append(p.Problems, o.Problems...)
}

// Sort orders actions by phase, keeping declaration order inside a phase.
func (p *Plan) Sort() {
	sort.SliceStable(p.Actions, func(i, j int) bool { return p.Actions[i].Phase < p.Actions[j].Phase })
}

// Empty reports whether there is nothing to do or report.
func (p *Plan) Empty() bool { return len(p.Actions) == 0 && len(p.Problems) == 0 }

// Result is the outcome of one action.
type Result struct {
	Action Action
	Err    error
}

// Execute runs every action in order, continuing after failures. done, if
// set, is called after each action, so results can be shown as they come.
func Execute(ctx context.Context, p Plan, env *Env, done func(Result)) []Result {
	out := make([]Result, 0, len(p.Actions))
	for _, a := range p.Actions {
		var r Result
		if ctx.Err() != nil {
			r = Result{Action: a, Err: ctx.Err()}
		} else {
			r = Result{Action: a, Err: a.Do(ctx, env)}
			res := "ok"
			if r.Err != nil {
				res = "FAILED: " + r.Err.Error()
			}
			env.Journal.Log("apply", a.Subject, a.Summary+": "+res)
		}
		out = append(out, r)
		if done != nil {
			done(r)
		}
	}
	return out
}

// Backup moves files out of the way instead of deleting them.
type Backup struct {
	Root string // e.g. ~/.local/state/mitool/backup/20261204-101500
	Home string
}

// NewBackup returns the backup area for one run.
func NewBackup(stateDir, home string, now time.Time) *Backup {
	return &Backup{Root: filepath.Join(stateDir, "backup", now.Format("20060102-150405")), Home: home}
}

// Move moves path (absolute) into the backup, keeping its path relative to
// $HOME, and returns where it went.
func (b *Backup) Move(path string) (string, error) {
	dst, err := b.dest(path)
	if err != nil {
		return "", err
	}
	if err := os.Rename(path, dst); err != nil {
		if !errors.Is(err, syscall.EXDEV) {
			return "", err
		}
		if err := CopyTree(path, dst); err != nil {
			return "", err
		}
		if err := os.RemoveAll(path); err != nil {
			return "", err
		}
	}
	return dst, nil
}

// Copy saves a copy of path (a file or directory) into the backup before it
// is edited in place, and returns where it went.
func (b *Backup) Copy(path string) (string, error) {
	dst, err := b.dest(path)
	if err != nil {
		return "", err
	}
	return dst, CopyTree(path, dst)
}

func (b *Backup) dest(path string) (string, error) {
	rel, err := filepath.Rel(b.Home, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		rel = strings.TrimPrefix(path, string(filepath.Separator))
	}
	dst := filepath.Join(b.Root, rel)
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", err
	}
	if err := os.Chmod(filepath.Dir(b.Root), 0o700); err != nil {
		return "", err
	}
	if _, err := os.Lstat(dst); err == nil {
		dst += fmt.Sprintf(".%d", time.Now().UnixNano())
	}
	return dst, nil
}

// Restore puts a moved path back.
func (b *Backup) Restore(saved, path string) error {
	return os.Rename(saved, path)
}

// Journal is the append-only log of what mitool changed.
type Journal struct {
	Path string
	Now  func() time.Time
}

// Log appends one line. Journal errors never fail a run.
func (j *Journal) Log(cmd, subject, msg string) {
	if j == nil || j.Path == "" {
		return
	}
	now := time.Now
	if j.Now != nil {
		now = j.Now
	}
	if err := os.MkdirAll(filepath.Dir(j.Path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(j.Path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return
	}
	line := strings.Join([]string{now().UTC().Format(time.RFC3339), cmd, subject, strings.ReplaceAll(msg, "\n", " ")}, "\t")
	_, _ = fmt.Fprintln(f, line)
	_ = f.Close()
}

// CopyTree copies a file, symlink or directory tree, keeping permissions.
// Special files (sockets, devices, fifos) are refused.
func CopyTree(src, dst string) error {
	st, err := os.Lstat(src)
	if err != nil {
		return err
	}
	switch {
	case st.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(src)
		if err != nil {
			return err
		}
		return os.Symlink(target, dst)
	case st.IsDir():
		if err := os.MkdirAll(dst, st.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, e := range entries {
			if err := CopyTree(filepath.Join(src, e.Name()), filepath.Join(dst, e.Name())); err != nil {
				return err
			}
		}
		return os.Chmod(dst, st.Mode().Perm())
	case st.Mode().IsRegular():
		in, err := os.Open(src)
		if err != nil {
			return err
		}
		defer func() { _ = in.Close() }()
		out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, st.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			_ = out.Close()
			return err
		}
		return out.Close()
	}
	return fmt.Errorf("%s is a special file (%s); only files, directories and symlinks can be managed", src, st.Mode().Type())
}

// SameTree reports whether two paths have identical content (files, links
// and directory trees). Permissions are not compared.
func SameTree(a, b string) bool {
	sa, err1 := os.Lstat(a)
	sb, err2 := os.Lstat(b)
	if err1 != nil || err2 != nil || sa.Mode().Type() != sb.Mode().Type() {
		return false
	}
	switch {
	case sa.Mode()&fs.ModeSymlink != 0:
		ta, _ := os.Readlink(a)
		tb, _ := os.Readlink(b)
		return ta == tb
	case sa.IsDir():
		ea, err1 := os.ReadDir(a)
		eb, err2 := os.ReadDir(b)
		if err1 != nil || err2 != nil || len(ea) != len(eb) {
			return false
		}
		for i := range ea {
			if ea[i].Name() != eb[i].Name() || !SameTree(filepath.Join(a, ea[i].Name()), filepath.Join(b, eb[i].Name())) {
				return false
			}
		}
		return true
	case sa.Mode().IsRegular():
		if sa.Size() != sb.Size() {
			return false
		}
		da, err1 := os.ReadFile(a)
		db, err2 := os.ReadFile(b)
		return err1 == nil && err2 == nil && string(da) == string(db)
	}
	return false
}
