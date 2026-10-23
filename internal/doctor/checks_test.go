package doctor

import (
	"testing"
)

// stubCheck is a Check that returns a pre-determined Result for testing RunAll.
type stubCheck struct {
	name   string
	result Result
}

func (s *stubCheck) Name() string { return s.name }
func (s *stubCheck) Run() Result  { return s.result }

func TestRunAll_ExecutesAllChecks(t *testing.T) {
	checks := []Check{
		&stubCheck{"a", Result{Name: "a", Status: StatusOK}},
		&stubCheck{"b", Result{Name: "b", Status: StatusWarn, Message: "something"}},
		&stubCheck{"c", Result{Name: "c", Status: StatusFail, Message: "broken"}},
	}

	results := RunAll(checks)

	if len(results) != 3 {
		t.Fatalf("RunAll: expected 3 results, got %d", len(results))
	}
	if results[0].Status != StatusOK {
		t.Errorf("results[0]: got %v, want OK", results[0].Status)
	}
	if results[1].Status != StatusWarn {
		t.Errorf("results[1]: got %v, want WARN", results[1].Status)
	}
	if results[2].Status != StatusFail {
		t.Errorf("results[2]: got %v, want FAIL", results[2].Status)
	}
}

func TestRunAll_EmptyChecks(t *testing.T) {
	results := RunAll(nil)
	if len(results) != 0 {
		t.Errorf("RunAll(nil): expected empty, got %d", len(results))
	}
}

func TestStatus_String(t *testing.T) {
	cases := []struct {
		status Status
		want   string
	}{
		{StatusOK, "OK  "},
		{StatusWarn, "WARN"},
		{StatusFail, "FAIL"},
	}
	for _, tc := range cases {
		if got := tc.status.String(); got != tc.want {
			t.Errorf("Status(%d).String() = %q, want %q", tc.status, got, tc.want)
		}
	}
}

// TestProcCheck_Accessible verifies the /proc check passes on Linux.
// This is an integration check — it reads the real filesystem.
func TestProcCheck_Accessible(t *testing.T) {
	c := &procCheck{}
	result := c.Run()
	// On Linux CI /proc is always mounted; this test documents the expectation.
	if result.Status == StatusFail {
		t.Errorf("/proc check failed unexpectedly: %s", result.Message)
	}
}

func TestTrim(t *testing.T) {
	if got := trim("hello\n"); got != "hello" {
		t.Errorf("trim: got %q, want %q", got, "hello")
	}
	if got := trim(""); got != "" {
		t.Errorf("trim empty: got %q", got)
	}
}
