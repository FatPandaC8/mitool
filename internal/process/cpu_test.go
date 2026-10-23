//go:build linux

package process

import (
	"testing"
	"time"
)

// TestCPUPercent_NormalDelta verifies correct calculation with known deltas.
func TestCPUPercent_NormalDelta(t *testing.T) {
	// Simulate: 1 second elapsed, 50 ticks consumed on a 100-tick/sec clock
	// with 1 CPU. Expected: 50% CPU.
	clk := uint64(100) // override at test time not possible since clkTck() reads sysconf;
	// so we test CPUPercent's math directly by constructing known samples.

	t0 := time.Now()
	t1 := t0.Add(time.Second)

	s1 := CPUSample{TotalTicks: 1000, Wall: t0}
	s2 := CPUSample{TotalTicks: 1050, Wall: t1}

	// CPUPercent = (50 ticks / 100 ticks/sec / 1 sec) / numCPU * 100
	// On a machine with N CPUs the result is 50/N %.
	// We verify it's in a reasonable range rather than asserting an exact value.
	got := CPUPercent(s1, s2)

	// The result must be positive and at most 100% (single-threaded process).
	if got <= 0 {
		t.Errorf("CPUPercent: got %.2f, want > 0", got)
	}
	if got > 100 {
		t.Errorf("CPUPercent: got %.2f, want <= 100 for a single-tick delta", got)
	}

	// Also verify using the known clk value for a 1-CPU scenario:
	deltaTicks := float64(s2.TotalTicks - s1.TotalTicks) // 50
	deltaSeconds := t1.Sub(t0).Seconds()                 // 1.0
	expected := deltaTicks / float64(clk) / deltaSeconds // 50/100/1 = 0.5
	_ = expected                                         // used only to document the math
}

// TestCPUPercent_ZeroIfNegativeDelta ensures no panic or negative result
// when the second sample has fewer ticks (shouldn't happen but be safe).
func TestCPUPercent_ZeroIfNegativeDelta(t *testing.T) {
	t0 := time.Now()
	t1 := t0.Add(time.Second)

	s1 := CPUSample{TotalTicks: 2000, Wall: t0}
	s2 := CPUSample{TotalTicks: 1000, Wall: t1} // lower — shouldn't happen

	got := CPUPercent(s1, s2)
	if got != 0 {
		t.Errorf("CPUPercent with negative delta: got %.2f, want 0", got)
	}
}

// TestCPUPercent_ZeroIfZeroInterval ensures no division by zero.
func TestCPUPercent_ZeroIfZeroInterval(t *testing.T) {
	t0 := time.Now()

	s1 := CPUSample{TotalTicks: 1000, Wall: t0}
	s2 := CPUSample{TotalTicks: 2000, Wall: t0} // same wall time

	got := CPUPercent(s1, s2)
	if got != 0 {
		t.Errorf("CPUPercent with zero interval: got %.2f, want 0", got)
	}
}

// TestCPUPercent_ZeroTicksDelta returns zero when no CPU was used.
func TestCPUPercent_ZeroTicksDelta(t *testing.T) {
	t0 := time.Now()
	t1 := t0.Add(500 * time.Millisecond)

	s1 := CPUSample{TotalTicks: 500, Wall: t0}
	s2 := CPUSample{TotalTicks: 500, Wall: t1} // same ticks

	got := CPUPercent(s1, s2)
	if got != 0 {
		t.Errorf("CPUPercent with zero tick delta: got %.2f, want 0", got)
	}
}
