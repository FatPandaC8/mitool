//go:build linux

package process

import (
	"testing"
)

// TestParseStatBytes_NormalProcess verifies parsing of a typical stat line.
func TestParseStatBytes_NormalProcess(t *testing.T) {
	// Real-world format: pid (comm) state ppid ...
	// Fields 14,15 (utime,stime) are 0-indexed from the rest after ')':
	// 0=state, 1=ppid, 2=pgrp, 3=session, 4=tty, 5=tpgid, 6=flags,
	// 7=minflt, 8=cminflt, 9=majflt, 10=cmajflt, 11=utime, 12=stime, ...
	// 19=starttime
	line := "1234 (myproc) S 1 1234 1234 0 -1 4194560 100 0 0 0 50 20 0 0 20 0 1 0 9876543 1234567 800 18446744073709551615 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0 0 0 0 0 0 0 0 0"
	stat, err := parseStatBytes([]byte(line))
	if err != nil {
		t.Fatalf("parseStatBytes() error: %v", err)
	}

	if stat.PID != 1234 {
		t.Errorf("PID: got %d, want 1234", stat.PID)
	}
	if stat.Comm != "myproc" {
		t.Errorf("Comm: got %q, want %q", stat.Comm, "myproc")
	}
	if stat.State != "S" {
		t.Errorf("State: got %q, want %q", stat.State, "S")
	}
	if stat.UTime != 50 {
		t.Errorf("UTime: got %d, want 50", stat.UTime)
	}
	if stat.STime != 20 {
		t.Errorf("STime: got %d, want 20", stat.STime)
	}
	if stat.StartTime != 9876543 {
		t.Errorf("StartTime: got %d, want 9876543", stat.StartTime)
	}
}

// TestParseStatBytes_SpacesInComm verifies handling of process names with spaces
// (e.g. kernel threads like "(kworker/0:0)").
func TestParseStatBytes_SpacesInComm(t *testing.T) {
	line := "42 (kworker/u4:0) I 2 0 0 0 -1 69238880 0 0 0 0 0 0 0 0 0 -20 1 0 12345 0 0 18446744073709551615 0 0 0 0 0 0 0 2147483647 0 0 0 0 17 0 0 0 0 0 0 0 0 0 0 0 0 0 0"
	stat, err := parseStatBytes([]byte(line))
	if err != nil {
		t.Fatalf("parseStatBytes() with spaces in comm: %v", err)
	}
	if stat.Comm != "kworker/u4:0" {
		t.Errorf("Comm: got %q, want %q", stat.Comm, "kworker/u4:0")
	}
}

// TestParseStatBytes_ZombieState verifies zombie state is parsed.
func TestParseStatBytes_ZombieState(t *testing.T) {
	line := "9999 (zombie) Z 1 9999 9999 0 -1 0 0 0 0 0 0 0 0 0 0 0 0 1 0 11111 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0"
	stat, err := parseStatBytes([]byte(line))
	if err != nil {
		t.Fatalf("parseStatBytes() zombie: %v", err)
	}
	if stat.State != "Z" {
		t.Errorf("State: got %q, want Z", stat.State)
	}
}

// TestParseStatBytes_MalformedNoParen verifies error on missing parentheses.
func TestParseStatBytes_MalformedNoParen(t *testing.T) {
	_, err := parseStatBytes([]byte("1234 myproc S 1 ..."))
	if err == nil {
		t.Fatal("expected error for missing parentheses, got nil")
	}
}

// TestParseStatBytes_TooFewFields verifies error when not enough fields.
func TestParseStatBytes_TooFewFields(t *testing.T) {
	_, err := parseStatBytes([]byte("1 (short) S 1"))
	if err == nil {
		t.Fatal("expected error for too few fields, got nil")
	}
}

// TestExpandState verifies all documented state characters.
func TestExpandState(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"R", "running"},
		{"S", "sleeping"},
		{"D", "disk-wait"},
		{"Z", "zombie"},
		{"T", "stopped"},
		{"t", "tracing"},
		{"I", "idle"},
		{"X", "dead"},
		{"?", "?"},
	}

	for _, tc := range cases {
		got := expandState(tc.in)
		if got != tc.want {
			t.Errorf("expandState(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
