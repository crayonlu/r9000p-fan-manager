package main

import (
	"os"
	"path/filepath"
	"testing"
)

func withFakeECMem(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ecmem")
	if err := os.WriteFile(path, make([]byte, ecTableSize), 0o644); err != nil {
		t.Fatal(err)
	}
	oldPath, oldOffset := ecMemPath, ecTableOffset
	ecMemPath, ecTableOffset = path, 0
	t.Cleanup(func() {
		ecMemPath, ecTableOffset = oldPath, oldOffset
	})
	return path
}

func TestECLevelRoundTrip(t *testing.T) {
	withFakeECMem(t)
	want := []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 10}
	if err := writeECLevels(want); err != nil {
		t.Fatal(err)
	}
	got, err := readECLevels()
	if err != nil {
		t.Fatal(err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("level %d = %d, want %d", i+1, got[i], want[i])
		}
	}
}

func TestActiveECLevelIgnoresFirstPoint(t *testing.T) {
	cases := []struct {
		levels []int
		want   int
	}{
		{[]int{1, 2, 3, 4, 5, 6, 7, 8, 8, 8}, 2},
		{[]int{10, 4, 4, 4, 4, 4, 4, 4, 4, 4}, 4},
		{[]int{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}, 0},
	}
	for _, tc := range cases {
		if got := activeECLevel(tc.levels); got != tc.want {
			t.Fatalf("activeECLevel(%v) = %d, want %d", tc.levels, got, tc.want)
		}
	}
}

func TestSetECLevelUsesCustomProfile(t *testing.T) {
	withFakeSysfs(t)
	withFakeECMem(t)
	if err := setECLevel(1); err != nil {
		t.Fatal(err)
	}
	if got := readProfile(t, profileClassPath); got != "custom" {
		t.Fatalf("profile = %q, want custom", got)
	}
	levels, err := readECLevels()
	if err != nil {
		t.Fatal(err)
	}
	for i, v := range levels {
		if v != 1 {
			t.Fatalf("point %d = %d, want 1", i+1, v)
		}
	}
	if err := setECLevel(11); err == nil {
		t.Fatal("level 11 should be rejected")
	}
}

func TestRPMForLevel(t *testing.T) {
	ladder := []int{1700, 1900, 2100}
	cases := map[int]string{0: "0", 1: "1700", 2: "1900", 3: "2100", 4: "-"}
	for level, want := range cases {
		if got := rpmForLevel(ladder, level); got != want {
			t.Fatalf("level %d = %s, want %s", level, got, want)
		}
	}
}

func TestLevelRPMs(t *testing.T) {
	dir := t.TempDir()
	p1 := filepath.Join(dir, "fan1")
	p2 := filepath.Join(dir, "fan2")
	if err := os.WriteFile(p1, []byte("1700 1900 2100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p2, []byte("1600 1800 2100\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old1, old2 := levelRPM1Path, levelRPM2Path
	levelRPM1Path, levelRPM2Path = p1, p2
	t.Cleanup(func() { levelRPM1Path, levelRPM2Path = old1, old2 })

	r1, r2 := levelRPMs()
	if len(r1) != 3 || r1[0] != 1700 || len(r2) != 3 || r2[2] != 2100 {
		t.Fatalf("unexpected ladders: %v / %v", r1, r2)
	}
}
