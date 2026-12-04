package cli

import (
	"fmt"
	"strconv"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/process"
	"github.com/FatPandaC8/mitool/internal/procfs"
)

func newProcessCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "process",
		Aliases: []string{"ps"},
		Short:   "Inspect and terminate individual processes",
	}
	cmd.AddCommand(newProcessListCmd(app), newProcessKillCmd(app))
	return cmd
}

func newProcessListCmd(app *App) *cobra.Command {
	var opts process.ListOptions
	c := &cobra.Command{
		Use:   "list",
		Short: "List processes (PID, name, user, CPU%, memory, state, elapsed)",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if !opts.NoCPU {
				app.UI.Debugf("sampling CPU usage for 200ms")
			}
			procs, err := process.ListProcesses(procfs.Default, opts)
			if err != nil {
				return err
			}
			process.FormatTable(app.UI.Out, procs, !opts.NoCPU)
			return nil
		},
	}
	c.Flags().StringVar(&opts.SortBy, "sort", "pid", "sort by: cpu, mem, pid")
	c.Flags().StringVar(&opts.FilterName, "name", "", "only processes whose name contains this text")
	c.Flags().IntVar(&opts.FilterPID, "pid", 0, "only this PID")
	c.Flags().BoolVar(&opts.NoCPU, "no-cpu", false, "skip the 200ms CPU sampling")
	_ = c.RegisterFlagCompletionFunc("sort", cobra.FixedCompletions([]string{"cpu", "mem", "pid"}, cobra.ShellCompDirectiveNoFileComp))
	return c
}

func newProcessKillCmd(app *App) *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "kill <pid>",
		Short: "Terminate a process (SIGTERM, then SIGKILL with --force); always asks first",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			pid, err := strconv.Atoi(args[0])
			if err != nil || pid <= 0 {
				return fmt.Errorf("invalid PID %q: must be a positive integer", args[0])
			}
			p, err := process.GetProcess(procfs.Default, pid)
			if err != nil {
				return err
			}
			if err := app.confirm(fmt.Sprintf("Kill %s (PID %d, user %s)?", p.Name, p.PID, p.User)); err != nil {
				return err
			}
			if err := process.KillProcess(pid, force); err != nil {
				return err
			}
			app.UI.Printf("process %d terminated\n", pid)
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "send SIGKILL if the process ignores SIGTERM for 5s")
	return c
}
