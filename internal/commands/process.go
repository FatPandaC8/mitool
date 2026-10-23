package commands

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/FatPandaC8/mitool/internal/process"
)

// ProcessCmd implements cli.Command for "mitool process".
type ProcessCmd struct{}

func (c *ProcessCmd) Name() string { return "process" }
func (c *ProcessCmd) Help() string {
	return "Inspect, monitor, and control processes"
}

func (c *ProcessCmd) Run(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printProcessUsage()
		return nil
	}

	switch args[0] {
	case "list":
		return runProcessList(args[1:])
	case "top":
		return runProcessTop(args[1:])
	case "kill":
		return runProcessKill(args[1:])
	case "run":
		return runProcessRun(args[1:])
	default:
		return fmt.Errorf("unknown process command %q — run 'mitool process --help'", args[0])
	}
}

func printProcessUsage() {
	fmt.Println("Usage: mitool process <command> [options]")
	fmt.Println()
	fmt.Println("Commands:")
	fmt.Println("  list               List processes (snapshot)")
	fmt.Println("  top                Live-refreshing process monitor")
	fmt.Println("  kill <pid>         Terminate a process")
	fmt.Println("  run <exe> [args]   Start an executable and print its PID")
	fmt.Println()
	fmt.Println("Run 'mitool process <command> --help' for command-specific options.")
}

// --- list ----------------------------------------------------------------

func runProcessList(args []string) error {
	fs := flag.NewFlagSet("process list", flag.ContinueOnError)
	sortBy := fs.String("sort", "pid", "sort by: cpu, mem, pid")
	filterName := fs.String("name", "", "filter by process name (substring)")
	filterPID := fs.Int("pid", 0, "show only this PID")
	noCPU := fs.Bool("no-cpu", false, "skip CPU sampling (faster)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	opts := process.ListOptions{
		SortBy:     *sortBy,
		FilterName: *filterName,
		FilterPID:  *filterPID,
		NoCPU:      *noCPU,
	}

	if !opts.NoCPU {
		fmt.Fprintln(os.Stderr, "sampling CPU usage (200ms)…")
	}

	procs, err := process.ListProcesses(opts)
	if err != nil {
		return fmt.Errorf("process list: %w", err)
	}

	process.FormatTable(os.Stdout, procs, !opts.NoCPU)
	return nil
}

// --- top -----------------------------------------------------------------

func runProcessTop(args []string) error {
	fs := flag.NewFlagSet("process top", flag.ContinueOnError)
	interval := fs.Float64("interval", 2, "refresh interval in seconds")
	sortBy := fs.String("sort", "cpu", "sort by: cpu, mem, pid")
	filterName := fs.String("name", "", "filter by process name (substring)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if *interval < 0.1 {
		return fmt.Errorf("interval must be >= 0.1 seconds")
	}

	opts := process.ListOptions{
		SortBy:            *sortBy,
		FilterName:        *filterName,
		CPUSampleInterval: time.Duration(*interval / 2 * float64(time.Second)),
	}

	// Catch SIGINT/SIGTERM for a clean exit.
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(quit)

	ticker := time.NewTicker(time.Duration(*interval * float64(time.Second)))
	defer ticker.Stop()

	// Render immediately, then on each tick.
	if err := renderTop(opts); err != nil {
		return err
	}

	for {
		select {
		case <-quit:
			fmt.Println("\nexiting top…")
			return nil
		case <-ticker.C:
			if err := renderTop(opts); err != nil {
				return err
			}
		}
	}
}

// renderTop clears the screen and prints a fresh process table.
func renderTop(opts process.ListOptions) error {
	procs, err := process.ListProcesses(opts)
	if err != nil {
		return fmt.Errorf("process top: %w", err)
	}

	// ANSI clear screen + move to top-left.
	fmt.Print("\033[2J\033[H")
	fmt.Printf("mitool process top  —  %s  (Ctrl+C to exit)\n\n",
		time.Now().Format("15:04:05"))

	process.FormatTable(os.Stdout, procs, true)
	return nil
}

// --- kill ----------------------------------------------------------------

func runProcessKill(args []string) error {
	fs := flag.NewFlagSet("process kill", flag.ContinueOnError)
	force := fs.Bool("force", false, "send SIGKILL if SIGTERM doesn't work within timeout")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	if fs.NArg() < 1 {
		return fmt.Errorf("usage: mitool process kill [--force] <pid>")
	}

	pid, err := strconv.Atoi(fs.Arg(0))
	if err != nil || pid <= 0 {
		return fmt.Errorf("invalid PID %q — must be a positive integer", fs.Arg(0))
	}

	// Verify process exists before attempting kill.
	if _, err := process.GetProcess(pid); err != nil {
		return err
	}

	fmt.Printf("sending SIGTERM to PID %d…\n", pid)
	if err := process.KillProcess(pid, *force); err != nil {
		return fmt.Errorf("kill: %w", err)
	}

	fmt.Printf("process %d terminated\n", pid)
	return nil
}

// --- run -----------------------------------------------------------------

func runProcessRun(args []string) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Println("Usage: mitool process run <executable> [args...]")
		fmt.Println()
		fmt.Println("Start an executable with the given arguments.")
		fmt.Println("The executable is resolved via PATH — no shell interpolation.")
		return nil
	}

	executable := args[0]
	rest := args[1:]

	result, err := process.RunProcess(executable, rest)
	if err != nil {
		return fmt.Errorf("run: %w", err)
	}

	fmt.Printf("started %s (PID %d)\n", result.Cmd, result.PID)
	return nil
}
