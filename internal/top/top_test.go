package top

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FatPandaC8/mitool/internal/procfs"
	"github.com/FatPandaC8/mitool/internal/sys"
)

const ctr = "9f39ac033d75aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fixture(t *testing.T) *procfs.Fixture {
	t.Helper()
	f, err := procfs.NewFixture(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	vscode := "/user.slice/user-1000.slice/user@1000.service/app.slice/app-com.microsoft.VSCode-1.scope"
	procs := []procfs.Proc{
		// VS Code: main + 2 helpers, same executable.
		{PID: 100, PPID: 1, UID: 1000, Comm: "code", Exe: "/usr/share/code/code", Cgroup: vscode, PSSKB: 300000, RSSKB: 500000},
		{PID: 101, PPID: 100, UID: 1000, Comm: "code", Exe: "/usr/share/code/code", Cgroup: vscode, PSSKB: 200000, RSSKB: 450000},
		{PID: 102, PPID: 100, UID: 1000, Comm: "code", Exe: "/usr/share/code/code", Cgroup: vscode, PSSKB: 100000, RSSKB: 400000},
		// A server started from VS Code's terminal: same scope, different app.
		{PID: 110, PPID: 102, UID: 1000, Comm: "python3", Exe: "/usr/bin/python3.12", Cgroup: vscode, PSSKB: 50000},
		// Container processes.
		{PID: 200, PPID: 1, UID: 999, Comm: "postgres", Cgroup: "/system.slice/docker-" + ctr + ".scope", PSSKB: 40000},
		{PID: 201, PPID: 200, UID: 999, Comm: "postgres", Cgroup: "/system.slice/docker-" + ctr + ".scope", PSSKB: 10000},
		// A system service.
		{PID: 300, PPID: 1, UID: 0, Comm: "sshd", Cgroup: "/system.slice/ssh.service", PSSKB: 5000},
		// Kernel thread.
		{PID: 2, PPID: 0, Comm: "kthreadd", Cgroup: "/"},
		{PID: 400, PPID: 2, Comm: "kworker/0:1", Cgroup: "/"},
	}
	for _, p := range procs {
		if err := f.AddProc(p); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

func take(t *testing.T, f *procfs.Fixture) Snapshot {
	t.Helper()
	mounts := filepath.Join(t.TempDir(), "mounts")
	_ = os.WriteFile(mounts, []byte("/dev/loop0 /snap/x squashfs ro 0 0\ntmpfs /tmp tmpfs rw 0 0\n/dev/root / ext4 rw 0 0\n"), 0o644)
	s := &Sampler{FS: f.FS, Interval: time.Second, MountsFile: mounts, Sleep: func(time.Duration) {}}
	snap, err := s.Take()
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestGrouping(t *testing.T) {
	snap := take(t, fixture(t))
	byName := map[string]App{}
	for _, a := range snap.Apps {
		byName[a.Name] = a
	}
	code := byName["code"]
	if len(code.PIDs) != 3 || code.PSS != 600000*1024 || code.Kind != KindProcess {
		t.Fatalf("code = %+v", code)
	}
	if py := byName["python3.12"]; len(py.PIDs) != 1 {
		t.Fatalf("a terminal-launched server must not be merged into VS Code: %+v", byName)
	}
	c := byName[procfs.ShortID(ctr)]
	if c.Kind != KindContainer || c.Runtime != "docker" || len(c.PIDs) != 2 {
		t.Fatalf("container = %+v", c)
	}
	if s := byName["ssh"]; s.Kind != KindService {
		t.Fatalf("ssh = %+v", s)
	}
	if k := byName["[kernel threads]"]; len(k.PIDs) != 2 {
		t.Fatalf("kernel = %+v", k)
	}
	if snap.Summary.Mem.TotalKB != 8000000 {
		t.Fatalf("mem = %+v", snap.Summary.Mem)
	}
	if len(snap.Summary.Disks) != 1 || snap.Summary.Disks[0].Mount != "/" {
		t.Fatalf("disks = %+v (loop/squashfs/tmpfs must be skipped)", snap.Summary.Disks)
	}
}

func TestSortAndFind(t *testing.T) {
	apps := []App{{Name: "code", PSS: 10, CPU: 1}, {Name: "firefox", PSS: 30, CPU: 0.5}, {Name: "codium", PSS: 5, CPU: 9}}
	Sort(apps, "mem")
	if apps[0].Name != "firefox" {
		t.Fatalf("mem sort: %v", apps)
	}
	Sort(apps, "cpu")
	if apps[0].Name != "codium" {
		t.Fatalf("cpu sort: %v", apps)
	}
	if a, _ := Find(apps, "CODE"); a.Name != "code" {
		t.Fatal("exact match must win over prefix matches")
	}
	if a, _ := Find(apps, "fire"); a.Name != "firefox" {
		t.Fatal("unique prefix should match")
	}
	if a, cands := Find(apps, "cod"); a.Name != "" || len(cands) != 2 {
		t.Fatalf("ambiguous prefix: got %q and %d candidates", a.Name, len(cands))
	}
}

func TestRootPIDs(t *testing.T) {
	f := fixture(t)
	if got := RootPIDs(f.FS, []int{100, 101, 102}); len(got) != 1 || got[0] != 100 {
		t.Fatalf("RootPIDs = %v", got)
	}
}

func TestSystemCPU(t *testing.T) {
	if got := systemCPU(procfs.CPUTimes{Total: 1000, Idle: 800}, procfs.CPUTimes{Total: 1100, Idle: 875}); got != 25 {
		t.Fatalf("systemCPU = %v", got)
	}
}

func TestUnescape(t *testing.T) {
	if got := unescape(`/media/my\040disk`); got != "/media/my disk" {
		t.Fatalf("unescape = %q", got)
	}
}

func TestAncestors(t *testing.T) {
	f := fixture(t)
	got := Ancestors(f.FS, 110)
	for _, p := range []int{110, 102, 100, 1} {
		if !got[p] {
			t.Fatalf("Ancestors(110) = %v, missing %d", got, p)
		}
	}
	if got[101] {
		t.Fatal("a sibling is not an ancestor")
	}
}

func TestHumanBytes(t *testing.T) {
	for in, want := range map[uint64]string{
		512: "512B", 1536: "1.5K", 300 << 20: "300M", 2254857830: "2.1G",
	} {
		if got := HumanBytes(in); got != want {
			t.Errorf("HumanBytes(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestNameContainers(t *testing.T) {
	apps := []App{
		{Name: procfs.ShortID(ctr), ID: ctr, Kind: KindContainer, Runtime: "docker"},
		{Name: "code", Kind: KindProcess},
	}
	f := &sys.Fake{}
	f.On("docker ps", ctr+"\tpg-dev\n", 0)
	NameContainers(context.Background(), f, apps)
	if apps[0].Name != "pg-dev" || apps[1].Name != "code" {
		t.Fatalf("apps = %+v", apps)
	}

	// Docker refusing (no permission) keeps the IDs.
	apps[0].Name = "id"
	f = &sys.Fake{}
	f.On("docker ps", "", 1)
	NameContainers(context.Background(), f, apps)
	if apps[0].Name != "id" {
		t.Fatalf("name changed on failure: %+v", apps[0])
	}
}
