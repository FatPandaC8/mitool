package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Paths are the well-known locations mitool reads and writes.
// They follow the XDG base directory spec.
type Paths struct {
	Home       string
	ConfigDir  string // $XDG_CONFIG_HOME/mitool
	ConfigFile string // $XDG_CONFIG_HOME/mitool/config.yaml
	StateDir   string // $XDG_STATE_HOME/mitool: backups, journal (never in git)
	DataDir    string // $XDG_DATA_HOME
	BinDir     string // ~/.local/bin
}

// DefaultPaths resolves Paths from the environment.
func DefaultPaths() (Paths, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return Paths{}, fmt.Errorf("cannot determine your home directory (is $HOME set?): %w", err)
	}
	if home == "" {
		return Paths{}, fmt.Errorf("cannot determine your home directory: $HOME is empty")
	}
	return PathsFor(home, os.Getenv), nil
}

// PathsFor computes Paths for a given home and environment lookup. It is
// separate from DefaultPaths so tests can use a temporary home.
func PathsFor(home string, getenv func(string) string) Paths {
	xdg := func(env, fallback string) string {
		if v := getenv(env); v != "" && filepath.IsAbs(v) {
			return v
		}
		return filepath.Join(home, fallback)
	}
	cfg := filepath.Join(xdg("XDG_CONFIG_HOME", ".config"), "mitool")
	return Paths{
		Home:       home,
		ConfigDir:  cfg,
		ConfigFile: filepath.Join(cfg, "config.yaml"),
		StateDir:   filepath.Join(xdg("XDG_STATE_HOME", ".local/state"), "mitool"),
		DataDir:    xdg("XDG_DATA_HOME", ".local/share"),
		BinDir:     filepath.Join(home, ".local", "bin"),
	}
}

// Expand turns a leading "~" or "~/" into home. Other paths are cleaned.
func Expand(p, home string) string {
	switch {
	case p == "~":
		return home
	case strings.HasPrefix(p, "~/"):
		return filepath.Join(home, p[2:])
	}
	return filepath.Clean(p)
}

// Contract is the inverse of Expand: paths under home become "~/…".
func Contract(p, home string) string {
	p = filepath.Clean(p)
	if p == home {
		return "~"
	}
	if rel, err := filepath.Rel(home, p); err == nil && !strings.HasPrefix(rel, "..") {
		return "~/" + rel
	}
	return p
}
