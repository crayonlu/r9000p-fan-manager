package main

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

type viewKind int

const (
	vDash viewKind = iota
	vAdv
	vSensors
	vLevels
	vRes
)

type tickMsg time.Time
type doneMsg struct {
	text string
	err  bool
}

var (
	stTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("212"))
	stMuted  = lipgloss.NewStyle().Foreground(lipgloss.Color("245"))
	stDiv    = lipgloss.NewStyle().Foreground(lipgloss.Color("238"))
	stGreen  = lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	stYellow = lipgloss.NewStyle().Foreground(lipgloss.Color("214"))
	stRed    = lipgloss.NewStyle().Foreground(lipgloss.Color("203"))
	stActive = lipgloss.NewStyle().Foreground(lipgloss.Color("42")).Bold(true)
	stSel    = lipgloss.NewStyle().Foreground(lipgloss.Color("212")).Bold(true)
	stResKey = lipgloss.NewStyle().Foreground(lipgloss.Color("81")).Bold(true)
)

type advItem struct{ label, kind string }

var advItems = []advItem{
	{"Platform profile · low-power", "profile:low-power"},
	{"Platform profile · balanced", "profile:balanced"},
	{"Platform profile · performance", "profile:performance"},
	{"Platform profile · custom", "profile:custom"},
	{"Fan curve · default (EC)", "curve:default"},
	{"Fan curve · quiet", "curve:quiet"},
	{"Fan curve · max", "curve:max"},
	{"CPU governor · powersave", "gov:powersave"},
	{"CPU governor · performance", "gov:performance"},
	{"Fan level · raw EC 0-10 ›", "levels"},
	{"Resources detail ›", "resdetail"},
	{"Sensors ›", "sensors"},
	{"Diagnostics (raw values)", "diag"},
	{"‹ Back", "back"},
}

type model struct {
	v          viewKind
	w, h       int
	hw         string
	st         Status
	curDash    int
	curAdv     int
	sensors    []Sensor
	curSens    int
	curLevel   int
	toast      string
	toastErr   bool
	busy       bool
	busyMsg    string
	countdown  int
	cancel     chan struct{}
	updated    time.Time
	res        Resources
	sampler    resourceSampler
	det        ResourcesDetail
	detSampler detailSampler
	resOffset  int
}

func newModel(hw string) model {
	m := model{hw: hw, st: readStatus(hw), updated: time.Now()}
	m.res = m.sampler.sample(hw) // prime the delta state; CPU% shows "—" until the next tick
	return m
}

func (m model) Init() tea.Cmd { return tick() }

func tick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tickMsg(t) })
}

func runMaxCmd(hw string, sec int, cancel <-chan struct{}) tea.Cmd {
	return func() tea.Msg {
		if err := maxFanCancelable(hw, sec, cancel); err != nil {
			return doneMsg{"Error: " + err.Error(), true}
		}
		return doneMsg{"Max fan stopped, previous state restored", false}
	}
}

func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
		return m, nil
	case tickMsg:
		m.st = readStatus(m.hw)
		m.res = m.sampler.sample(m.hw)
		if m.v == vSensors {
			m.sensors = readSensors()
		}
		if m.v == vRes {
			m.det = m.detSampler.sample()
		}
		m.updated = time.Now()
		if m.busy && m.countdown > 0 {
			m.countdown--
			if m.countdown == 0 {
				m.busyMsg = "restoring…"
			}
		}
		return m, tick()
	case doneMsg:
		m.busy = false
		m.cancel = nil
		m.countdown = 0
		m.toast = msg.text
		m.toastErr = msg.err
		m.st = readStatus(m.hw)
		return m, nil
	case tea.KeyMsg:
		if m.busy {
			if msg.String() == "esc" {
				if m.cancel != nil {
					close(m.cancel)
					m.cancel = nil
				}
				m.busyMsg = "cancelling…"
			}
			return m, nil
		}
		switch m.v {
		case vDash:
			return m.updateDash(msg)
		case vAdv:
			return m.updateAdv(msg)
		case vLevels:
			return m.updateLevels(msg)
		case vRes:
			return m.updateRes(msg)
		default:
			return m.updateSensors(msg)
		}
	}
	return m, nil
}

func (m model) updateDash(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		if m.curDash > 0 {
			m.curDash--
		}
	case "down", "j":
		if m.curDash < 5 {
			m.curDash++
		}
	case "q", "ctrl+c", "esc":
		return m, tea.Quit
	case "enter":
		m.toast, m.toastErr = "", false
		switch m.curDash {
		case 0:
			m.toast, m.toastErr = apply(func() error { return setMode(m.hw, modeQuiet) }, "Quiet mode applied")
		case 1:
			m.toast, m.toastErr = apply(func() error { return setMode(m.hw, modeBalanced) }, "Balanced mode applied")
		case 2:
			m.toast, m.toastErr = apply(func() error { return setMode(m.hw, modePerformance) }, "Performance mode applied")
		case 3:
			ch := make(chan struct{})
			m.cancel = ch
			m.busy = true
			m.countdown = 30
			m.busyMsg = "Max fan running"
			return m, tea.Batch(tick(), runMaxCmd(m.hw, 30, ch))
		case 4:
			m.v = vAdv
			m.curAdv = 0
		case 5:
			m.v = vLevels
			m.curLevel = currentECLevelSelection()
		}
		m.st = readStatus(m.hw)
	}
	return m, nil
}

func (m model) updateAdv(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		if m.curAdv > 0 {
			m.curAdv--
		}
	case "down", "j":
		if m.curAdv < len(advItems)-1 {
			m.curAdv++
		}
	case "esc", "left", "h", "backspace":
		m.v = vDash
		return m, nil
	case "q", "ctrl+c":
		return m, tea.Quit
	case "enter":
		m.toast, m.toastErr = "", false
		it := advItems[m.curAdv]
		switch {
		case strings.HasPrefix(it.kind, "profile:"):
			name := strings.TrimPrefix(it.kind, "profile:")
			m.toast, m.toastErr = apply(func() error { return setProfile(name) }, "profile set to "+name)
		case strings.HasPrefix(it.kind, "curve:"):
			name := strings.TrimPrefix(it.kind, "curve:")
			m.toast, m.toastErr = apply(func() error { return setCurvePreset(m.hw, name) }, "fan curve: "+name)
		case strings.HasPrefix(it.kind, "gov:"):
			setGovernor(strings.TrimPrefix(it.kind, "gov:"))
			m.toast = "governor: " + strings.TrimPrefix(it.kind, "gov:")
		case it.kind == "levels":
			m.v = vLevels
			m.curLevel = currentECLevelSelection()
		case it.kind == "resdetail":
			m.resOffset = 0
			m.det = m.detSampler.sample()
			m.v = vRes
		case it.kind == "sensors":
			m.sensors = readSensors()
			m.curSens = 0
			m.v = vSensors
		case it.kind == "diag":
			m.toast = fmt.Sprintf("profile=%s ppd=%s gov=%s fan=%d/%d temp=%d/%d",
				m.st.Profile, m.st.PPD, m.st.Governor, m.st.Fan1, m.st.Fan2, m.st.Temp1, m.st.Temp2)
		case it.kind == "back":
			m.v = vDash
		}
		m.st = readStatus(m.hw)
	}
	return m, nil
}

func (m model) updateSensors(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		if m.curSens > 0 {
			m.curSens--
		}
	case "down", "j":
		if m.curSens < len(m.sensors)-1 {
			m.curSens++
		}
	case "esc", "left", "h", "backspace":
		m.v = vAdv
		return m, nil
	case "q", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

func (m model) updateLevels(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		if m.curLevel > 0 {
			m.curLevel--
		}
	case "down", "j":
		if m.curLevel < 10 {
			m.curLevel++
		}
	case "esc", "left", "h", "backspace":
		m.v = vAdv
		return m, nil
	case "q", "ctrl+c":
		return m, tea.Quit
	case "enter":
		level := m.curLevel
		m.toast, m.toastErr = apply(func() error { return setECLevel(level) },
			fmt.Sprintf("fan level %d applied", level))
	}
	return m, nil
}

func apply(fn func() error, okMsg string) (string, bool) {
	if err := fn(); err != nil {
		return "Error: " + err.Error(), true
	}
	return okMsg, false
}

// ---- render helpers ----

func (m model) width() int {
	w := m.w
	if w <= 0 {
		w = 66
	}
	if w > 74 {
		w = 74
	}
	if w < 40 {
		w = 40
	}
	return w
}

func healthOf(st Status) (string, lipgloss.Style) {
	if st.Temp1 == 0 && st.Temp2 == 0 {
		return "N/A", stMuted
	}
	t := st.Temp1
	if st.Temp2 > t {
		t = st.Temp2
	}
	switch {
	case t >= 85:
		return "HOT", stRed
	case t >= 70:
		return "WARM", stYellow
	default:
		return "HEALTHY", stGreen
	}
}

func tempStyle(t int) lipgloss.Style {
	switch {
	case t >= 85:
		return stRed
	case t >= 70:
		return stYellow
	default:
		return stGreen
	}
}

func bar(rpm int) string {
	n := rpm * 10 / 5500
	if n < 0 {
		n = 0
	}
	if n > 10 {
		n = 10
	}
	return "[" + strings.Repeat("▓", n) + strings.Repeat("░", 10-n) + "]"
}

func spread(l, r string, w int) string {
	pad := w - lipgloss.Width(l) - lipgloss.Width(r)
	if pad < 1 {
		pad = 1
	}
	return l + strings.Repeat(" ", pad) + r
}

// ---- views ----

func (m model) View() string {
	switch m.v {
	case vAdv:
		return m.viewAdv()
	case vSensors:
		return m.viewSensors()
	case vLevels:
		return m.viewLevels()
	case vRes:
		return m.viewRes()
	default:
		return m.viewDash()
	}
}

// resKeyCol is the fixed width of the leading label column. Every resource
// row — CPU/MEM/GPU totals, per-core rows, and text rows — shares this width so
// the content always starts at the same column.
const resKeyCol = 5

func resKey(label string) string {
	return stResKey.Render(fmt.Sprintf("%-*s", resKeyCol, label))
}

func barStyled(p float64) string {
	bar := barPct(p)
	switch {
	case p < 0:
		return stMuted.Render(bar)
	case p >= 85:
		return stRed.Render(bar)
	case p >= 70:
		return stYellow.Render(bar)
	default:
		return stGreen.Render(bar)
	}
}

// metricRow renders "LABEL [bar] pct  detail" on the shared column grid.
func metricRow(label string, p float64, detail string) string {
	return resKey(label) + " " + barStyled(p) + " " + pctField(p) + "  " + detail
}

// textRow renders "LABEL detail" with detail aligned to the bar column.
func textRow(label, detail string) string {
	return resKey(label) + " " + detail
}

func resRule(w int) string {
	if w > 56 {
		w = 56
	}
	if w < 10 {
		w = 10
	}
	return stDiv.Render(strings.Repeat("-", w))
}

// resourceSection renders the compact CPU / MEM / GPU usage block.
func (m model) resourceSection() string {
	r := m.res
	var b strings.Builder
	b.WriteString(stMuted.Render("Resources") + "\n")

	freq := "--"
	if r.CPUMHz > 0 {
		freq = fmt.Sprintf("%.1fGHz", float64(r.CPUMHz)/1000)
	}
	cpuTail := freq
	if r.CPUPowerW >= 0 {
		cpuTail += fmt.Sprintf("  %.0fW", r.CPUPowerW)
	}
	b.WriteString(metricRow("CPU", r.CPUPercent, cpuTail) + "\n")

	memPct := 0.0
	if r.MemTotal > 0 {
		memPct = float64(r.MemUsed) * 100 / float64(r.MemTotal)
	}
	b.WriteString(metricRow("MEM", memPct, fmt.Sprintf("%s/%s", humanGiB(r.MemUsed), humanGiB(r.MemTotal))) + "\n")

	if r.GPUAvailable {
		pw := "--"
		if r.GPUPowerW >= 0 {
			pw = fmt.Sprintf("%.0fW", r.GPUPowerW)
		}
		b.WriteString(metricRow("GPU", r.GPUPercent, fmt.Sprintf("%s/%s  %s", humanGiB(r.GPUMemUsed), humanGiB(r.GPUMemTotal), pw)) + "\n")
	} else {
		b.WriteString(metricRow("GPU", -1, stMuted.Render("nvidia-smi unavailable")) + "\n")
	}
	return b.String()
}

func (m model) viewDash() string {
	w := m.width()
	div := stDiv.Render(strings.Repeat("─", w))
	hl, hs := healthOf(m.st)

	var b strings.Builder
	b.WriteString(spread(stTitle.Render("● R9000P Fan"), hs.Render(hl), w) + "\n")
	b.WriteString(div + "\n")
	b.WriteString(fmt.Sprintf("FAN  %d / %d rpm %s\n", m.st.Fan1, m.st.Fan2, bar(m.st.Fan1)))
	b.WriteString(fmt.Sprintf("TEMP %s / %s      POWER %s\n",
		tempStyle(m.st.Temp1).Render(fmt.Sprintf("CPU %d°C", m.st.Temp1)),
		tempStyle(m.st.Temp2).Render(fmt.Sprintf("GPU %d°C", m.st.Temp2)), m.st.PPD))
	b.WriteString(div + "\n")
	b.WriteString(m.resourceSection())
	b.WriteString(div + "\n")

	active := currentMode(m.st)
	modes := []struct{ key, label, desc string }{
		{modeQuiet, "Quiet", "low noise (power-saver)"},
		{modeBalanced, "Balanced", "everyday"},
		{modePerformance, "Performance", "max perf (louder)"},
	}
	b.WriteString(stMuted.Render("Mode") + "\n")
	for i, mo := range modes {
		b.WriteString(m.rowLine(i, fmt.Sprintf("%-12s %s", mo.label, mo.desc), active == mo.key) + "\n")
	}
	b.WriteString("\n" + stMuted.Render("Actions") + "\n")
	b.WriteString(m.rowLine(3, "Max fan 30s     spin to max, then restore", false) + "\n")
	b.WriteString(m.rowLine(4, "Advanced ›      sensors · fan curve · profile", false) + "\n")
	b.WriteString(m.rowLine(5, "Fan level ›      raw EC 0-10, 0 = off", false) + "\n")
	b.WriteString(div + "\n")

	if m.busy {
		b.WriteString(stSel.Render(fmt.Sprintf("%s… %ds left (Esc to cancel)", m.busyMsg, m.countdown)) + "\n")
	} else if m.toast != "" {
		st := stGreen
		if m.toastErr {
			st = stRed
		}
		b.WriteString(st.Render(m.toast) + "\n")
	} else {
		b.WriteString("\n")
	}
	ago := int(time.Since(m.updated).Seconds())
	b.WriteString(spread(stMuted.Render("↑↓ move  ↵ apply  q quit"),
		stMuted.Render(fmt.Sprintf("updated %ds ago", ago)), w) + "\n")
	return b.String()
}

func (m model) rowLine(idx int, text string, active bool) string {
	sel := m.curDash == idx
	mark := "  "
	if sel {
		mark = "▸ "
	}
	check := "○ "
	if active {
		check = "● "
	}
	line := mark + check + text
	if active {
		return stActive.Render(line)
	}
	if sel {
		return stSel.Render(line)
	}
	return line
}

func (m model) viewAdv() string {
	w := m.width()
	div := stDiv.Render(strings.Repeat("─", w))
	var b strings.Builder
	b.WriteString(spread(stTitle.Render("R9000P Fan · Advanced"), stMuted.Render("esc back"), w) + "\n")
	b.WriteString(div + "\n")
	for i, it := range advItems {
		mark := "  "
		if i == m.curAdv {
			mark = "▸ "
		}
		line := mark + it.label
		if i == m.curAdv {
			b.WriteString(stSel.Render(line) + "\n")
		} else {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString(div + "\n")
	if m.toast != "" {
		st := stGreen
		if m.toastErr {
			st = stRed
		}
		b.WriteString(st.Render(m.toast) + "\n")
	} else {
		b.WriteString("\n")
	}
	b.WriteString(stMuted.Render("↑↓ move   ↵ apply   esc/← back   q quit") + "\n")
	return b.String()
}

func (m model) viewSensors() string {
	w := m.width()
	div := stDiv.Render(strings.Repeat("─", w))
	var b strings.Builder
	b.WriteString(spread(stTitle.Render("R9000P Fan · Sensors"), stMuted.Render("esc back"), w) + "\n")
	b.WriteString(div + "\n")

	visible := m.h - 6
	if visible < 5 {
		visible = 5
	}
	n := len(m.sensors)
	off := 0
	if m.curSens >= visible {
		off = m.curSens - visible + 1
	}
	end := off + visible
	if end > n {
		end = n
	}
	if n == 0 {
		b.WriteString(stMuted.Render("no sensors found") + "\n")
	}
	for i := off; i < end; i++ {
		s := m.sensors[i]
		mark := "  "
		if i == m.curSens {
			mark = "▸ "
		}
		name := fmt.Sprintf("%-8s %-22s", sensorTitle(s), s.Label)
		line := mark + name + tempStyle(s.Temp).Render(fmt.Sprintf("%3d°C", s.Temp))
		if i == m.curSens {
			b.WriteString(stSel.Render(mark+name) + tempStyle(s.Temp).Render(fmt.Sprintf("%3d°C", s.Temp)) + "\n")
		} else {
			b.WriteString(line + "\n")
		}
	}
	b.WriteString(div + "\n")
	pos := ""
	if n > 0 {
		pos = fmt.Sprintf("%d/%d", m.curSens+1, n)
	}
	b.WriteString(spread(stMuted.Render("↑↓ scroll   esc/← back   q quit"), stMuted.Render(pos), w) + "\n")
	return b.String()
}

func (m model) updateRes(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "up", "k":
		if m.resOffset > 0 {
			m.resOffset--
		}
	case "down", "j":
		if m.resOffset < len(m.detailLines(m.width()))-1 {
			m.resOffset++
		}
	case "esc", "left", "h", "backspace":
		m.v = vAdv
		return m, nil
	case "q", "ctrl+c":
		return m, tea.Quit
	}
	return m, nil
}

// detailLines renders the full resources detail page as a flat list of lines.
func (m model) detailLines(w int) []string {
	r, d := m.res, m.det
	var lines []string
	pad := strings.Repeat(" ", resKeyCol) + " "
	key := func(label string) string {
		if label == "" {
			return pad
		}
		return stResKey.Render(fmt.Sprintf("%-*s", resKeyCol, label)) + " "
	}
	row := func(label string, p float64, detail string) string {
		return key(label) + barStyled(p) + " " + pctField(p) + "  " + detail
	}
	text := func(label, detail string) string { return key(label) + detail }

	freq := "--"
	if r.CPUMHz > 0 {
		freq = fmt.Sprintf("%.1fGHz", float64(r.CPUMHz)/1000)
	}
	cpuTail := freq
	if r.CPUPowerW >= 0 {
		cpuTail += fmt.Sprintf("  pkg %.0fW", r.CPUPowerW)
	}
	lines = append(lines, stResKey.Render("CPU"))
	lines = append(lines, row("ALL", r.CPUPercent, cpuTail))
	for i, p := range d.PerCorePct {
		mhz := 0
		if i < len(d.PerCoreMHz) {
			mhz = d.PerCoreMHz[i]
		}
		lines = append(lines, row(fmt.Sprintf("c%d", i), p, fmt.Sprintf("%dMHz", mhz)))
	}
	lines = append(lines, resRule(w))

	lines = append(lines, stResKey.Render("Memory"))
	memPct := 0.0
	if r.MemTotal > 0 {
		memPct = float64(r.MemUsed) * 100 / float64(r.MemTotal)
	}
	lines = append(lines, row("", memPct, fmt.Sprintf("%s/%s  cached %s",
		humanGiB(r.MemUsed), humanGiB(r.MemTotal), humanGiB(d.MemCached))))
	if d.SwapTotal > 0 {
		lines = append(lines, text("", fmt.Sprintf("swap %s/%s", humanGiB(d.SwapUsed), humanGiB(d.SwapTotal))))
	} else {
		lines = append(lines, text("", "swap none"))
	}

	lines = append(lines, stResKey.Render("GPU"))
	if r.GPUAvailable {
		pw := "--"
		if r.GPUPowerW >= 0 {
			pw = fmt.Sprintf("%.0fW", r.GPUPowerW)
		}
		lines = append(lines, row("", r.GPUPercent, fmt.Sprintf("%s/%s  %d°C  %s  %dMHz",
			humanGiB(r.GPUMemUsed), humanGiB(r.GPUMemTotal), r.GPUTemp, pw, r.GPUClockMHz)))
	} else {
		lines = append(lines, row("", -1, stMuted.Render("nvidia-smi unavailable (driver N/A)")))
	}
	lines = append(lines, resRule(w))

	lines = append(lines, stResKey.Render("Disk"))
	lines = append(lines, text("", fmt.Sprintf("read %s  write %s", humanRate(d.DiskReadBps), humanRate(d.DiskWriteBps))))

	lines = append(lines, stResKey.Render("Network"))
	if len(d.Net) == 0 {
		lines = append(lines, text("", "--"))
	}
	for _, n := range d.Net {
		lines = append(lines, text("", fmt.Sprintf("%-8s rx %s  tx %s", n.Name, humanRate(n.RxBps), humanRate(n.TxBps))))
	}

	lines = append(lines, stResKey.Render("Battery"))
	if d.Battery.Present {
		pw := ""
		if d.Battery.PowerW >= 0 {
			pw = fmt.Sprintf("  %.1fW", d.Battery.PowerW)
		}
		lines = append(lines, text("", fmt.Sprintf("%d%%  %s%s", d.Battery.Capacity, d.Battery.Status, pw)))
	} else {
		lines = append(lines, text("", "no battery"))
	}
	return lines
}

func (m model) viewRes() string {
	w := m.width()
	div := stDiv.Render(strings.Repeat("─", w))
	lines := m.detailLines(w)

	visible := m.h - 6
	if visible < 5 {
		visible = 5
	}
	off := m.resOffset
	if off > len(lines)-visible {
		off = len(lines) - visible
	}
	if off < 0 {
		off = 0
	}
	end := off + visible
	if end > len(lines) {
		end = len(lines)
	}

	var b strings.Builder
	b.WriteString(spread(stTitle.Render("R9000P Fan · Resources"), stMuted.Render("esc back"), w) + "\n")
	b.WriteString(div + "\n")
	for _, ln := range lines[off:end] {
		b.WriteString(ln + "\n")
	}
	b.WriteString(div + "\n")
	pos := fmt.Sprintf("%d-%d/%d", off+1, end, len(lines))
	b.WriteString(spread(stMuted.Render("↑↓ scroll   esc/← back   q quit"), stMuted.Render(pos), w) + "\n")
	return b.String()
}

func (m model) viewLevels() string {
	w := m.width()
	div := stDiv.Render(strings.Repeat("─", w))
	r1, r2 := levelRPMs()
	levels, err := readECLevels()
	active := -1
	if err == nil {
		active = activeECLevel(levels)
	}

	var b strings.Builder
	b.WriteString(spread(stTitle.Render("R9000P Fan · Fan Level"), stMuted.Render("esc back"), w) + "\n")
	b.WriteString(div + "\n")
	b.WriteString(stMuted.Render("EC raw level 0-10 · custom profile required") + "\n")

	for i := 0; i <= 10; i++ {
		mark := "  "
		if i == m.curLevel {
			mark = "▸ "
		}
		check := "  "
		if i == active {
			check = "● "
		}
		rpm1, rpm2 := rpmForLevel(r1, i), rpmForLevel(r2, i)
		line := fmt.Sprintf("%s%sL%-2d  fan1 %5s  fan2 %5s rpm", mark, check, i, rpm1, rpm2)
		switch {
		case i == m.curLevel:
			b.WriteString(stSel.Render(line) + "\n")
		case i == active:
			b.WriteString(stActive.Render(line) + "\n")
		default:
			b.WriteString(line + "\n")
		}
	}

	b.WriteString(div + "\n")
	b.WriteString(stYellow.Render("L0 stops both fans — use only while idle") + "\n")
	if m.toast != "" {
		st := stGreen
		if m.toastErr {
			st = stRed
		}
		b.WriteString(st.Render(m.toast) + "\n")
	} else {
		b.WriteString("\n")
	}
	b.WriteString(stMuted.Render("↑↓ move   ↵ apply   esc/← back   q quit") + "\n")
	return b.String()
}

func runTUI() {
	ensureRoot()
	hw, err := findHwmon()
	if err != nil {
		fmt.Println("Error:", err)
		return
	}
	p := tea.NewProgram(newModel(hw), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Println("TUI error:", err)
	}
}
