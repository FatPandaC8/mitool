package note

import (
	"bufio"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/FatPandaC8/mitool/internal/sys"
)

// Match is one search hit. Line is 0 when the note's name matched.
type Match struct {
	Rel  string // vault-relative path
	Line int
	Text string
}

// Search finds notes whose name or content contains query (case-insensitive,
// literal). It uses ripgrep when installed and a plain scan otherwise.
func (v Vault) Search(ctx context.Context, r sys.Runner, query string) ([]Match, error) {
	out := v.nameMatches(query)
	var content []Match
	var err error
	if r != nil && sys.Has(r, "rg") {
		content, err = v.searchRG(ctx, r, query)
	} else {
		content, err = v.searchScan(query)
	}
	if err != nil {
		return nil, err
	}
	sort.SliceStable(content, func(i, j int) bool {
		if content[i].Rel != content[j].Rel {
			return content[i].Rel < content[j].Rel
		}
		return content[i].Line < content[j].Line
	})
	return append(out, content...), nil
}

func (v Vault) walkNotes(fn func(rel, abs string)) {
	_ = filepath.WalkDir(v.Root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != v.Root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(d.Name(), ".md") {
			if rel, err := filepath.Rel(v.Root, p); err == nil {
				fn(rel, p)
			}
		}
		return nil
	})
}

func (v Vault) nameMatches(query string) []Match {
	q := strings.ToLower(query)
	var out []Match
	v.walkNotes(func(rel, _ string) {
		if strings.Contains(strings.ToLower(strings.TrimSuffix(filepath.Base(rel), ".md")), q) {
			out = append(out, Match{Rel: rel})
		}
	})
	return out
}

func (v Vault) searchScan(query string) ([]Match, error) {
	q := strings.ToLower(query)
	var out []Match
	v.walkNotes(func(rel, abs string) {
		f, err := os.Open(abs)
		if err != nil {
			return
		}
		defer func() { _ = f.Close() }()
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for n := 1; sc.Scan(); n++ {
			if strings.Contains(strings.ToLower(sc.Text()), q) {
				out = append(out, Match{Rel: rel, Line: n, Text: sc.Text()})
			}
		}
	})
	return out, nil
}

func (v Vault) searchRG(ctx context.Context, r sys.Runner, query string) ([]Match, error) {
	res, err := r.Run(ctx, sys.Cmd{Name: "rg", Args: []string{
		"--color=never", "--no-heading", "--line-number", "--with-filename",
		"--ignore-case", "--fixed-strings", "--glob", "*.md", "--", query, ".",
	}, Dir: v.Root})
	if err != nil {
		if code, ok := sys.IsExit(err); ok && code == 1 {
			return nil, nil // rg: no matches
		}
		return nil, err
	}
	var out []Match
	for _, line := range strings.Split(strings.TrimRight(string(res.Stdout), "\n"), "\n") {
		// path:line:text — the path may itself contain ':', so find the
		// first ":<digits>:" after a ".md".
		i := strings.Index(line, ".md:")
		if i < 0 {
			continue
		}
		rel := strings.TrimPrefix(line[:i+3], "./")
		rest := line[i+4:]
		num, text, ok := strings.Cut(rest, ":")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(num)
		if err != nil {
			continue
		}
		out = append(out, Match{Rel: rel, Line: n, Text: text})
	}
	return out, nil
}
