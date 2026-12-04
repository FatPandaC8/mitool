package process

import (
	"testing"

	"github.com/FatPandaC8/mitool/internal/procfs"
)

func TestListProcessesFromFixture(t *testing.T) {
	f, err := procfs.NewFixture(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f.AddProc(procfs.Proc{PID: 10, Comm: "postgres", RSSKB: 80000})
	f.AddProc(procfs.Proc{PID: 20, Comm: "nginx", RSSKB: 160000})
	procs, err := ListProcesses(f.FS, ListOptions{NoCPU: true, SortBy: "mem"})
	if err != nil {
		t.Fatal(err)
	}
	if len(procs) != 2 || procs[0].Name != "nginx" || procs[0].MemoryRSS != 160000*1024 || procs[0].MemoryPct != 2 {
		t.Fatalf("got %+v", procs)
	}
	if _, err := GetProcess(f.FS, 99); err == nil {
		t.Fatal("missing pid must fail")
	}
}

func TestExpandState(t *testing.T) {
	for in, want := range map[string]string{"R": "running", "S": "sleeping", "Z": "zombie", "?": "?"} {
		if got := expandState(in); got != want {
			t.Errorf("expandState(%q) = %q", in, got)
		}
	}
}
