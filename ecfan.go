package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// The LenovoLegionLinux driver clamps EC fan-table point 9 to level 3. On this
// EC the active level in custom mode is the minimum of points 2..10, so the
// driver clamp keeps the fans at level 3 (about 2100 RPM). Reading and writing
// the EC RAM table directly bypasses that clamp and allows levels 0 and 1.
//
// Table layout: EC RAM F9F0..F9F9 (10 bytes), reached through /dev/mem at
// physical address 0xFE0B09F0 on the R9000P ARX8 (82WM).
var (
	ecMemPath     = "/dev/mem"
	ecTableOffset = int64(0xFE0B09F0)
	levelRPM1Path = "/sys/devices/platform/legion/fan1_level_rpm_table"
	levelRPM2Path = "/sys/devices/platform/legion/fan2_level_rpm_table"
)

const ecTableSize = 10

// readECLevels returns the ten raw EC fan levels.
func readECLevels() ([]int, error) {
	f, err := os.Open(ecMemPath)
	if err != nil {
		return nil, fmt.Errorf("open EC memory: %w", err)
	}
	defer f.Close()

	buf := make([]byte, ecTableSize)
	if _, err := f.ReadAt(buf, ecTableOffset); err != nil {
		return nil, fmt.Errorf("read EC fan table: %w", err)
	}
	levels := make([]int, ecTableSize)
	for i, b := range buf {
		levels[i] = int(b)
	}
	return levels, nil
}

// writeECLevels writes the ten raw EC fan levels. The EC uses the minimum of
// points 2..10, so callers normally pass the same level for every point.
func writeECLevels(levels []int) error {
	if len(levels) != ecTableSize {
		return fmt.Errorf("need %d fan levels, got %d", ecTableSize, len(levels))
	}
	buf := make([]byte, ecTableSize)
	for i, v := range levels {
		if v < 0 || v > 255 {
			return fmt.Errorf("level %d out of range 0..255", v)
		}
		buf[i] = byte(v)
	}
	f, err := os.OpenFile(ecMemPath, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("open EC memory: %w", err)
	}
	defer f.Close()
	if _, err := f.WriteAt(buf, ecTableOffset); err != nil {
		return fmt.Errorf("write EC fan table: %w", err)
	}
	return nil
}

// activeECLevel returns the level the EC actually applies. Point 1 is ignored
// in custom mode; the lowest of points 2..10 wins.
func activeECLevel(levels []int) int {
	if len(levels) < ecTableSize {
		return -1
	}
	low := levels[1]
	for _, v := range levels[2:ecTableSize] {
		if v < low {
			low = v
		}
	}
	return low
}

// setECLevel applies a raw level 0..10 to all points. Level 0 stops both fans;
// level 1 is about 1700/1600 RPM. Custom mode is required for the EC to use
// the table.
func setECLevel(level int) error {
	if level < 0 || level > 10 {
		return fmt.Errorf("fan level must be 0..10, got %d", level)
	}
	if readStr(profilePath()) != "custom" {
		if err := setProfile("custom"); err != nil {
			return err
		}
		// Switching to custom makes the firmware reload its default curve
		// asynchronously; wait for that write before writing raw levels.
		time.Sleep(1500 * time.Millisecond)
	}
	levels := make([]int, ecTableSize)
	for i := range levels {
		levels[i] = level
	}
	return writeECLevels(levels)
}

// levelRPMs reads the firmware RPM ladders used by the level view.
func levelRPMs() ([]int, []int) {
	parse := func(path string) []int {
		fields := strings.Fields(readStr(path))
		out := make([]int, 0, len(fields))
		for _, field := range fields {
			v, err := strconv.Atoi(field)
			if err != nil {
				return nil
			}
			out = append(out, v)
		}
		return out
	}
	return parse(levelRPM1Path), parse(levelRPM2Path)
}

// rpmForLevel maps a raw EC level to its ladder RPM. The firmware ladder has
// no entry for level 0 (fans stopped), and level 1 is its first element.
func rpmForLevel(ladder []int, level int) string {
	if level == 0 {
		return "0"
	}
	if level >= 1 && level <= len(ladder) {
		return strconv.Itoa(ladder[level-1])
	}
	return "-"
}

// currentECLevelSelection is the initial cursor in the level view.
func currentECLevelSelection() int {
	levels, err := readECLevels()
	if err != nil {
		return 3
	}
	active := activeECLevel(levels)
	if active < 0 || active > 10 {
		return 3
	}
	return active
}
