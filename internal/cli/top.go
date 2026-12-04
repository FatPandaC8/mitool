package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/FatPandaC8/mitool/internal/process"
	"github.com/FatPandaC8/mitool/internal/procfs"
	"github.com/FatPandaC8/mitool/internal/top"
)

func newTopCmd(app *App) *cobra.Command {
	var (
		sortBy   string
		all      bool
		limit    int
		watch    bool
		interval time.Duration
	)
	cmd := &cobra.Command{
		Use:   "top",
		Short: "Show what uses CPU, memory and disk, grouped by app",
		Long: `Show a summary of CPU, memory, swap and disk usage, then the apps using the
most memory. Processes are grouped into apps: a container, a systemd
service, or else all processes running the same executable (so VS Code's
dozens of helpers count as one "code").

Memory is PSS: memory shared between processes is divided between them, so
the numbers add up. Other users' processes can only be measured as RSS
(over-counted); they are marked "~". Run with sudo to measure them exactly.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if sortBy != "mem" && sortBy != "cpu" {
				return fmt.Errorf("invalid --sort %q: use mem or cpu", sortBy)
			}
			if interval < 200*time.Millisecond {
				return errors.New("--interval must be at least 200ms")
			}
			n := limit
			if all {
				n = 0
			}
			if watch {
				return watchTop(cmd.Context(), app, sortBy, n, interval)
			}
			snap, err := takeSnapshot(cmd.Context(), 500*time.Millisecond)
			if err != nil {
				return err
			}
			top.NameContainers(cmd.Context(), app.Sys, snap.Apps)
			renderTop(app.UI.Out, snap, sortBy, n)
			return nil
		},
	}
	f := cmd.Flags()
	f.StringVarP(&sortBy, "sort", "s", "mem", "sort apps by mem or cpu")
	f.IntVarP(&limit, "limit", "n", 15, "number of apps to show")
	f.BoolVarP(&all, "all", "a", false, "show every app")
	f.BoolVarP(&watch, "watch", "w", false, "refresh continuously until Ctrl-C")
	f.DurationVarP(&interval, "interval", "i", 2*time.Second, "refresh interval with --watch")
	_ = cmd.RegisterFlagCompletionFunc("sort", cobra.FixedCompletions([]string{"mem", "cpu"}, cobra.ShellCompDirectiveNoFileComp))
	cmd.AddCommand(newTopKillCmd(app))
	return cmd
}

// takeSnapshot samples for d, returning early with ctx.Err() on Ctrl-C.
func takeSnapshot(ctx context.Context, d time.Duration) (top.Snapshot, error) {
	cancelled := false
	s := &top.Sampler{FS: procfs.Default, Interval: d, Sleep: func(d time.Duration) {
		select {
		case <-ctx.Done():
			cancelled = true
		case <-time.After(d):
		}
	}}
	snap, err := s.Take()
	if cancelled {
		return top.Snapshot{}, ctx.Err()
	}
	return snap, err
}

func watchTop(ctx context.Context, app *App, sortBy string, n int, interval time.Duration) error {
	if !term.IsTerminal(int(os.Stdout.Fd())) {
		return errors.New("--watch needs a terminal; use plain `mitool top` in scripts")
	}
	out := app.UI.Out
	fmt.Fprint(out, "\x1b[?25l") // hide cursor
	defer fmt.Fprint(out, "\x1b[?25h")
	for {
		snap, err := takeSnapshot(ctx, interval)
		if ctx.Err() != nil {
			return nil // Ctrl-C is the normal way out
		}
		if err != nil {
			return err
		}
		top.NameContainers(ctx, app.Sys, snap.Apps)
		rows := n
		if _, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && h > 0 {
			// Besides app rows: CPU, RAM, disks, blank, table header, note,
			// blank, status line.
			fit := h - 7 - len(snap.Summary.Disks)
			if fit < 1 {
				fit = 1
			}
			if rows == 0 || rows > fit {
				rows = fit
			}
		}
		var b strings.Builder
		renderTop(&b, snap, sortBy, rows)
		fmt.Fprintf(&b, "\n%s · every %s · Ctrl-C to quit", time.Now().Format("15:04:05"), interval)
		// Home, draw, clear what is left of the previous frame.
		fmt.Fprint(out, "\x1b[H"+strings.ReplaceAll(b.String(), "\n", "\x1b[K\n")+"\x1b[K\x1b[J")
	}
}

func pct(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}

func renderTop(w io.Writer, snap top.Snapshot, sortBy string, n int) {
	s := snap.Summary
	m := s.Mem
	used := (m.TotalKB - m.AvailableKB) * 1024
	swapUsed := (m.SwapTotalKB - m.SwapFreeKB) * 1024
	fmt.Fprintf(w, "CPU  %5.1f%%   load %.2f %.2f %.2f\n", s.CPU, s.Load[0], s.Load[1], s.Load[2])
	fmt.Fprintf(w, "RAM  %5.1f%%   %s / %s", pct(used, m.TotalKB*1024), top.HumanBytes(used), top.HumanBytes(m.TotalKB*1024))
	if m.SwapTotalKB > 0 {
		fmt.Fprintf(w, "   swap %s / %s", top.HumanBytes(swapUsed), top.HumanBytes(m.SwapTotalKB*1024))
	}
	fmt.Fprintln(w)
	for _, d := range s.Disks {
		fmt.Fprintf(w, "DISK %5.1f%%   %s / %s   %s\n", pct(d.Used, d.Total), top.HumanBytes(d.Used), top.HumanBytes(d.Total), d.Mount)
	}
	fmt.Fprintln(w)

	apps := snap.Apps
	top.Sort(apps, sortBy)
	more := 0
	if n > 0 && len(apps) > n {
		more = len(apps) - n
		apps = apps[:n]
	}
	tw := newTabWriter(w)
	fmt.Fprintln(tw, "APP\tKIND\tMEM\tCPU%\tPROCS")
	approx := false
	for _, a := range apps {
		mem := top.HumanBytes(a.PSS)
		if a.Approx {
			mem = "~" + mem
			approx = true
		}
		kind := string(a.Kind)
		if a.Runtime != "" {
			kind = a.Runtime
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%.1f\t%d\n", truncateName(a.Name, 32), kind, mem, a.CPU, len(a.PIDs))
	}
	_ = tw.Flush()
	var notes []string
	if more > 0 {
		notes = append(notes, fmt.Sprintf("%d more (use --all)", more))
	}
	if approx {
		notes = append(notes, "~ = RSS, run with sudo for exact PSS")
	}
	if len(notes) > 0 {
		fmt.Fprintf(w, "%s\n", strings.Join(notes, " · "))
	}
}

func truncateName(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func newTopKillCmd(app *App) *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "kill <APP>",
		Short: "Terminate every process of an app (always asks first)",
		Long: `Terminate an app as grouped by ` + "`mitool top`" + `: every process running the
same executable, or a systemd service's processes. APP is matched by exact
name, else by unique prefix. Containers are refused (use docker/podman
stop), and so are kernel threads and the processes running mitool itself.`,
		Args: cobra.ExactArgs(1),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, _ string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			snap, err := takeSnapshot(cmd.Context(), 10*time.Millisecond)
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			var names []string
			for _, a := range snap.Apps {
				if a.Kind != top.KindKernel && a.Kind != top.KindContainer {
					names = append(names, a.Name+"\t"+string(a.Kind)+" "+top.HumanBytes(a.PSS))
				}
			}
			return names, cobra.ShellCompDirectiveNoFileComp
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			snap, err := takeSnapshot(cmd.Context(), 200*time.Millisecond)
			if err != nil {
				return err
			}
			top.NameContainers(cmd.Context(), app.Sys, snap.Apps)
			a, cands := top.Find(snap.Apps, args[0])
			if a.Name == "" {
				if len(cands) == 0 {
					return fmt.Errorf("no app named %q; see `mitool top --all`", args[0])
				}
				names := make([]string, len(cands))
				for i, c := range cands {
					names[i] = c.Name
				}
				return fmt.Errorf("%q is ambiguous: %s", args[0], strings.Join(names, ", "))
			}
			switch a.Kind {
			case top.KindKernel:
				return errors.New("kernel threads cannot be killed")
			case top.KindContainer:
				return fmt.Errorf("%s is a container; run: %s stop %s", a.Name, a.Runtime, a.Name)
			}

			mine := top.Ancestors(procfs.Default, os.Getpid())
			var members, skipped []int
			for _, pid := range a.PIDs {
				if mine[pid] {
					skipped = append(skipped, pid)
				} else {
					members = append(members, pid)
				}
			}
			if len(skipped) > 0 {
				app.UI.Warnf("skipping %s: it runs mitool itself", joinPIDs(skipped))
			}
			if len(members) == 0 {
				return fmt.Errorf("nothing to kill in %s", a.Name)
			}
			if a.Kind == top.KindService || a.Kind == top.KindUserSvc {
				flag := ""
				if a.Kind == top.KindUserSvc {
					flag = "--user "
				}
				app.UI.Warnf("%s is a systemd unit and may restart after a kill; `systemctl %sstop %s` is the clean way", a.Name, flag, a.Name)
			}
			q := fmt.Sprintf("Kill %s (%s, %d processes)?", a.Name, top.HumanBytes(a.PSS), len(members))
			if err := app.confirm(q); err != nil {
				return err
			}
			left, err := process.KillGroup(top.RootPIDs(procfs.Default, members), members, force)
			switch {
			case len(left) == 0:
				app.UI.Printf("%s terminated (%d processes)\n", a.Name, len(members))
			case force:
				app.UI.Warnf("%d process(es) of %s survived SIGKILL: %s", len(left), a.Name, joinPIDs(left))
			default:
				app.UI.Warnf("%d process(es) of %s ignored SIGTERM: %s; use --force to send SIGKILL", len(left), a.Name, joinPIDs(left))
			}
			if err != nil {
				return err
			}
			if len(left) > 0 {
				return errSilent
			}
			return nil
		},
	}
	c.Flags().BoolVar(&force, "force", false, "send SIGKILL if a process ignores SIGTERM for 5s")
	return c
}

func joinPIDs(pids []int) string {
	s := make([]string, len(pids))
	for i, p := range pids {
		s[i] = strconv.Itoa(p)
	}
	return "PID " + strings.Join(s, ", ")
}

func newTabWriter(w io.Writer) *tabwriter.Writer {
	return tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
}
