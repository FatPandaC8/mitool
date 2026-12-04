// Package port answers "who is listening on this port?", including the
// cases plain ss/lsof make hard: ports published by containers (where the
// listener is a root-owned proxy or no socket at all) and ports held by
// systemd services (which restart when killed).
package port

import (
	"bufio"
	"context"
	"net"
	"sort"
	"strconv"
	"strings"

	"github.com/FatPandaC8/mitool/internal/procfs"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// Container identifies a container that publishes a port.
type Container struct {
	Runtime string // docker or podman
	ID      string
	Name    string
}

// Listener is one listening address with whoever holds it.
type Listener struct {
	Proto string // tcp or udp
	Addr  string // local address, "*" for any
	Port  int

	PIDs    []int  // processes holding the socket (empty when not visible)
	Process string // name of the main process
	Cmdline string
	User    string
	Owner   procfs.Owner
	// Container is set when the port is published by a container.
	Container *Container
	// Hidden means the socket exists but belongs to a process mitool may not
	// inspect (another user's); run as root to see it.
	Hidden bool
}

// PIDs0 returns the first holder PID, or 0.
func (l Listener) PIDs0() int {
	if len(l.PIDs) == 0 {
		return 0
	}
	return l.PIDs[0]
}

// ManagedBy renders the Owner/Container for display.
func (l Listener) ManagedBy() string {
	switch {
	case l.Container != nil:
		name := l.Container.Name
		if name == "" {
			name = procfs.ShortID(l.Container.ID)
		}
		return "container " + name + " (" + l.Container.Runtime + ")"
	case l.Owner.Kind == procfs.OwnerService:
		return "service " + l.Owner.Name
	case l.Owner.Kind == procfs.OwnerUserService:
		return "user service " + l.Owner.Name
	case l.Owner.Kind == procfs.OwnerApp:
		return "app " + l.Owner.Name
	}
	return "-"
}

// Scanner finds listeners.
type Scanner struct {
	FS  procfs.FS
	Sys sys.Runner
	// Debugf, if set, receives diagnostics (e.g. container runtime errors).
	Debugf func(format string, a ...any)
}

// proxy process names that forward a container's published port.
var proxyComms = map[string]bool{
	"docker-proxy": true, "rootlessport": true, "rootlessport-c": true,
	"pasta": true, "pasta.avx2": true, "slirp4netns": true, "conmon": true,
}

// List returns every listening TCP and UDP address, sorted by port.
func (s *Scanner) List(ctx context.Context) ([]Listener, error) {
	socks, err := s.FS.Sockets()
	if err != nil {
		return nil, err
	}
	owners, err := s.FS.SocketOwners()
	if err != nil {
		return nil, err
	}

	byKey := map[string]*Listener{}
	var order []string
	for _, so := range socks {
		if !so.Listening() {
			continue
		}
		l := Listener{Proto: strings.TrimSuffix(so.Proto, "6"), Addr: displayAddr(so.IP), Port: so.Port}
		key := l.Proto + "|" + l.Addr + "|" + strconv.Itoa(l.Port)
		cur, ok := byKey[key]
		if !ok {
			l.User = procfs.UserName(so.UID)
			cur = &l
			byKey[key] = cur
			order = append(order, key)
		}
		cur.PIDs = appendUnique(cur.PIDs, owners[so.Inode]...)
	}

	out := make([]Listener, 0, len(order))
	needRuntimes := false
	for _, k := range order {
		l := byKey[k]
		s.describe(l)
		if l.Hidden || proxyComms[l.Process] || l.Owner.Kind == procfs.OwnerContainer {
			needRuntimes = true
		}
		out = append(out, *l)
	}
	if needRuntimes {
		out = s.attachContainers(ctx, out)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Port != out[j].Port {
			return out[i].Port < out[j].Port
		}
		return out[i].Proto+out[i].Addr < out[j].Proto+out[j].Addr
	})
	return out, nil
}

// Lookup returns the listeners on one port. Published container ports are
// included even when no socket is visible (iptables-only publishing).
func (s *Scanner) Lookup(ctx context.Context, port int) ([]Listener, error) {
	all, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var out []Listener
	for _, l := range all {
		if l.Port == port {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		for _, p := range s.published(ctx) {
			if p.port == port {
				c := p.c
				out = append(out, Listener{Proto: p.proto, Addr: p.addr, Port: port, Container: &c})
			}
		}
	}
	return out, nil
}

// describe fills in process details, or marks the listener hidden.
func (s *Scanner) describe(l *Listener) {
	if len(l.PIDs) == 0 {
		l.Hidden = true
		return
	}
	sort.Ints(l.PIDs)
	main := s.mainPID(l.PIDs)
	if st, err := s.FS.Status(main); err == nil {
		l.Process = st.Name
		l.User = procfs.UserName(st.UID)
	}
	if args, err := s.FS.Cmdline(main); err == nil {
		l.Cmdline = strings.Join(args, " ")
	}
	if cg, err := s.FS.Cgroup(main); err == nil {
		l.Owner = procfs.ParseOwner(cg)
	}
}

// mainPID picks the process that is not a child of another holder of the
// same socket (nginx master rather than its workers).
func (s *Scanner) mainPID(pids []int) int {
	set := map[int]bool{}
	for _, p := range pids {
		set[p] = true
	}
	for _, p := range pids {
		if st, err := s.FS.Stat(p); err == nil && !set[st.PPID] {
			return p
		}
	}
	return pids[0]
}

// RootPIDs returns the holders whose parent does not also hold the socket.
// Killing those is enough: children follow their parent.
func (s *Scanner) RootPIDs(l Listener) []int {
	set := map[int]bool{}
	for _, p := range l.PIDs {
		set[p] = true
	}
	var out []int
	for _, p := range l.PIDs {
		if st, err := s.FS.Stat(p); err != nil || !set[st.PPID] {
			out = append(out, p)
		}
	}
	return out
}

type publishedPort struct {
	proto string
	addr  string
	port  int
	c     Container
}

func (s *Scanner) attachContainers(ctx context.Context, ls []Listener) []Listener {
	pubs := s.published(ctx)
	ids := map[string]Container{}
	for _, p := range pubs {
		ids[p.c.ID] = p.c
	}
	for i := range ls {
		l := &ls[i]
		if l.Owner.Kind == procfs.OwnerContainer {
			c := Container{Runtime: l.Owner.Runtime, ID: l.Owner.Name}
			for id, known := range ids {
				if strings.HasPrefix(l.Owner.Name, id) {
					c.Name = known.Name
				}
			}
			l.Container = &c
			continue
		}
		if !l.Hidden && !proxyComms[l.Process] {
			continue
		}
		for _, p := range pubs {
			if p.port == l.Port && p.proto == l.Proto && (p.addr == "*" || l.Addr == "*" || p.addr == l.Addr) {
				c := p.c
				l.Container = &c
				break
			}
		}
	}
	return ls
}

// published asks docker and podman (when installed) which ports their
// running containers publish. Failures are not fatal: the runtime may be
// stopped or the user may lack access.
func (s *Scanner) published(ctx context.Context) []publishedPort {
	var out []publishedPort
	for _, rt := range []string{"docker", "podman"} {
		if !sys.Has(s.Sys, rt) {
			continue
		}
		res, err := s.Sys.Run(ctx, sys.Cmd{Name: rt, Args: []string{"ps", "--no-trunc", "--format", "{{.ID}}\t{{.Names}}\t{{.Ports}}"}})
		if err != nil {
			if s.Debugf != nil {
				s.Debugf("%s ps failed: %v", rt, err)
			}
			continue
		}
		out = append(out, ParsePS(rt, string(res.Stdout))...)
	}
	return out
}

// ParsePS parses `<runtime> ps --format '{{.ID}}\t{{.Names}}\t{{.Ports}}'`.
func ParsePS(runtime, out string) []publishedPort {
	var res []publishedPort
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.SplitN(sc.Text(), "\t", 3)
		if len(f) < 3 {
			continue
		}
		c := Container{Runtime: runtime, ID: f[0], Name: f[1]}
		for _, spec := range strings.Split(f[2], ",") {
			res = append(res, parsePortSpec(strings.TrimSpace(spec), c)...)
		}
	}
	return res
}

// parsePortSpec handles "127.0.0.1:5434->5432/tcp", "[::]:80->80/tcp",
// ":::80->80/tcp" and ranges "0.0.0.0:8000-8002->8000-8002/udp".
func parsePortSpec(spec string, c Container) []publishedPort {
	host, rest, ok := strings.Cut(spec, "->")
	if !ok {
		return nil // exposed but not published
	}
	_, proto, _ := strings.Cut(rest, "/")
	if proto == "" {
		proto = "tcp"
	}
	i := strings.LastIndex(host, ":")
	if i < 0 {
		return nil
	}
	addr := strings.Trim(host[:i], "[]")
	if addr == "" || addr == "0.0.0.0" || addr == "::" || addr == ":" {
		addr = "*"
	}
	lo, hi := host[i+1:], ""
	lo, hi, _ = strings.Cut(lo, "-")
	from, err := strconv.Atoi(lo)
	if err != nil {
		return nil
	}
	to := from
	if hi != "" {
		if to, err = strconv.Atoi(hi); err != nil {
			return nil
		}
	}
	var out []publishedPort
	for p := from; p <= to && p-from < 1024; p++ {
		out = append(out, publishedPort{proto: proto, addr: addr, port: p, c: c})
	}
	return out
}

func displayAddr(ip net.IP) string {
	if ip.IsUnspecified() {
		return "*"
	}
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.String()
}

func appendUnique(dst []int, vals ...int) []int {
	for _, v := range vals {
		dup := false
		for _, d := range dst {
			if d == v {
				dup = true
				break
			}
		}
		if !dup {
			dst = append(dst, v)
		}
	}
	return dst
}
