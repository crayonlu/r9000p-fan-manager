package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestSampleReal exercises the real /proc and /sys samplers. It only runs when
// FAN_REAL_HW is set so normal test runs stay hermetic and portable.
func TestSampleReal(t *testing.T) {
	if os.Getenv("FAN_REAL_HW") == "" {
		t.Skip("set FAN_REAL_HW=1 to sample real hardware")
	}
	var s resourceSampler
	first := s.sample("")
	t.Logf("first : %+v", first)
	time.Sleep(1100 * time.Millisecond)
	r := s.sample("")
	t.Logf("second: %+v", r)

	if r.MemTotal == 0 {
		t.Fatalf("MemTotal == 0")
	}
	if r.CPUPercent < 0 || r.CPUPercent > 100 {
		t.Fatalf("CPUPercent out of range: %v", r.CPUPercent)
	}
	if r.CPUMHz <= 0 {
		t.Errorf("CPUMHz <= 0")
	}
	// GPU and package power are optional (driver/permission dependent).
}

func TestResourceSectionRender(t *testing.T) {
	m := model{res: Resources{
		CPUPercent: 42, CPUMHz: 3800, CPUPowerW: 45,
		MemUsed: 10 << 30, MemTotal: 32 << 30,
		GPUAvailable: true, GPUPercent: 12, GPUMemUsed: 1 << 30, GPUMemTotal: 8 << 30, GPUPowerW: 35,
	}}
	out := m.resourceSection()
	for _, want := range []string{"Resources", "42%", "3.8GHz", "45W", "31%", "10.0G/32.0G", "GPU", "12%", "1.0G/8.0G", "35W"} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q:\n%s", want, out)
		}
	}

	// CPU% unknown yet and GPU unavailable must degrade gracefully.
	m.res = Resources{CPUPercent: -1, MemTotal: 32 << 30, GPUAvailable: false}
	out = m.resourceSection()
	if !strings.Contains(out, "--") {
		t.Errorf("want unknown CPU marker, got:\n%s", out)
	}
	if !strings.Contains(out, "unavailable") {
		t.Errorf("want GPU unavailable note, got:\n%s", out)
	}
}
