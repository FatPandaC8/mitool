package cli

import (
	"errors"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/doctor"
)

func newDoctorCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "doctor",
		Short: "Check this machine and mitool's setup",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			results := doctor.RunAll(doctor.DefaultChecks())
			rows := make([][]string, 0, len(results))
			failed := false
			for _, r := range results {
				msg := r.Message
				if msg == "" {
					msg = "—"
				}
				rows = append(rows, []string{r.Status.String(), r.Name, msg})
				failed = failed || r.Status == doctor.StatusFail
			}
			app.UI.Table([]string{"STATUS", "CHECK", "DETAIL"}, rows)
			if failed {
				return &ExitCodeError{Code: ExitError, Err: errors.New("one or more checks failed")}
			}
			return nil
		},
	}
}
