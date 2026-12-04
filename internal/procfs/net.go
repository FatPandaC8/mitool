package procfs

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
)

// Socket is one line of /proc/net/{tcp,tcp6,udp,udp6}.
type Socket struct {
	Proto string // tcp, tcp6, udp, udp6
	IP    net.IP
	Port  int
	State int
	UID   int
	Inode uint64
}

// Listening reports whether the socket accepts connections: TCP LISTEN, or
// a UDP socket bound to a port and not connected to a peer.
func (s Socket) Listening() bool {
	if strings.HasPrefix(s.Proto, "tcp") {
		return s.State == 0x0A
	}
	return s.State == 0x07 && s.Port != 0
}

// Sockets reads every TCP and UDP socket of mitool's network namespace.
func (fs FS) Sockets() ([]Socket, error) {
	var out []Socket
	for _, proto := range []string{"tcp", "tcp6", "udp", "udp6"} {
		data, err := os.ReadFile(fs.path("net", proto))
		if errors.Is(err, os.ErrNotExist) {
			continue // e.g. IPv6 disabled
		}
		if err != nil {
			return nil, err
		}
		socks, err := ParseSockets(proto, data)
		if err != nil {
			return nil, fmt.Errorf("/proc/net/%s: %w", proto, err)
		}
		out = append(out, socks...)
	}
	return out, nil
}

// ParseSockets parses the content of a /proc/net/{tcp,udp}[6] file.
func ParseSockets(proto string, data []byte) ([]Socket, error) {
	var out []Socket
	sc := bufio.NewScanner(bytes.NewReader(data))
	first := true
	for sc.Scan() {
		if first { // header
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 10 {
			continue
		}
		addr, port, ok := strings.Cut(f[1], ":")
		if !ok {
			return nil, fmt.Errorf("bad local address %q", f[1])
		}
		ip, err := parseHexIP(addr)
		if err != nil {
			return nil, err
		}
		p, err := strconv.ParseUint(port, 16, 16)
		if err != nil {
			return nil, fmt.Errorf("bad port %q", port)
		}
		st, err := strconv.ParseUint(f[3], 16, 8)
		if err != nil {
			return nil, fmt.Errorf("bad state %q", f[3])
		}
		uid, _ := strconv.Atoi(f[7])
		inode, _ := strconv.ParseUint(f[9], 10, 64)
		out = append(out, Socket{Proto: proto, IP: ip, Port: int(p), State: int(st), UID: uid, Inode: inode})
	}
	return out, sc.Err()
}

// parseHexIP decodes the kernel's address format: the address is printed as
// 32-bit words in host byte order (little endian on amd64 and arm64).
func parseHexIP(s string) (net.IP, error) {
	b, err := hex.DecodeString(s)
	if err != nil || (len(b) != 4 && len(b) != 16) {
		return nil, fmt.Errorf("bad address %q", s)
	}
	for i := 0; i < len(b); i += 4 {
		b[i], b[i+1], b[i+2], b[i+3] = b[i+3], b[i+2], b[i+1], b[i]
	}
	return net.IP(b), nil
}

// SocketInodes returns the inodes of every socket pid holds open. Reading
// another user's file descriptors needs root (os.ErrPermission).
func (fs FS) SocketInodes(pid int) ([]uint64, error) {
	dir := fs.pidPath(pid, "fd")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, wrapPID(pid, err)
	}
	var out []uint64
	for _, e := range entries {
		target, err := os.Readlink(dir + "/" + e.Name())
		if err != nil {
			continue
		}
		if rest, ok := strings.CutPrefix(target, "socket:["); ok {
			if n, err := strconv.ParseUint(strings.TrimSuffix(rest, "]"), 10, 64); err == nil {
				out = append(out, n)
			}
		}
	}
	return out, nil
}

// SocketOwners maps socket inodes to the PIDs holding them, for every
// process whose descriptors mitool may read.
func (fs FS) SocketOwners() (map[uint64][]int, error) {
	pids, err := fs.PIDs()
	if err != nil {
		return nil, err
	}
	owners := map[uint64][]int{}
	for _, pid := range pids {
		inodes, err := fs.SocketInodes(pid)
		if err != nil {
			continue // exited, or not ours
		}
		for _, ino := range inodes {
			owners[ino] = append(owners[ino], pid)
		}
	}
	return owners, nil
}
