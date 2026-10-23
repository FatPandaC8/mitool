package process

import (
	"testing"
	"time"
)

func makeProcs() []ProcessInfo {
	return []ProcessInfo{
		{PID: 100, Name: "nginx", CPUPercent: 5.0, MemoryRSS: 10 * 1024 * 1024},
		{PID: 200, Name: "postgres", CPUPercent: 20.0, MemoryRSS: 50 * 1024 * 1024},
		{PID: 50, Name: "sshd", CPUPercent: 0.1, MemoryRSS: 5 * 1024 * 1024},
		{PID: 300, Name: "mitool", CPUPercent: 0.0, MemoryRSS: 2 * 1024 * 1024},
	}
}

// ---- filter tests -------------------------------------------------------

func TestFilterProcesses_NoFilter(t *testing.T) {
	procs := makeProcs()
	opts := ListOptions{CPUSampleInterval: time.Millisecond}
	result := filterProcesses(procs, opts)
	if len(result) != len(procs) {
		t.Errorf("no-filter: got %d, want %d", len(result), len(procs))
	}
}

func TestFilterProcesses_ByName(t *testing.T) {
	procs := makeProcs()
	opts := ListOptions{FilterName: "ng"} // matches "nginx"
	result := filterProcesses(procs, opts)
	if len(result) != 1 {
		t.Fatalf("filter by name 'ng': got %d results, want 1", len(result))
	}
	if result[0].Name != "nginx" {
		t.Errorf("filter by name: got %q, want nginx", result[0].Name)
	}
}

func TestFilterProcesses_ByNameCaseInsensitive(t *testing.T) {
	procs := makeProcs()
	opts := ListOptions{FilterName: "NGINX"}
	result := filterProcesses(procs, opts)
	if len(result) != 1 || result[0].Name != "nginx" {
		t.Errorf("case-insensitive filter failed")
	}
}

func TestFilterProcesses_ByPID(t *testing.T) {
	procs := makeProcs()
	opts := ListOptions{FilterPID: 200}
	result := filterProcesses(procs, opts)
	if len(result) != 1 || result[0].PID != 200 {
		t.Errorf("filter by PID: got %v, want PID 200", result)
	}
}

func TestFilterProcesses_ByPIDNotFound(t *testing.T) {
	procs := makeProcs()
	opts := ListOptions{FilterPID: 9999}
	result := filterProcesses(procs, opts)
	if len(result) != 0 {
		t.Errorf("filter by non-existent PID: got %d results, want 0", len(result))
	}
}

func TestFilterProcesses_BothNameAndPID(t *testing.T) {
	procs := makeProcs()
	// PID 100 is nginx; filter asks for nginx AND pid=100 → 1 result.
	opts := ListOptions{FilterName: "nginx", FilterPID: 100}
	result := filterProcesses(procs, opts)
	if len(result) != 1 {
		t.Fatalf("combined filter: got %d, want 1", len(result))
	}
}

// ---- sort tests ---------------------------------------------------------

func TestSortProcesses_ByCPU(t *testing.T) {
	procs := makeProcs()
	sortProcesses(procs, "cpu")
	if procs[0].CPUPercent < procs[1].CPUPercent {
		t.Errorf("sort by cpu: first element should have highest CPU, got %.1f < %.1f",
			procs[0].CPUPercent, procs[1].CPUPercent)
	}
}

func TestSortProcesses_ByMem(t *testing.T) {
	procs := makeProcs()
	sortProcesses(procs, "mem")
	if procs[0].MemoryRSS < procs[1].MemoryRSS {
		t.Errorf("sort by mem: first element should have highest RSS")
	}
}

func TestSortProcesses_ByPID(t *testing.T) {
	procs := makeProcs()
	sortProcesses(procs, "pid")
	prev := 0
	for _, p := range procs {
		if p.PID < prev {
			t.Errorf("sort by pid: not ascending at PID %d (prev %d)", p.PID, prev)
		}
		prev = p.PID
	}
}

func TestSortProcesses_UnknownFallsBackToPID(t *testing.T) {
	procs := makeProcs()
	sortProcesses(procs, "banana")
	if procs[0].PID > procs[1].PID {
		t.Errorf("unknown sort key should fall back to pid (ascending)")
	}
}
