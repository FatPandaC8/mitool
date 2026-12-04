// Package ui owns everything mitool prints and every question it asks.
//
// Policy (decided in the design debate):
//   - Every destructive action asks for confirmation. There is no --yes flag.
//   - Without an interactive terminal on stdin, destructive actions are
//     refused instead of being auto-confirmed.
//   - Prompts are written to stderr so stdout stays clean for piping.
package ui

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"golang.org/x/term"
)

// ErrNotInteractive is returned when a question must be answered but no
// terminal is attached to stdin.
var ErrNotInteractive = errors.New(
	"this needs an answer from you, but stdin is not an interactive terminal; run the command directly in a terminal",
)

// ErrAborted is returned when the user declines a confirmation.
var ErrAborted = errors.New("aborted")

// UI is the single entry point for user-facing output and input.
type UI struct {
	Out     io.Writer
	Err     io.Writer
	Verbose bool

	in  *bufio.Reader // one shared reader: never lose buffered input between questions
	tty bool
}

// New builds a UI. tty states whether in is an interactive terminal.
func New(in io.Reader, out, errw io.Writer, tty bool) *UI {
	return &UI{Out: out, Err: errw, in: bufio.NewReader(in), tty: tty}
}

// NewStd builds a UI on the process's standard streams.
func NewStd() *UI {
	return New(os.Stdin, os.Stdout, os.Stderr, term.IsTerminal(int(os.Stdin.Fd())))
}

// Interactive reports whether questions can be asked.
func (u *UI) Interactive() bool { return u.tty }

// Printf writes to stdout.
func (u *UI) Printf(format string, a ...any) { fmt.Fprintf(u.Out, format, a...) }

// Println writes a line to stdout.
func (u *UI) Println(a ...any) { fmt.Fprintln(u.Out, a...) }

// Warnf writes a warning line to stderr.
func (u *UI) Warnf(format string, a ...any) {
	fmt.Fprintf(u.Err, "warning: "+format+"\n", a...)
}

// Infof writes an informational line to stderr (progress, hints).
func (u *UI) Infof(format string, a ...any) {
	fmt.Fprintf(u.Err, format+"\n", a...)
}

// Debugf writes to stderr only in verbose mode.
func (u *UI) Debugf(format string, a ...any) {
	if u.Verbose {
		fmt.Fprintf(u.Err, "· "+format+"\n", a...)
	}
}

func (u *UI) readLine() (string, error) {
	line, err := u.in.ReadString('\n')
	switch {
	case err == nil:
	case errors.Is(err, io.EOF) && line != "": // last line without a newline
	case errors.Is(err, io.EOF):
		return "", ErrAborted
	default:
		return "", err
	}
	return strings.TrimSpace(line), nil
}

// Confirm asks a yes/no question that defaults to "no".
// It returns ErrNotInteractive when no terminal is attached.
func (u *UI) Confirm(question string) (bool, error) {
	if !u.tty {
		return false, ErrNotInteractive
	}
	fmt.Fprintf(u.Err, "%s [y/N] ", question)
	ans, err := u.readLine()
	if err != nil {
		return false, err
	}
	switch strings.ToLower(ans) {
	case "y", "yes":
		return true, nil
	}
	return false, nil
}

// ConfirmStrict asks a question that only the full word "yes" accepts.
// Used where a reflexive "y" would cause irreversible damage (secrets).
func (u *UI) ConfirmStrict(question string) (bool, error) {
	if !u.tty {
		return false, ErrNotInteractive
	}
	fmt.Fprintf(u.Err, "%s Type \"yes\" to continue: ", question)
	ans, err := u.readLine()
	if err != nil {
		return false, err
	}
	return ans == "yes", nil
}

// Ask asks a free-form question. def is returned for an empty answer.
func (u *UI) Ask(question, def string) (string, error) {
	if !u.tty {
		return "", ErrNotInteractive
	}
	if def != "" {
		fmt.Fprintf(u.Err, "%s [%s]: ", question, def)
	} else {
		fmt.Fprintf(u.Err, "%s: ", question)
	}
	ans, err := u.readLine()
	if err != nil {
		return "", err
	}
	if ans == "" {
		return def, nil
	}
	return ans, nil
}

// Choice is one answer of Choose. Key is what the user types.
type Choice struct {
	Key   string
	Label string
}

// Choose asks the user to pick one of choices by key. It keeps asking until
// a valid key is entered. An empty answer selects def when def is non-empty.
func (u *UI) Choose(question string, choices []Choice, def string) (string, error) {
	if !u.tty {
		return "", ErrNotInteractive
	}
	parts := make([]string, 0, len(choices))
	for _, c := range choices {
		parts = append(parts, fmt.Sprintf("[%s]%s", c.Key, strings.TrimPrefix(c.Label, c.Key)))
	}
	for {
		fmt.Fprintf(u.Err, "%s %s ", question, strings.Join(parts, " "))
		ans, err := u.readLine()
		if err != nil {
			return "", err
		}
		if ans == "" && def != "" {
			return def, nil
		}
		// An exact key wins, so "a" and "A" can mean different things.
		for _, c := range choices {
			if ans == c.Key {
				return c.Key, nil
			}
		}
		low := strings.ToLower(ans)
		for _, c := range choices {
			if low == strings.ToLower(c.Key) || low == strings.ToLower(c.Label) {
				return c.Key, nil
			}
		}
		fmt.Fprintln(u.Err, "  please answer with one of the keys in brackets")
	}
}

// Table renders rows under headers, aligned with spaces.
func (u *UI) Table(headers []string, rows [][]string) {
	tw := tabwriter.NewWriter(u.Out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(headers, "\t"))
	for _, r := range rows {
		fmt.Fprintln(tw, strings.Join(r, "\t"))
	}
	tw.Flush()
}

// ReadAll reads everything piped to stdin (for content given as input
// rather than typed at a prompt). It refuses on a terminal, where it would
// silently wait for Ctrl-D.
func (u *UI) ReadAll() (string, error) {
	if u.tty {
		return "", errors.New("stdin is a terminal, not piped input")
	}
	data, err := io.ReadAll(u.in)
	return string(data), err
}
