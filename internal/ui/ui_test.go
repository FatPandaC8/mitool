package ui

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func newTest(input string, tty bool) (*UI, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return New(strings.NewReader(input), &out, &errb, tty), &out, &errb
}

func TestConfirm(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"y\n", true},
		{"YES\n", true},
		{"n\n", false},
		{"\n", false},
		{"whatever\n", false},
	}
	for _, c := range cases {
		u, _, _ := newTest(c.in, true)
		got, err := u.Confirm("go?")
		if err != nil {
			t.Fatalf("%q: %v", c.in, err)
		}
		if got != c.want {
			t.Errorf("Confirm(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestConfirmRefusesWithoutTTY(t *testing.T) {
	u, _, _ := newTest("y\n", false)
	ok, err := u.Confirm("go?")
	if !errors.Is(err, ErrNotInteractive) || ok {
		t.Fatalf("got ok=%v err=%v, want ErrNotInteractive", ok, err)
	}
}

func TestConfirmEOFAborts(t *testing.T) {
	u, _, _ := newTest("", true)
	if _, err := u.Confirm("go?"); !errors.Is(err, ErrAborted) {
		t.Fatalf("got %v, want ErrAborted", err)
	}
}

func TestConfirmStrictNeedsFullYes(t *testing.T) {
	for in, want := range map[string]bool{"y\n": false, "Yes\n": false, "yes\n": true} {
		u, _, _ := newTest(in, true)
		got, err := u.ConfirmStrict("secret?")
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("ConfirmStrict(%q) = %v, want %v", in, got, want)
		}
	}
}

// Regression test for the old `github add` bug: each question created a new
// bufio.Reader, so piped answers after the first were swallowed.
func TestSequentialAsksShareBuffer(t *testing.T) {
	u, _, _ := newTest("alice\nalice@example.com\n", true)
	a, err := u.Ask("user", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := u.Ask("email", "")
	if err != nil {
		t.Fatal(err)
	}
	if a != "alice" || b != "alice@example.com" {
		t.Fatalf("got %q, %q", a, b)
	}
}

func TestAskDefault(t *testing.T) {
	u, _, _ := newTest("\n", true)
	got, err := u.Ask("folder", "Inbox")
	if err != nil || got != "Inbox" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestChooseRetriesUntilValid(t *testing.T) {
	u, _, errb := newTest("x\ni\n", true)
	got, err := u.Choose("?", []Choice{{"a", "add"}, {"i", "ignore"}}, "")
	if err != nil || got != "i" {
		t.Fatalf("got %q, %v", got, err)
	}
	if !strings.Contains(errb.String(), "please answer") {
		t.Errorf("expected a retry hint, got %q", errb.String())
	}
}

func TestTable(t *testing.T) {
	u, out, _ := newTest("", false)
	u.Table([]string{"A", "B"}, [][]string{{"1", "two"}})
	if !strings.Contains(out.String(), "A  B") || !strings.Contains(out.String(), "1  two") {
		t.Fatalf("unexpected table:\n%s", out.String())
	}
}

func TestChooseCaseSensitiveKeys(t *testing.T) {
	choices := []Choice{{Key: "a", Label: "add"}, {Key: "A", Label: "Add all"}, {Key: "i", Label: "ignore"}}
	for in, want := range map[string]string{"a\n": "a", "A\n": "A", "I\n": "i", "add\n": "a", "ADD ALL\n": "A"} {
		var errw strings.Builder
		u := New(strings.NewReader(in), &strings.Builder{}, &errw, true)
		got, err := u.Choose("?", choices, "")
		if err != nil || got != want {
			t.Errorf("%q → %q, %v; want %q", in, got, err, want)
		}
	}
}
