// Package cli defines mitool's commands. Command files stay thin: they parse
// arguments, call into domain packages and render results through ui.
package cli

import (
	"errors"
	"fmt"

	"github.com/FatPandaC8/mitool/internal/config"
	"github.com/FatPandaC8/mitool/internal/sys"
	"github.com/FatPandaC8/mitool/internal/ui"
)

// Exit codes. 2 is reserved for "doctor found drift" so a timer can tell
// drift apart from a broken run.
const (
	ExitOK    = 0
	ExitError = 1
	ExitDrift = 2
)

// ExitCodeError carries a specific exit code up to main.
type ExitCodeError struct {
	Code int
	Err  error
}

func (e *ExitCodeError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit status %d", e.Code)
	}
	return e.Err.Error()
}

func (e *ExitCodeError) Unwrap() error { return e.Err }

// Silent marks an error whose message was already shown to the user.
var errSilent = errors.New("")

// App bundles the dependencies every command needs.
type App struct {
	UI    *ui.UI
	Sys   sys.Runner
	Paths config.Paths
	// Root prefixes system files mitool reads (/etc/apt, /etc/os-release,
	// /var/log/installer). Empty in real use; a fixture dir in tests.
	Root string
}

// Config loads the config file.
func (a *App) Config() (config.Config, error) {
	return config.Load(a.Paths.ConfigFile)
}

// Expand expands "~" relative to the user's home.
func (a *App) Expand(p string) string { return config.Expand(p, a.Paths.Home) }

// confirm asks a yes/no question and converts "no" into ui.ErrAborted.
func (a *App) confirm(q string) error {
	ok, err := a.UI.Confirm(q)
	if err != nil {
		return err
	}
	if !ok {
		return ui.ErrAborted
	}
	return nil
}
