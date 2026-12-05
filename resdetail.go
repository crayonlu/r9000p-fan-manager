package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// NetRate is the throughput of one network interface in bytes/second.
type NetRate struct {
	Name         string
	RxBps, TxBps float64
}

// BatteryInfo is a lightweight battery snapshot.
type BatteryInfo struct {
	Present  bool
	Capacity int
	Status   string
	PowerW   float64 // -1 when unknown
}

// ResourcesDetail holds the metrics only shown on the detailed resources page.
type ResourcesDetail struct {
	PerCorePct []float64 // per-thread utilization, -1 until measured
	PerCoreMHz []int

	MemCached uint64
	SwapUsed  uint64
	SwapTotal uint64

	DiskReadBps  float64
	DiskWriteBps float64

	Net     []NetRate
	Battery BatteryInfo
}

type coreTimes struct{ busy, idle uint64 }
type diskTimes struct{ rsect, wsect uint64 }
type netTimes struct{ rx, tx uint64 }

type detailSampler struct {
	prevCores  []coreTimes
	haveCores  bool
	prevDisk   map[string]diskTimes
	prevDiskAt time.Time
	haveDisk   bool
	prevNet    map[string]netTimes
	prevNetAt  time.Time
	haveNet    bool
}

// sample returns a fresh detail snapshot. Rates are deltas against the
// previous call; the first call reports -1 / zero for them.
func (s *detailSampler) sample() ResourcesDetail {
	var d ResourcesDetail

	if cores, ok := readPerCoreTimes(); ok {
		d.PerCorePct = make([]float64, len(cores))
		for i := range cores {
			d.PerCorePct[i] = -1
			if s.haveCores && i < len(s.prevCores) {
				db := float64(cores[i].busy - s.prevCores[i].busy)
				di := float64(cores[i].idle - s.prevCores[i].idle)
				if tot := db + di; tot > 0 {
					d.PerCorePct[i] = db * 100 / tot
				}
			}
		}
		s.prevCores, s.haveCores = cores, true
	}
	d.PerCoreMHz = readPerCoreMHz()

	if cached, swapUsed, swapTotal, ok := readMemExtra(); ok {
		d.MemCached, d.SwapUsed, d.SwapTotal = cached, swapUsed, swapTotal
	}

	now := time.Now()
	if cur, ok := readDiskStats(); ok {
		if s.haveDisk {
			if dt := now.Sub(s.prevDiskAt).Seconds(); dt > 0 {
				for name, c := range cur {
					p, ok := s.prevDisk[name]
					if !ok {
						continue
					}
					d.DiskReadBps += float64(c.rsect-p.rsect) * 512 / dt
					d.DiskWriteBps += float64(c.wsect-p.wsect) * 512 / dt
				}
			}
		}
		s.prevDisk, s.prevDiskAt, s.haveDisk = cur, now, true
	}

	if cur, ok := readNetDev(); ok {
		if s.haveNet {
			if dt := now.Sub(s.prevNetAt).Seconds(); dt > 0 {
				for name, c := range cur {
					p, ok := s.prevNet[name]
					if !ok {
						continue
					}
					d.Net = append(d.Net, NetRate{Name: name, RxBps: float64(c.rx-p.rx) / dt, TxBps: float64(c.tx-p.tx) / dt})
				}
				sort.Slice(d.Net, func(i, j int) bool { return d.Net[i].Name < d.Net[j].Name })
			}
		}
		s.prevNet, s.prevNetAt, s.haveNet = cur, now, true
	}

	d.Battery = readBattery()
	return d
}

func readPerCoreTimes() ([]coreTimes, bool) {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return nil, false
	}
	var cores []coreTimes
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 5 || f[0] == "cpu" {
			continue
		}
		idx, err := strconv.Atoi(strings.TrimPrefix(f[0], "cpu"))
		if err != nil {
			continue
		}
		var v [8]uint64
		for i := 0; i < 8 && i+1 < len(f); i++ {
			v[i], _ = strconv.ParseUint(f[i+1], 10, 64)
		}
		busy := v[0] + v[1] + v[2] + v[5] + v[6] + v[7]
		idle := v[3] + v[4]
		for len(cores) <= idx {
			cores = append(cores, coreTimes{})
		}
		cores[idx] = coreTimes{busy: busy, idle: idle}
	}
	if len(cores) == 0 {
		return nil, false
	}
	return cores, true
}

func readPerCoreMHz() []int {
	files, _ := filepath.Glob("/sys/devices/system/cpu/cpu[0-9]*/cpufreq/scaling_cur_freq")
	type entry struct{ idx, mhz int }
	var list []entry
	for _, p := range files {
		base := filepath.Base(filepath.Dir(filepath.Dir(p))) // cpuN
		idx, err := strconv.Atoi(strings.TrimPrefix(base, "cpu"))
		if err != nil {
			continue
		}
		khz, err := strconv.ParseUint(readStr(p), 10, 64)
		if err != nil {
			continue
		}
		list = append(list, entry{idx: idx, mhz: int(khz / 1000)})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].idx < list[j].idx })
	mhz := make([]int, len(list))
	for i, e := range list {
		mhz[i] = e.mhz
	}
	return mhz
}

func readMemExtra() (cached, swapUsed, swapTotal uint64, ok bool) {
	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, 0, 0, false
	}
	var swapFree uint64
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
		case "Cached:":
			cached = kb * 1024
		case "SwapTotal:":
			swapTotal = kb * 1024
		case "SwapFree:":
			swapFree = kb * 1024
		}
	}
	swapUsed = swapTotal - swapFree
	return cached, swapUsed, swapTotal, true
}

var diskNameRe = regexp.MustCompile(`^(nvme\d+n\d+|sd[a-z]+|vd[a-z]+|mmcblk\d+)$`)

func readDiskStats() (map[string]diskTimes, bool) {
	data, err := os.ReadFile("/proc/diskstats")
	if err != nil {
		return nil, false
	}
	out := map[string]diskTimes{}
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !diskNameRe.MatchString(f[2]) {
			continue
		}
		rs, _ := strconv.ParseUint(f[5], 10, 64) // sectors read
		ws, _ := strconv.ParseUint(f[9], 10, 64) // sectors written
		out[f[2]] = diskTimes{rsect: rs, wsect: ws}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func readNetDev() (map[string]netTimes, bool) {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return nil, false
	}
	out := map[string]netTimes{}
	for i, line := range strings.Split(string(data), "\n") {
		if i < 2 { // two header lines
			continue
		}
		idx := strings.Index(line, ":")
		if idx < 0 {
			continue
		}
		name := strings.TrimSpace(line[:idx])
		if name == "" || name == "lo" {
			continue
		}
		f := strings.Fields(line[idx+1:])
		if len(f) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(f[0], 10, 64)
		tx, _ := strconv.ParseUint(f[8], 10, 64)
		out[name] = netTimes{rx: rx, tx: tx}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func readBattery() BatteryInfo {
	b := BatteryInfo{PowerW: -1}
	base := "/sys/class/power_supply/BAT0"
	if !fileExists(filepath.Join(base, "capacity")) {
		return b
	}
	b.Present = true
	b.Capacity = readInt(filepath.Join(base, "capacity"))
	b.Status = readStr(filepath.Join(base, "status"))
	if uw := readInt(filepath.Join(base, "power_now")); uw > 0 {
		b.PowerW = float64(uw) / 1e6
	} else {
		cur := readInt(filepath.Join(base, "current_now"))
		volt := readInt(filepath.Join(base, "voltage_now"))
		if cur > 0 && volt > 0 {
			b.PowerW = float64(cur) * float64(volt) / 1e12
		}
	}
	return b
}

func humanRate(bps float64) string {
	switch {
	case bps >= 1<<30:
		return fmt.Sprintf("%.1fG/s", bps/(1<<30))
	case bps >= 1<<20:
		return fmt.Sprintf("%.1fM/s", bps/(1<<20))
	case bps >= 1<<10:
		return fmt.Sprintf("%.0fK/s", bps/(1<<10))
	default:
		return fmt.Sprintf("%.0fB/s", bps)
	}
}
