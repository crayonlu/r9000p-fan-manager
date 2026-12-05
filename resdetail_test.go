package main

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
)

// TestResViewOpensFromAdvanced checks the navigation wiring into the detail page.
func TestResViewOpensFromAdvanced(t *testing.T) {
	idx := -1
	for i, it := range advItems {
		if it.kind == "resdetail" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("resdetail entry missing from advItems")
	}
	m := model{res: Resources{MemTotal: 32 << 30}, det: ResourcesDetail{PerCorePct: []float64{5}, PerCoreMHz: []int{3600}}}
	m.v = vAdv
	m.curAdv = idx

	nm, _ := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m = nm.(model)
	if m.v != vRes {
		t.Fatalf("expected vRes after enter, got %v", m.v)
	}
	if out := m.viewRes(); !strings.Contains(out, "Resources") {
		t.Errorf("viewRes did not render:\n%s", out)
	}
}

// TestDetailSampleReal exercises the per-core / disk / net / battery samplers on
// real hardware. Gated behind FAN_REAL_HW so normal runs stay portable.
func TestDetailSampleReal(t *testing.T) {
	if os.Getenv("FAN_REAL_HW") == "" {
		t.Skip("set FAN_REAL_HW=1 to sample real hardware")
	}
	var s detailSampler
	_ = s.sample()
	time.Sleep(1100 * time.Millisecond)
	d := s.sample()
	t.Logf("cores=%d mhz=%d net=%d battery=%+v diskR=%.0f diskW=%.0f",
		len(d.PerCorePct), len(d.PerCoreMHz), len(d.Net), d.Battery, d.DiskReadBps, d.DiskWriteBps)

	if len(d.PerCorePct) == 0 {
		t.Fatalf("no per-core data")
	}
	for i, p := range d.PerCorePct {
		if p < -1 || p > 100 {
			t.Fatalf("core %d percent out of range: %v", i, p)
		}
	}
}

func TestDetailLinesRender(t *testing.T) {
	m := model{
		res: Resources{
			CPUPercent: 30, CPUMHz: 3600, CPUPowerW: 40,
			MemUsed: 8 << 30, MemTotal: 32 << 30,
			GPUAvailable: true, GPUPercent: 20, GPUMemUsed: 2 << 30, GPUMemTotal: 8 << 30, GPUPowerW: 30, GPUTemp: 55, GPUClockMHz: 1500,
		},
		det: ResourcesDetail{
			PerCorePct:   []float64{10, 20, -1},
			PerCoreMHz:   []int{3600, 3600, 3600},
			MemCached:    4 << 30,
			DiskReadBps:  2 << 20,
			DiskWriteBps: 512 << 10,
			Net:          []NetRate{{Name: "wlan0", RxBps: 1 << 20, TxBps: 100 << 10}},
			Battery:      BatteryInfo{Present: true, Capacity: 80, Status: "Charging", PowerW: 45},
		},
	}
	out := strings.Join(m.detailLines(), "\n")
	for _, want := range []string{
		"CPU", "total", "c0", "c2", "Memory", "swap none", "GPU", "55°C", "1500MHz",
		"Disk", "read", "Network", "wlan0", "rx", "Battery", "80%", "Charging", "45.0W",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("detail output missing %q:\n%s", want, out)
		}
	}

	// GPU unavailable + no battery must degrade gracefully.
	m.res.GPUAvailable = false
	m.det.Battery = BatteryInfo{}
	out = strings.Join(m.detailLines(), "\n")
	if !strings.Contains(out, "unavailable") || !strings.Contains(out, "no battery") {
		t.Errorf("want graceful GPU/battery fallback:\n%s", out)
	}
}
