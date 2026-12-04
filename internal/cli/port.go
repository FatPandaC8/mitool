package cli

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FatPandaC8/mitool/internal/port"
	"github.com/FatPandaC8/mitool/internal/process"
	"github.com/FatPandaC8/mitool/internal/procfs"
)

func (a *App) portScanner() *port.Scanner {
	return &port.Scanner{FS: procfs.Default, Sys: a.Sys, Debugf: a.UI.Debugf}
}

func parsePort(s string) (int, error) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 || n > 65535 {
		return 0, fmt.Errorf("invalid port %q: must be 1-65535", s)
	}
	return n, nil
}

func newPortCmd(app *App) *cobra.Command {
	var udp bool
	cmd := &cobra.Command{
		Use:   "port [PORT]",
		Short: "Show who listens on a port (all listening ports without an argument)",
		Long: `Show which process listens on a TCP/UDP port, including ports published
by docker/podman containers and ports held by systemd services.

Without an argument, list every listening TCP port (add --udp for UDP).`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s := app.portScanner()
			if len(args) == 0 {
				all, err := s.List(cmd.Context())
				if err != nil {
					return err
				}
				ls := all[:0]
				for _, l := range all {
					if l.Proto == "tcp" || udp {
						ls = append(ls, l)
					}
				}
				renderListeners(app, ls)
				if hidden(ls) {
					app.UI.Infof("\n? = held by another user's process; run with sudo to see it")
				}
				return nil
			}
			p, err := parsePort(args[0])
			if err != nil {
				return err
			}
			ls, err := s.Lookup(cmd.Context(), p)
			if err != nil {
				return err
			}
			if len(ls) == 0 {
				app.UI.Printf("nothing is listening on port %d\n", p)
				return nil
			}
			renderListeners(app, ls)
			shown := map[string]bool{}
			for _, l := range ls {
				key := l.ManagedBy() + l.User + strconv.FormatBool(l.Hidden) + strconv.Itoa(l.PIDs0())
				if !shown[key] {
					shown[key] = true
					explain(app, l)
				}
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&udp, "udp", false, "also list UDP sockets (only when listing all ports)")
	cmd.AddCommand(newPortKillCmd(app))
	return cmd
}

func hidden(ls []port.Listener) bool {
	for _, l := range ls {
		if l.Hidden && l.Container == nil {
			return true
		}
	}
	return false
}

func renderListeners(app *App, ls []port.Listener) {
	rows := make([][]string, 0, len(ls))
	for _, l := range ls {
		pid, proc := "?", "?"
		if len(l.PIDs) > 0 {
			pid = strconv.Itoa(l.PIDs[0])
			if len(l.PIDs) > 1 {
				pid += fmt.Sprintf(" (+%d)", len(l.PIDs)-1)
			}
			proc = l.Process
		} else if l.Container != nil {
			pid, proc = "-", "-"
		}
		rows = append(rows, []string{l.Proto, l.Addr, strconv.Itoa(l.Port), pid, proc, l.User, l.ManagedBy()})
	}
	app.UI.Table([]string{"PROTO", "ADDRESS", "PORT", "PID", "PROCESS", "USER", "MANAGED BY"}, rows)
}

func explain(app *App, l port.Listener) {
	switch {
	case l.Container != nil:
		name := l.Container.Name
		if name == "" {
			name = procfs.ShortID(l.Container.ID)
		}
		app.UI.Infof("\nport %d is published by container %s; stop it with: %s stop %s", l.Port, name, l.Container.Runtime, name)
	case l.Hidden:
		app.UI.Infof("\nport %d is held by a process of user %s that you may not inspect; run: sudo mitool port %d", l.Port, l.User, l.Port)
	default:
		if l.Cmdline != "" {
			app.UI.Infof("\ncommand: %s", l.Cmdline)
		}
		switch l.Owner.Kind {
		case procfs.OwnerService:
			app.UI.Infof("managed by systemd: stop it with `sudo systemctl stop %s` (a kill may be undone by a restart)", l.Owner.Name)
		case procfs.OwnerUserService:
			app.UI.Infof("managed by systemd --user: stop it with `systemctl --user stop %s`", l.Owner.Name)
		}
	}
}

func newPortKillCmd(app *App) *cobra.Command {
	var force bool
	c := &cobra.Command{
		Use:   "kill <PORT>",
		Short: "Terminate the process listening on a port (always asks first)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := parsePort(args[0])
			if err != nil {
				return err
			}
			s := app.portScanner()
			ls, err := s.Lookup(cmd.Context(), p)
			if err != nil {
				return err
			}
			if len(ls) == 0 {
				return fmt.Errorf("nothing is listening on port %d", p)
			}
			var pids []int
			var services []string
			seen := map[int]bool{}
			for _, l := range ls {
				switch {
				case l.Container != nil:
					name := l.Container.Name
					if name == "" {
						name = procfs.ShortID(l.Container.ID)
					}
					return fmt.Errorf("port %d belongs to container %s; killing its proxy would not stop it. Run: %s stop %s",
						p, name, l.Container.Runtime, name)
				case l.Hidden:
					return fmt.Errorf("port %d is held by a process of user %s that you may not inspect or signal; run: sudo mitool port kill %d", p, l.User, p)
				}
				if l.Owner.Kind == procfs.OwnerService || l.Owner.Kind == procfs.OwnerUserService {
					services = append(services, l.Owner.Name)
				}
				for _, pid := range s.RootPIDs(l) {
					if !seen[pid] {
						seen[pid] = true
						pids = append(pids, pid)
					}
				}
			}
			renderListeners(app, ls)
			for _, svc := range services {
				app.UI.Warnf("%s is a systemd unit and may restart after a kill; `systemctl stop %s` is the clean way", svc, svc)
			}
			names := make([]string, 0, len(pids))
			for _, pid := range pids {
				name := "?"
				if st, err := procfs.Default.Status(pid); err == nil {
					name = st.Name
				}
				names = append(names, fmt.Sprintf("%s (PID %d)", name, pid))
			}
			if err := app.confirm(fmt.Sprintf("Kill %s?", strings.Join(names, ", "))); err != nil {
				return err
			}
			var errs []error
			for _, pid := range pids {
				if err := process.KillProcess(pid, force); err != nil {
					errs = append(errs, err)
					continue
				}
				app.UI.Printf("process %d terminated\n", pid)
			}
			return errors.Join(errs...)
		},
	}
	c.Flags().BoolVar(&force, "force", false, "send SIGKILL if a process ignores SIGTERM for 5s")
	return c
}
