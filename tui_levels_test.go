package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func writeTestFile(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLevelViewRendersLadder(t *testing.T) {
	withFakeECMem(t)
	writeECLevels([]int{1, 1, 1, 1, 1, 1, 1, 1, 1, 1})
	dir := t.TempDir()
	writeTestFile(t, dir, "fan1", "1700 1900 2100")
	writeTestFile(t, dir, "fan2", "1600 1800 2100")

	old1, old2 := levelRPM1Path, levelRPM2Path
	levelRPM1Path, levelRPM2Path = dir+"/fan1", dir+"/fan2"
	t.Cleanup(func() { levelRPM1Path, levelRPM2Path = old1, old2 })

	m := model{v: vLevels, curLevel: 1}
	out := m.viewLevels()
	for _, want := range []string{"L0", "L10", "1700", "1600", "L0 stops both fans"} {
		if !strings.Contains(out, want) {
			t.Fatalf("level view missing %q", want)
		}
	}
}

func TestLevelViewOpensFromDashboardAndAdvanced(t *testing.T) {
	withFakeECMem(t)
	dash, _ := (model{v: vDash, curDash: 5}).updateDash(tea.KeyMsg{Type: tea.KeyEnter})
	if got := dash.(model).v; got != vLevels {
		t.Fatalf("dashboard enter opened view %d, want level view", got)
	}

	idx := -1
	for i, item := range advItems {
		if item.kind == "levels" {
			idx = i
		}
	}
	if idx < 0 {
		t.Fatal("Advanced menu has no fan level entry")
	}
	adv, _ := (model{v: vAdv, curAdv: idx}).updateAdv(tea.KeyMsg{Type: tea.KeyEnter})
	if got := adv.(model).v; got != vLevels {
		t.Fatalf("advanced enter opened view %d, want level view", got)
	}
}

func TestLevelViewNavigation(t *testing.T) {
	withFakeECMem(t)
	m := model{v: vLevels, curLevel: 1}
	next, _ := m.updateLevels(tea.KeyMsg{Type: tea.KeyDown})
	if got := next.(model).curLevel; got != 2 {
		t.Fatalf("cursor = %d, want 2", got)
	}
	back, _ := next.(model).updateLevels(tea.KeyMsg{Type: tea.KeyEsc})
	if got := back.(model).v; got != vAdv {
		t.Fatalf("view = %d, want Advanced", got)
	}
}
