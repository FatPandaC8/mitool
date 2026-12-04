package procfs

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Fixture builds a fake /proc tree for tests in this and other packages.
type Fixture struct {
	FS FS
}

// NewFixture creates an empty fake /proc under dir with sane system files.
func NewFixture(dir string) (*Fixture, error) {
	f := &Fixture{FS: FS{Root: dir}}
	files := map[string]string{
		"meminfo": "MemTotal:        8000000 kB\nMemFree:  1000000 kB\nMemAvailable:    3000000 kB\nSwapTotal:       2000000 kB\nSwapFree:        1500000 kB\n",
		"stat":    "cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 100 0 50 800 50 0 0 0 0 0\nbtime 1700000000\n",
		"loadavg": "0.50 0.40 0.30 1/200 12345\n",
	}
	for name, body := range files {
		if err := f.Write(name, body); err != nil {
			return nil, err
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "net"), 0o755); err != nil {
		return nil, err
	}
	return f, nil
}

// Write writes a file relative to the fake /proc root.
func (f *Fixture) Write(rel, body string) error {
	p := filepath.Join(f.FS.Root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(body), 0o644)
}

// Proc describes a fake process.
type Proc struct {
	PID, PPID, UID int
	Comm           string
	Exe            string
	Cmdline        []string
	Cgroup         string
	RSSKB, PSSKB   uint64
	UTime, STime   uint64
	StartTicks     uint64
	Sockets        []uint64 // inodes held open
	HideFDs        bool     // simulate a process we may not inspect
}

// AddProc writes the files describing p.
func (f *Fixture) AddProc(p Proc) error {
	d := strconv.Itoa(p.PID)
	stat := fmt.Sprintf("%d (%s) S %d %d %d 0 -1 0 0 0 0 0 %d %d 0 0 20 0 1 0 %d 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n",
		p.PID, p.Comm, p.PPID, p.PID, p.PID, p.UTime, p.STime, p.StartTicks)
	status := fmt.Sprintf("Name:\t%s\nUid:\t%d\t%d\t%d\t%d\nVmRSS:\t%d kB\n", p.Comm, p.UID, p.UID, p.UID, p.UID, p.RSSKB)
	files := map[string]string{
		d + "/stat":         stat,
		d + "/status":       status,
		d + "/cmdline":      strings.Join(p.Cmdline, "\x00"),
		d + "/cgroup":       "0::" + p.Cgroup + "\n",
		d + "/smaps_rollup": fmt.Sprintf("00400000-7fff [rollup]\nRss: %d kB\nPss: %d kB\n", p.RSSKB, p.PSSKB),
	}
	for rel, body := range files {
		if err := f.Write(rel, body); err != nil {
			return err
		}
	}
	if p.Exe != "" {
		if err := os.Symlink(p.Exe, filepath.Join(f.FS.Root, d, "exe")); err != nil {
			return err
		}
	}
	if p.HideFDs {
		return nil
	}
	fdDir := filepath.Join(f.FS.Root, d, "fd")
	if err := os.MkdirAll(fdDir, 0o755); err != nil {
		return err
	}
	for i, ino := range p.Sockets {
		if err := os.Symlink(fmt.Sprintf("socket:[%d]", ino), filepath.Join(fdDir, strconv.Itoa(i+3))); err != nil {
			return err
		}
	}
	return nil
}

// AddSocketLine appends a raw line to /proc/net/<proto>, writing the header
// first if needed.
func (f *Fixture) AddSocketLine(proto, line string) error {
	p := filepath.Join(f.FS.Root, "net", proto)
	data, _ := os.ReadFile(p)
	if len(data) == 0 {
		data = []byte("  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode\n")
	}
	data = append(data, []byte(line+"\n")...)
	return os.WriteFile(p, data, 0o644)
}

// TCPListen formats a /proc/net/tcp line for an IPv4 listener.
// ip is dotted quad; the kernel prints it little-endian.
func TCPListen(ip string, port, uid int, inode uint64) string {
	var a, b, c, d int
	_, _ = fmt.Sscanf(ip, "%d.%d.%d.%d", &a, &b, &c, &d)
	return fmt.Sprintf("   0: %02X%02X%02X%02X:%04X 00000000:0000 0A 00000000:00000000 00:00000000 00000000 %5d        0 %d 1 0000000000000000 100 0 0 10 0",
		d, c, b, a, port, uid, inode)
}
