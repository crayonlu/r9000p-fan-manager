package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Resources is a snapshot of CPU / GPU / memory usage for the dashboard.
type Resources struct {
	CPUPercent float64 // -1 until a delta can be computed
	CPUMHz     int
	MemUsed    uint64  // bytes
	MemTotal   uint64  // bytes
	CPUPowerW  float64 // package power, -1 when unavailable

	GPUAvailable bool
	GPUPercent   float64
	GPUMemUsed   uint64  // bytes
	GPUMemTotal  uint64  // bytes
	GPUPowerW    float64 // -1 when unavailable
	GPUTemp      int
	GPUClockMHz  int
}

type cpuTimes struct{ busy, idle uint64 }

// resourceSampler keeps the previous sample so CPU% and package power can be
// derived from the change since the last call.
type resourceSampler struct {
	prevCPU    cpuTimes
	haveCPU    bool
	prevRAPL   uint64
	prevRAPLAt time.Time
	haveRAPL   bool
}

// sample returns a fresh snapshot. Rates (CPU%, package power) are computed
// against the previous call, so the first call reports -1 for them.
func (s *resourceSampler) sample(hw string) Resources {
	r := Resources{CPUPercent: -1, CPUPowerW: -1, GPUPowerW: -1}

	if ct, ok := readCPUTimes(); ok {
		if s.haveCPU {
			db := float64(ct.busy - s.prevCPU.busy)
			di := float64(ct.idle - s.prevCPU.idle)
			if tot := db + di; tot > 0 {
				r.CPUPercent = db * 100 / tot
			}
		}
		s.prevCPU, s.haveCPU = ct, true
	}

	r.CPUMHz = readCPUMHz()

	if total, avail, ok := readMemInfo(); ok && total > 0 {
		r.MemTotal = total
		r.MemUsed = total - avail
	}

	r.CPUPowerW = s.readCPUPower()

	readGPUInto(&r)
	return r
}

func readCPUTimes() (cpuTimes, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}, false
	}
	first := strings.SplitN(string(data), "\n", 2)[0]
	f := strings.Fields(first) // cpu user nice system idle iowait irq softirq steal ...
	if len(f) < 5 || f[0] != "cpu" {
		return cpuTimes{}, false
	}
	var v [8]uint64
	for i := 0; i < 8 && i+1 < len(f); i++ {
		v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
	}
	busy := v[0] + v[1] + v[2] + v[5] + v[6] + v[7] // user+nice+system+irq+softirq+steal
	idle := v[3] + v[4]                             // idle+iowait
	return cpuTimes{busy: busy, idle: idle}, true
}

func readCPUMHz() int {
	files, _ := filepath.Glob("/sys/devices/system/cpu/cpu*/cpufreq/scaling_cur_freq")
	var sum, n uint64
	for _, p := range files {
		khz, err := strconv.ParseUint(readStr(p), 10, 64)
		if err != nil {
			continue
		}
		sum += khz
		n++
	}
	if n == 0 {
		return 0
	}
	return int(sum / n / 1000) // kHz -> MHz
}

func readMemInfo() (total, avail uint64, ok bool) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = kb * 1024
		case "MemAvailable:":
			avail = kb * 1024
		}
	}
	return total, avail, total > 0
}

// readCPUPower computes the CPU package power (watts) from the RAPL energy
// counter. Returns -1 when the counter is missing or unreadable (e.g. not root).
func (s *resourceSampler) readCPUPower() float64 {
	e, maxRange, ok := readRAPL()
	if !ok {
		return -1
	}
	now := time.Now()
	power := -1.0
	if s.haveRAPL {
		if dt := now.Sub(s.prevRAPLAt).Seconds(); dt > 0 {
			var d uint64
			if e >= s.prevRAPL {
				d = e - s.prevRAPL
			} else if maxRange > 0 { // counter wrapped
				d = maxRange - s.prevRAPL + e
			}
			power = float64(d) / 1e6 / dt // uJ / 1e6 = J; / s = W
		}
	}
	s.prevRAPL, s.prevRAPLAt, s.haveRAPL = e, now, true
	return power
}

func readRAPL() (energy, maxRange uint64, ok bool) {
	candidates, _ := filepath.Glob("/sys/class/powercap/intel-rapl:*/energy_uj")
	for _, p := range candidates {
		if name := readStr(filepath.Join(filepath.Dir(p), "name")); name != "" && !strings.HasPrefix(name, "package") {
			continue // only the whole-package domain
		}
		ev, err := strconv.ParseUint(readStr(p), 10, 64)
		if err != nil {
			continue
		}
		mv, _ := strconv.ParseUint(readStr(filepath.Join(filepath.Dir(p), "max_energy_range_uj")), 10, 64)
		return ev, mv, true
	}
	return 0, 0, false
}

func readGPUInto(r *Resources) {
	out, err := exec.Command("nvidia-smi",
		"--query-gpu=utilization.gpu,memory.used,memory.total,power.draw,temperature.gpu,clocks.sm",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return // GPUAvailable stays false (driver missing / NVML mismatch)
	}
	line := strings.SplitN(strings.TrimSpace(string(out)), "\n", 2)[0]
	f := strings.Split(line, ",")
	if len(f) < 4 {
		return
	}
	util, e1 := parseFloatField(f[0])
	used, e2 := parseUintField(f[1])
	total, e3 := parseUintField(f[2])
	if e1 != nil || e2 != nil || e3 != nil {
		return
	}
	r.GPUAvailable = true
	r.GPUPercent = util
	r.GPUMemUsed = used * 1024 * 1024 // MiB -> bytes
	r.GPUMemTotal = total * 1024 * 1024
	if pw, e := parseFloatField(f[3]); e == nil {
		r.GPUPowerW = pw
	}
	if len(f) >= 6 {
		if t, e := parseFloatField(f[4]); e == nil {
			r.GPUTemp = int(t)
		}
		if c, e := parseFloatField(f[5]); e == nil {
			r.GPUClockMHz = int(c)
		}
	}
}

func parseFloatField(s string) (float64, error) {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "[]"))
	if s == "" || s == "N/A" {
		return 0, fmt.Errorf("not available")
	}
	return strconv.ParseFloat(s, 64)
}

func parseUintField(s string) (uint64, error) {
	s = strings.TrimSpace(strings.Trim(strings.TrimSpace(s), "[]"))
	if s == "" || s == "N/A" {
		return 0, fmt.Errorf("not available")
	}
	return strconv.ParseUint(s, 10, 64)
}

// barPct renders a 10-cell usage bar for a 0-100 percentage. It uses ASCII
// glyphs ('#' filled, '-' empty) so the width is unambiguous in every terminal
// (East Asian "ambiguous width" block characters otherwise break alignment).
func barPct(p float64) string {
	n := 0
	if p > 0 {
		n = int(p*10/100 + 0.5)
	}
	if n > 10 {
		n = 10
	}
	return "[" + strings.Repeat("#", n) + strings.Repeat("-", 10-n) + "]"
}

// pctField formats a percentage into a fixed 4-column, right-aligned field
// ("  0%" .. "100%") so columns line up. A negative value (not measured) uses
// "--" padded to the same width.
func pctField(p float64) string {
	if p < 0 {
		return "  --"
	}
	return fmt.Sprintf("%3.0f%%", p)
}

func humanGiB(b uint64) string {
	return fmt.Sprintf("%.1fG", float64(b)/(1024*1024*1024))
}
