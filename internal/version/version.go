// Package version holds build metadata injected at link time.
//
// GoReleaser sets these with:
//
//	-X github.com/FatPandaC8/mitool/internal/version.Version={{.Version}}
package version

import "fmt"

// Values are overridden via -ldflags at build time.
var (
	Version = "dev"
	Commit  = "none"
	Date    = "unknown"
)

// String renders a one-line human-readable version description.
func String() string {
	return fmt.Sprintf("mitool %s (commit %s, built %s)", Version, Commit, Date)
}

// IsDev reports whether this binary was built without release metadata.
func IsDev() bool { return Version == "dev" }
