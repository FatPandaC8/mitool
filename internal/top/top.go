// Package top answers "what is eating this machine?": a system summary and
// processes grouped into apps, with memory measured as PSS so that the
// dozens of processes of an Electron app add up to their real footprint.
package top

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/FatPandaC8/mitool/internal/process"
	"github.com/FatPandaC8/mitool/internal/procfs"
	"github.com/FatPandaC8/mitool/internal/sys"
)

// Kind says what an App group is.
type Kind string

const (
	KindProcess   Kind = "app"       // grouped by executable name
	KindService   Kind = "service"   // systemd system unit
	KindUserSvc   Kind = "user-svc"  // systemd --user unit
	KindContainer Kind = "container" // docker/podman container
	KindKernel    Kind = "kernel"    // kernel threads
)

// App is a group of processes that belong together.
type App struct {
	Name    string
	Kind    Kind
	Runtime string // docker/podman for containers
	ID      string // full container ID
	PIDs    []int
	PSS     uint64 // bytes
	// Approx is true when some members could not be measured as PSS (other
	// users' processes) and RSS was used instead, which over-counts.
	Approx bool
	CPU    float64 // percent of the whole machine
}

// Disk is the usage of one mounted filesystem.
type Disk struct {
	Mount       string
	Total, Used uint64
}

// Summary describes the machine as a whole.
type Summary struct {
	CPU   float64 // percent of all cores
	Load  [3]float64
	Mem   procfs.MemInfo
	Disks []Disk
}

// Snapshot is one measurement.
type Snapshot struct {
	Summary Summary
	Apps    []App
}

// member is a process's group key and the template of its group.
type member struct {
	key string
	app App
}

// Sampler takes snapshots. Interval is the CPU measuring window.
type Sampler struct {
	FS       procfs.FS
	Interval time.Duration
	// MountsFile lists mounts; empty means /proc/self/mounts.
	MountsFile string
	// Sleep is replaceable in tests.
	Sleep func(time.Duration)
}

// Take measures CPU over the interval, then memory and grouping.
func (s *Sampler) Take() (Snapshot, error) {
	interval := s.Interval
	if interval <= 0 {
		interval = 500 * time.Millisecond
	}
	sleep := s.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	pids, err := s.FS.PIDs()
	if err != nil {
		return Snapshot{}, err
	}
	sys1, err := s.FS.SystemStat()
	if err != nil {
		return Snapshot{}, err
	}
	first := process.SampleAll(s.FS, pids)
	start := time.Now()
	sleep(interval)
	// The real window may be longer than asked (scheduling) or, in tests
	// with a fake sleep, shorter: never divide by less than the interval.
	window := max(time.Since(start), interval)
	sys2, err := s.FS.SystemStat()
	if err != nil {
		return Snapshot{}, err
	}
	pids, err = s.FS.PIDs()
	if err != nil {
		return Snapshot{}, err
	}
	second := process.SampleAll(s.FS, pids)

	snap := Snapshot{}
	snap.Summary.CPU = systemCPU(sys1.CPU, sys2.CPU)
	snap.Summary.Load, _ = s.FS.LoadAvg()
	if snap.Summary.Mem, err = s.FS.MemInfo(); err != nil {
		return Snapshot{}, err
	}
	snap.Summary.Disks = s.disks()

	groups := map[string]*App{}
	for _, pid := range pids {
		m, ok := s.classify(pid)
		if !ok {
			continue
		}
		g := groups[m.key]
		if g == nil {
			a := m.app
			g = &a
			groups[m.key] = g
		}
		g.PIDs = append(g.PIDs, pid)
		if pss, err := s.FS.PSS(pid); err == nil {
			g.PSS += pss
		} else if st, err := s.FS.Status(pid); err == nil {
			g.PSS += st.RSSKB * 1024
			g.Approx = g.Approx || st.RSSKB > 0
		}
		if a, ok := first[pid]; ok {
			if b, ok := second[pid]; ok {
				g.CPU += process.CPUPercent(a, process.CPUSample{TotalTicks: b.TotalTicks, Wall: a.Wall.Add(window)})
			}
		}
	}
	for _, g := range groups {
		sort.Ints(g.PIDs)
		snap.Apps = append(snap.Apps, *g)
	}
	return snap, nil
}

// classify decides which group pid belongs to:
// container > systemd service > executable name.
func (s *Sampler) classify(pid int) (member, bool) {
	st, err := s.FS.Stat(pid)
	if err != nil {
		return member{}, false
	}
	var m member
	if pid == 2 || st.PPID == 2 {
		m.key, m.app = "kernel", App{Name: "[kernel threads]", Kind: KindKernel}
		return m, true
	}
	if cg, err := s.FS.Cgroup(pid); err == nil {
		switch o := procfs.ParseOwner(cg); o.Kind {
		case procfs.OwnerContainer:
			m.key = "ctr:" + o.Name
			m.app = App{Name: procfs.ShortID(o.Name), ID: o.Name, Kind: KindContainer, Runtime: o.Runtime}
			return m, true
		case procfs.OwnerService:
			m.key, m.app = "svc:"+o.Name, App{Name: strings.TrimSuffix(o.Name, ".service"), Kind: KindService}
			return m, true
		case procfs.OwnerUserService:
			m.key, m.app = "usvc:"+o.Name, App{Name: strings.TrimSuffix(o.Name, ".service"), Kind: KindUserSvc}
			return m, true
		}
	}
	name := st.Comm
	if exe, err := s.FS.Exe(pid); err == nil && exe != "" {
		name = filepath.Base(exe)
	}
	m.key, m.app = "exe:"+name, App{Name: name, Kind: KindProcess}
	return m, true
}

func systemCPU(a, b procfs.CPUTimes) float64 {
	total := float64(b.Total) - float64(a.Total)
	idle := float64(b.Idle) - float64(a.Idle)
	if total <= 0 {
		return 0
	}
	return (total - idle) / total * 100
}

// disks reports real block-device filesystems, one line per device.
func (s *Sampler) disks() []Disk {
	path := s.MountsFile
	if path == "" {
		path = "/proc/self/mounts"
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer func() { _ = f.Close() }()
	seen := map[string]bool{}
	var out []Disk
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fld := strings.Fields(sc.Text())
		if len(fld) < 3 {
			continue
		}
		dev, mnt, fstype := fld[0], unescape(fld[1]), fld[2]
		if !strings.HasPrefix(dev, "/dev/") || strings.HasPrefix(dev, "/dev/loop") || seen[dev] ||
			fstype == "squashfs" || fstype == "iso9660" {
			continue
		}
		var fs syscall.Statfs_t
		if err := syscall.Statfs(mnt, &fs); err != nil || fs.Blocks == 0 {
			continue
		}
		seen[dev] = true
		bs := uint64(fs.Bsize)
		total := fs.Blocks * bs
		// "Used" as df computes it: total minus free (including root-reserved).
		out = append(out, Disk{Mount: mnt, Total: total, Used: total - fs.Bfree*bs})
	}
	return out
}

// unescape decodes the octal escapes (\040 for space) of /proc/mounts.
func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			n := 0
			ok := true
			for _, c := range s[i+1 : i+4] {
				if c < '0' || c > '7' {
					ok = false
					break
				}
				n = n*8 + int(c-'0')
			}
			if ok {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// Sort orders apps by "mem" (default) or "cpu", biggest first.
func Sort(apps []App, by string) {
	sort.SliceStable(apps, func(i, j int) bool {
		if by == "cpu" && apps[i].CPU != apps[j].CPU {
			return apps[i].CPU > apps[j].CPU
		}
		if apps[i].PSS != apps[j].PSS {
			return apps[i].PSS > apps[j].PSS
		}
		return apps[i].Name < apps[j].Name
	})
}

// Find returns the app named name (case-insensitive), or the only app whose
// name starts with it. It returns all candidates when ambiguous.
func Find(apps []App, name string) (App, []App) {
	low := strings.ToLower(name)
	var prefix []App
	for _, a := range apps {
		n := strings.ToLower(a.Name)
		if n == low {
			return a, nil
		}
		if strings.HasPrefix(n, low) {
			prefix = append(prefix, a)
		}
	}
	if len(prefix) == 1 {
		return prefix[0], nil
	}
	return App{}, prefix
}

// RootPIDs returns the members whose parent is not in the group; signalling
// them is enough for well-behaved apps (children follow their parent).
func RootPIDs(fs procfs.FS, pids []int) []int {
	set := map[int]bool{}
	for _, p := range pids {
		set[p] = true
	}
	var out []int
	for _, p := range pids {
		if st, err := fs.Stat(p); err == nil && !set[st.PPID] {
			out = append(out, p)
		}
	}
	return out
}

// Alive filters pids down to those still running.
func Alive(fs procfs.FS, pids []int) []int {
	var out []int
	for _, p := range pids {
		if st, err := fs.Stat(p); err == nil && st.State != "Z" {
			out = append(out, p)
		}
	}
	return out
}

// Ancestors returns pid and every process above it, so callers can avoid
// killing the shell that runs mitool.
func Ancestors(fs procfs.FS, pid int) map[int]bool {
	out := map[int]bool{}
	for pid > 0 && !out[pid] {
		out[pid] = true
		st, err := fs.Stat(pid)
		if err != nil {
			break
		}
		pid = st.PPID
	}
	return out
}

// HumanBytes formats a byte count with binary units: 512B, 1.5K, 300M, 2.1G.
func HumanBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%dB", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	v := float64(b) / float64(div)
	if v >= 100 {
		return fmt.Sprintf("%.0f%c", v, "KMGTPE"[exp])
	}
	return fmt.Sprintf("%.1f%c", v, "KMGTPE"[exp])
}

// NameContainers replaces container IDs by their names, asking each runtime
// once. Without permission to talk to the runtime the IDs stay.
func NameContainers(ctx context.Context, r sys.Runner, apps []App) {
	runtimes := map[string]bool{}
	for _, a := range apps {
		if a.Kind == KindContainer && a.Runtime != "" {
			runtimes[a.Runtime] = true
		}
	}
	names := map[string]string{}
	for rt := range runtimes {
		if !sys.Has(r, rt) {
			continue
		}
		out, err := sys.Output(ctx, r, sys.Cmd{Name: rt, Args: []string{"ps", "--no-trunc", "--format", "{{.ID}}\t{{.Names}}"}})
		if err != nil {
			continue
		}
		for _, line := range strings.Split(out, "\n") {
			if id, name, ok := strings.Cut(strings.TrimSpace(line), "\t"); ok && name != "" {
				names[id] = strings.Split(name, ",")[0]
			}
		}
	}
	for i := range apps {
		if n, ok := names[apps[i].ID]; ok {
			apps[i].Name = n
		}
	}
}
