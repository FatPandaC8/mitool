package process

import (
	"strings"
	"testing"
)

// TestRunProcess_HarmlessBinary launches /bin/true and verifies a positive PID.
func TestRunProcess_HarmlessBinary(t *testing.T) {
	result, err := RunProcess("/bin/true", nil)
	if err != nil {
		t.Fatalf("RunProcess(/bin/true): unexpected error: %v", err)
	}
	if result.PID <= 0 {
		t.Errorf("RunProcess: PID should be > 0, got %d", result.PID)
	}
}

// TestRunProcess_WithArgs passes args to /bin/echo and checks the PID.
func TestRunProcess_WithArgs(t *testing.T) {
	result, err := RunProcess("/bin/echo", []string{"hello", "world"})
	if err != nil {
		t.Fatalf("RunProcess(/bin/echo): %v", err)
	}
	if result.PID <= 0 {
		t.Errorf("RunProcess with args: PID should be > 0, got %d", result.PID)
	}
}

// TestRunProcess_NotFound verifies a clear error for a nonexistent binary.
func TestRunProcess_NotFound(t *testing.T) {
	_, err := RunProcess("definitelynotabinary_xyz_12345", nil)
	if err == nil {
		t.Fatal("RunProcess with bad executable: expected error, got nil")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error message should mention 'not found', got: %v", err)
	}
}

// TestRunProcess_ReturnsResolvedPath verifies Cmd is the full path.
func TestRunProcess_ReturnsResolvedPath(t *testing.T) {
	result, err := RunProcess("true", nil)
	if err != nil {
		t.Skipf("true not on PATH: %v", err)
	}
	if result.Cmd == "true" {
		t.Errorf("Cmd should be a resolved absolute path, got bare name %q", result.Cmd)
	}
	if result.Cmd[0] != '/' {
		t.Errorf("Cmd should start with /, got %q", result.Cmd)
	}
}
