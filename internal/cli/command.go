package cli

// Command is the interface every top-level command must satisfy.
type Command interface {
	// Name returns the word used to invoke this command (e.g. "init", "process").
	Name() string
	// Help returns a single-line description shown in the root usage listing.
	Help() string
	// Run is called with the remaining args after the command name has been
	// consumed. It returns a non-nil error on failure; the registry prints the
	// error and exits with code 1.
	Run(args []string) error
}
