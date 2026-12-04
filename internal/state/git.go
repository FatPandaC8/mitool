package state

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/FatPandaC8/mitool/internal/sys"
)

// Git answers questions about the repo through the git CLI.
type Git struct {
	Root string
	Sys  sys.Runner
}

func (g Git) out(ctx context.Context, args ...string) (string, error) {
	return sys.Output(ctx, g.Sys, sys.Cmd{Name: "git", Args: append([]string{"-C", g.Root}, args...)})
}

// IsRepo reports whether Root is a git work tree.
func (g Git) IsRepo() bool {
	_, err := os.Stat(filepath.Join(g.Root, ".git"))
	return err == nil
}

// Remote returns the URL of origin, or "".
func (g Git) Remote(ctx context.Context) string {
	u, err := g.out(ctx, "remote", "get-url", "origin")
	if err != nil {
		return ""
	}
	return u
}

// Dirty lists uncommitted changes (porcelain lines).
func (g Git) Dirty(ctx context.Context) ([]string, error) {
	s, err := g.out(ctx, "status", "--porcelain")
	if err != nil || s == "" {
		return nil, err
	}
	return strings.Split(s, "\n"), nil
}

// Unpushed returns how many commits are not on the upstream branch, and
// whether an upstream exists at all.
func (g Git) Unpushed(ctx context.Context) (int, bool) {
	if _, err := g.out(ctx, "rev-parse", "--abbrev-ref", "@{u}"); err != nil {
		return 0, false
	}
	s, err := g.out(ctx, "rev-list", "--count", "@{u}..HEAD")
	if err != nil {
		return 0, true
	}
	n, _ := strconv.Atoi(s)
	return n, true
}

// HasIdentity reports whether git can commit (user.name and user.email).
func (g Git) HasIdentity(ctx context.Context) bool {
	name, err1 := g.out(ctx, "config", "user.name")
	email, err2 := g.out(ctx, "config", "user.email")
	return err1 == nil && err2 == nil && name != "" && email != ""
}

var githubURL = regexp.MustCompile(`^(?:https://github\.com/|ssh://git@[^/]*github[^/]*/|git@[^:]*github[^:]*:)([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// GitHubRepo extracts "owner/repo" from a GitHub remote URL (including
// mitool's git@github-<account>: host aliases).
func GitHubRepo(url string) (string, bool) {
	m := githubURL.FindStringSubmatch(strings.TrimSpace(url))
	if m == nil {
		return "", false
	}
	return m[1] + "/" + m[2], true
}

// Visibility asks GitHub (through gh) whether the remote is public. It
// returns "" when it cannot tell (no gh, not logged in, offline).
func (g Git) Visibility(ctx context.Context, remote string) string {
	repo, ok := GitHubRepo(remote)
	if !ok || !sys.Has(g.Sys, "gh") {
		return ""
	}
	v, err := sys.Output(ctx, g.Sys, sys.Cmd{Name: "gh", Args: []string{"repo", "view", repo, "--json", "visibility", "--jq", ".visibility"}})
	if err != nil {
		return ""
	}
	return strings.ToUpper(v)
}
