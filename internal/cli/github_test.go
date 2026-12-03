package cli

import "testing"

func TestRewriteRemote(t *testing.T) {
	cases := map[string]string{
		"https://github.com/o/r":       "git@github-work:o/r.git",
		"https://github.com/o/r.git":   "git@github-work:o/r.git",
		"git@github.com:o/r.git":       "git@github-work:o/r.git",
		"ssh://git@github.com/o/r.git": "git@github-work:o/r.git",
		"git@github-personal:o/r.git":  "git@github-work:o/r.git",
	}
	for in, want := range cases {
		got, ok := rewriteRemote(in, "github-work")
		if !ok || got != want {
			t.Errorf("rewriteRemote(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	if _, ok := rewriteRemote("https://gitlab.com/o/r", "github-work"); ok {
		t.Error("non-GitHub remotes must be left alone")
	}
}
