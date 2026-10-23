package commands

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/FatPandaC8/mitool/internal/doctor"
)

// DoctorCmd implements cli.Command for "mitool doctor".
type DoctorCmd struct{}

func (c *DoctorCmd) Name() string { return "doctor" }
func (c *DoctorCmd) Help() string { return "Run system and environment diagnostics" }

func (c *DoctorCmd) Run(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("Usage: mitool doctor")
		fmt.Println()
		fmt.Println(c.Help())
		fmt.Println()
		fmt.Println("Checks: config directory, git, ssh-agent, go toolchain, /proc filesystem.")
		return nil
	}

	checks := doctor.DefaultChecks()
	results := doctor.RunAll(checks)

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "STATUS\tCHECK\tDETAIL")

	allOK := true
	for _, r := range results {
		detail := r.Message
		if detail == "" {
			detail = "—"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", r.Status, r.Name, detail)
		if r.Status == doctor.StatusFail {
			allOK = false
		}
	}
	w.Flush()

	fmt.Println()
	if allOK {
		fmt.Println("All checks passed.")
	} else {
		fmt.Fprintln(os.Stderr, "One or more checks failed.")
		return fmt.Errorf("doctor: some checks failed")
	}
	return nil
}
