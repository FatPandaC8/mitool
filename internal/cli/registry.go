package cli

import (
	"fmt"
	"os"
	"sort"
	"text/tabwriter"
)

// Registry maps command names to their implementations and dispatches
// based on os.Args.
type Registry struct {
	cmds map[string]Command
}

// New returns an empty Registry.
func New() *Registry {
	return &Registry{cmds: make(map[string]Command)}
}

// Register adds a Command to the registry. Panics on duplicate names at
// startup rather than silently shadowing a command.
func (r *Registry) Register(c Command) {
	if _, exists := r.cmds[c.Name()]; exists {
		panic("cli: duplicate command registered: " + c.Name())
	}
	r.cmds[c.Name()] = c
}

// Run dispatches args (typically os.Args[1:]) to the matching command.
// If no args are provided or the first arg is -h/--help, the usage listing
// is printed and the process exits 0. Unknown commands exit 1.
func (r *Registry) Run(args []string) {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		r.printUsage()
		os.Exit(0)
	}

	name := args[0]
	cmd, ok := r.cmds[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "mitool: unknown command %q\n\nRun 'mitool --help' for usage.\n", name)
		os.Exit(1)
	}

	if err := cmd.Run(args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// printUsage writes the top-level help listing, sorted alphabetically.
func (r *Registry) printUsage() {
	fmt.Println("Usage: mitool <command> [options]")
	fmt.Println()
	fmt.Println("Commands:")

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)

	names := make([]string, 0, len(r.cmds))
	for n := range r.cmds {
		names = append(names, n)
	}
	sort.Strings(names)

	for _, n := range names {
		fmt.Fprintf(w, "  %s\t%s\n", n, r.cmds[n].Help())
	}
	w.Flush()

	fmt.Println()
	fmt.Println("Run 'mitool <command> --help' for command-specific options.")
}
