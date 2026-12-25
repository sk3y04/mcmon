package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

// overviewOf returns a model on the Performance tab with the Overview open.
func overviewOf(t *testing.T, w, h int) Model {
	t.Helper()
	return press(t, newTestModel(t, w, h), "o")
}

// TestOverviewToggleAndModeIndicator covers the o binding, the tab label that
// names the active mode, and the matching help-bar hint.
func TestOverviewToggleAndModeIndicator(t *testing.T) {
	m := newTestModel(t, 120, 40)
	if m.overview {
		t.Fatal("the device list must be the default mode")
	}
	out := m.render()
	if !strings.Contains(out, "o overview") {
		t.Fatalf("detail-mode help bar does not offer o overview:\n%s", m.helpLine())
	}
	if strings.Contains(out, "Performance: Overview") {
		t.Fatal("overview label shown in detail mode")
	}

	m = press(t, m, "o")
	if !m.overview {
		t.Fatal("o did not open the overview")
	}
	out = m.render()
	if !strings.Contains(out, "1 Performance: Overview") {
		t.Fatalf("tab label does not name the mode:\n%s", strings.Split(out, "\n")[0])
	}
	if !strings.Contains(out, "o details") {
		t.Fatalf("overview help bar does not offer o details: %q", m.helpLine())
	}
	if strings.Contains(out, "Devices") {
		t.Fatal("the device list is still rendered in overview mode")
	}

	m = press(t, m, "o")
	if m.overview {
		t.Fatal("o did not return to the device list")
	}
	if !strings.Contains(m.render(), "Devices") {
		t.Fatalf("device list missing after leaving the overview:\n%s", m.render())
	}
}

// TestOverviewKeyOnlyOnPerformanceTab pins that o is inert elsewhere.
func TestOverviewKeyOnlyOnPerformanceTab(t *testing.T) {
	m := newTestModel(t, 120, 40)
	for _, tab := range []string{"2", "3", "4"} {
		mm := press(t, m, tab)
		mm = press(t, mm, "o")
		if mm.overview {
			t.Fatalf("o opened the overview on tab %d", mm.tab)
		}
	}
}

// TestOverviewRendersEveryDeviceOnce checks that CPU, memory and each detected
// GPU appear exactly once in the card grid.
func TestOverviewRendersEveryDeviceOnce(t *testing.T) {
	m := overviewOf(t, 120, 50)
	out := m.render()
	for _, want := range []string{
		"CPU  AMD Ryzen 9 7950X",
		"Memory",
		"GPU 0: NVIDIA GeForce RTX 3090",
		"GPU 1: Intel Arc Pro B60",
		"GPU 2: Intel Arc Pro B60",
	} {
		if got := strings.Count(out, want); got != 1 {
			t.Fatalf("%q appears %d times, want 1:\n%s", want, got, out)
		}
	}
	// The CPU card carries the headline utilisation, its history graph and the
	// frequency/load/temperature summary.
	for _, want := range []string{"37.5 %", "4200.0 MHz", "load 0.5 0.6 0.7", "61.5 °C", "per-core"} {
		if !strings.Contains(out, want) {
			t.Fatalf("CPU card missing %q:\n%s", want, out)
		}
	}
	// The memory card carries used/total, the breakdown and swap.
	for _, want := range []string{"24.0 GiB / 64.0 GiB", "buffers 1.0 MiB", "avail 40.0 GiB", "swap"} {
		if !strings.Contains(out, want) {
			t.Fatalf("memory card missing %q:\n%s", want, out)
		}
	}
	// A GPU card carries VRAM and the inline sensor row.
	for _, want := range []string{"2.0 GiB / 24.0 GiB", "40.0 °C", "36.0/350.0 W", "210 MHz"} {
		if !strings.Contains(out, want) {
			t.Fatalf("GPU card missing %q:\n%s", want, out)
		}
	}
}

// TestOverviewGridIsResponsive pins the breakpoint behaviour: two columns in
// landscape, one card per row in portrait, and a full-width last card when the
// GPU count is odd.
func TestOverviewGridIsResponsive(t *testing.T) {
	land := overviewOf(t, 130, 50)
	lines := strings.Split(land.render(), "\n")
	row := -1
	for i, l := range lines {
		if strings.Contains(l, "╭─ ▸ CPU") {
			row = i
		}
	}
	if row < 0 {
		t.Fatalf("no focused CPU card in the landscape grid:\n%s", land.render())
	}
	if !strings.Contains(lines[row], "╭─ Memory") {
		t.Fatalf("CPU and Memory are not side by side in landscape:\n%s", lines[row])
	}

	port := overviewOf(t, 100, 60)
	var cpuLine, memLine = -1, -1
	for i, l := range strings.Split(port.render(), "\n") {
		if strings.Contains(l, "╭─ ▸ CPU") {
			cpuLine = i
		}
		if strings.Contains(l, "╭─ Memory") {
			memLine = i
		}
	}
	if cpuLine < 0 || memLine < 0 || cpuLine == memLine {
		t.Fatalf("CPU (line %d) and Memory (line %d) are not stacked in portrait:\n%s",
			cpuLine, memLine, port.render())
	}

	// Three GPUs: the last one cannot pair up, so it keeps a full-width row.
	lastRow := -1
	for i, l := range strings.Split(land.render(), "\n") {
		if strings.Contains(l, "GPU 2: Intel Arc Pro B60") {
			lastRow = i
			if strings.Count(l, "╭") != 1 {
				t.Fatalf("odd GPU row shares its line with another card:\n%s", l)
			}
			if lipgloss.Width(l) != 130 {
				t.Fatalf("full-width GPU card is %d cells, want 130:\n%s", lipgloss.Width(l), l)
			}
		}
	}
	if lastRow < 0 {
		t.Fatalf("GPU 2 card missing from the landscape grid:\n%s", land.render())
	}
}

// TestOverviewEnterOpensDetail covers entering on a card (and j/k focus first):
// the overview closes and the device cursor lands on that card's device.
func TestOverviewEnterOpensDetail(t *testing.T) {
	m := overviewOf(t, 120, 40)
	// Rows are [CPU, Memory][GPU 0, GPU 1][GPU 2]: j moves down a row.
	m = press(t, m, "j")
	if m.ovFocus != 2 {
		t.Fatalf("j focused card %d, want the first GPU card", m.ovFocus)
	}
	next, _ := m.handleKeyString("enter")
	m = next.(Model)
	if m.overview {
		t.Fatal("enter did not leave the overview")
	}
	if got := m.selKey(); got != "gpu:0000:01:00.0" {
		t.Fatalf("selection after enter = %q, want the focused GPU", got)
	}
	out := m.render()
	if !strings.Contains(out, "GPU 0  NVIDIA GeForce RTX 3090") {
		t.Fatalf("GPU detail inspector missing after enter:\n%s", out)
	}

	// Same from a CPU/Memory focus, using h/l within the top row.
	m = overviewOf(t, 120, 40)
	m = press(t, m, "l")
	if m.ovFocus != 1 {
		t.Fatalf("l focused card %d, want memory", m.ovFocus)
	}
	next, _ = m.handleKeyString("enter")
	m = next.(Model)
	if got := m.selKey(); got != "mem" {
		t.Fatalf("selection after enter = %q, want mem", got)
	}
	if !strings.Contains(m.render(), "╭─ Memory") {
		t.Fatalf("memory inspector missing after enter:\n%s", m.render())
	}
}

// TestOverviewScrollsToFocus covers the scrolling viewport on a portrait
// multi-GPU system: the card frame is taller than the body, G brings the last
// card into view, g returns to the top, and nothing overflows.
func TestOverviewScrollsToFocus(t *testing.T) {
	m := overviewOf(t, 80, 24)
	frame, _ := m.overviewFrame()
	if len(frame) <= m.overviewHeight() {
		t.Fatalf("test needs an overflowing frame: %d lines in %d body rows",
			len(frame), m.overviewHeight())
	}
	if m.ovScroll != 0 {
		t.Fatalf("scroll = %d after opening the overview, want 0", m.ovScroll)
	}

	m = press(t, m, "G")
	if m.ovFocus != len(m.overviewCards())-1 {
		t.Fatalf("G focused card %d, want the last one", m.ovFocus)
	}
	if m.ovScroll == 0 {
		t.Fatal("G did not scroll the viewport to the focused card")
	}
	out := m.render()
	if !strings.Contains(out, "╭─ ▸ GPU 2:") {
		t.Fatalf("last card not visible with its focus marker:\n%s", out)
	}

	m = press(t, m, "g")
	if m.ovScroll != 0 {
		t.Fatalf("g left scroll at %d, want 0", m.ovScroll)
	}
	if !strings.Contains(m.render(), "╭─ ▸ CPU") {
		t.Fatalf("g did not bring the CPU card back:\n%s", m.render())
	}

	for _, size := range [][2]int{{80, 24}, {60, 20}, {100, 30}} {
		mm := overviewOf(t, size[0], size[1])
		// Walk the whole focus range; the viewport must follow every card.
		for i := 0; i < len(mm.overviewCards())-1; i++ {
			mm = press(t, mm, "j")
			title := mm.overviewCards()[mm.ovFocus].title
			if !strings.Contains(mm.render(), "▸ "+title) {
				t.Fatalf("%dx%d: focused card %q is off screen (scroll %d):\n%s",
					size[0], size[1], title, mm.ovScroll, mm.render())
			}
		}
	}
}

// TestOverviewMouseWheelScrolls pins the wheel binding and that it is ignored
// outside overview mode.
func TestOverviewMouseWheelScrolls(t *testing.T) {
	m := overviewOf(t, 80, 24)
	next, _ := m.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelDown})
	m = next.(Model)
	if m.ovScroll == 0 {
		t.Fatal("wheel down did not scroll the overview")
	}
	scrolled := m.ovScroll
	next, _ = m.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelUp})
	m = next.(Model)
	if m.ovScroll >= scrolled {
		t.Fatalf("wheel up did not scroll back: %d -> %d", scrolled, m.ovScroll)
	}

	// In detail mode the same event must not move anything.
	detail := newTestModel(t, 80, 24)
	next, _ = detail.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelDown})
	detail = next.(Model)
	if detail.ovScroll != 0 {
		t.Fatalf("wheel scrolled the device list: %d", detail.ovScroll)
	}
}

// TestOverviewOmitsUnavailableGPUFields pins the omission rule: a card never
// prints dash placeholders for sensors the device does not expose.
func TestOverviewOmitsUnavailableGPUFields(t *testing.T) {
	m := overviewOf(t, 120, 50)
	nv := strings.Join(m.overviewGPU("0000:01:00.0", 90, 0), "\n")
	for _, gone := range []string{"gtt", "GTT", "fan", "rpm", "pcie", "PCIe", "driver", "—"} {
		if strings.Contains(nv, gone) {
			t.Fatalf("NVIDIA card renders %q it does not support:\n%s", gone, nv)
		}
	}
	if !strings.Contains(nv, "vram") || !strings.Contains(nv, "40.0 °C") {
		t.Fatalf("NVIDIA card lost its supported rows:\n%s", nv)
	}

	bare := strings.Join(m.overviewGPU("0000:63:00.0", 90, 0), "\n")
	for _, gone := range []string{"vram", "°C", "W", "MHz", "pcie", "driver", "—"} {
		if strings.Contains(bare, gone) {
			t.Fatalf("sensorless card renders %q:\n%s", gone, bare)
		}
	}
	if !strings.Contains(bare, "util") || !strings.Contains(bare, "spark") {
		t.Fatalf("sensorless card lost its utilisation rows:\n%s", bare)
	}
}

// TestOverviewUpdatesLive checks the cards repaint from the same refresh tick
// without any extra polling: a CPU message changes the card and its ring.
func TestOverviewUpdatesLive(t *testing.T) {
	m := overviewOf(t, 120, 50)
	before := len(m.rings["cpu"].Values())
	cpu := m.cpu
	cpu.UtilizationPct = 88.0
	next, _ := m.Update(CPUMsg{Snap: cpu})
	m = next.(Model)
	out := m.render()
	if !strings.Contains(out, "88.0 %") {
		t.Fatalf("CPU card did not repaint after a CPU message:\n%s", out)
	}
	if got := len(m.rings["cpu"].Values()); got != before+1 {
		t.Fatalf("cpu ring has %d samples, want %d (one per tick)", got, before+1)
	}
}

// TestOverviewFrameGeometry pins the cell-exact layout at every supported size:
// exactly h lines of exactly w cells, with no wrapped or torn border rows.
func TestOverviewFrameGeometry(t *testing.T) {
	for _, size := range [][2]int{
		{160, 60}, {120, 40}, {110, 40}, {101, 49}, {100, 60}, {90, 75}, {80, 24}, {60, 20},
	} {
		m := overviewOf(t, size[0], size[1])
		out := m.render()
		lines := strings.Split(out, "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines, want %d", size[0], size[1], len(lines), size[1])
		}
		for i, l := range lines {
			w := lipgloss.Width(l)
			// The header and footer are fit to width, not padded (a footer
			// hint may be shorter than the terminal); every body row is a card
			// row and must be exactly the terminal width.
			if i == 0 || i == size[1]-1 {
				if w > size[0] {
					t.Fatalf("%dx%d: line %d overflows: %q", size[0], size[1], i, l)
				}
				continue
			}
			if w != size[0] {
				t.Fatalf("%dx%d: line %d is %d cells, want %d: %q", size[0], size[1], i, w, size[0], l)
			}
			if strings.ContainsRune(l, 0x1b) {
				t.Fatalf("%dx%d: line %d carries SGR under NO_COLOR: %q", size[0], size[1], i, l)
			}
		}
		frame, _ := m.overviewFrame()
		for i, l := range frame {
			if got := lipgloss.Width(l); got != size[0] {
				t.Fatalf("%dx%d: frame line %d is %d cells, want %d: %q", size[0], size[1], i, got, size[0], l)
			}
		}
	}
}

// TestOverviewResizeKeepsGeometry switches orientation back and forth and
// checks the grid follows the new size with the focus still on screen.
func TestOverviewResizeKeepsGeometry(t *testing.T) {
	m := overviewOf(t, 120, 40)
	m = press(t, m, "G")
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	m = next.(Model)
	if !m.stackedLayout() {
		t.Fatal("resize to portrait did not switch to the stacked grid")
	}
	out := m.render()
	lines := strings.Split(out, "\n")
	if len(lines) != 60 {
		t.Fatalf("portrait: %d lines, want 60", len(lines))
	}
	for i, l := range lines {
		w := lipgloss.Width(l)
		if i == 0 || i == 59 {
			if w > 100 {
				t.Fatalf("portrait line %d overflows: %q", i, l)
			}
			continue
		}
		if w != 100 {
			t.Fatalf("portrait line %d is %d cells, want 100: %q", i, w, l)
		}
	}
	title := m.overviewCards()[m.ovFocus].title
	if !strings.Contains(out, "▸ "+title) {
		t.Fatalf("focused card %q lost after resize:\n%s", title, out)
	}

	next, _ = m.Update(tea.WindowSizeMsg{Width: 130, Height: 50})
	m = next.(Model)
	if m.stackedLayout() {
		t.Fatal("resize back to landscape did not restore the two-column grid")
	}
	out = m.render()
	if n := len(strings.Split(out, "\n")); n != 50 {
		t.Fatalf("landscape: %d lines, want 50", n)
	}
	if !strings.Contains(out, "▸ "+title) {
		t.Fatalf("focused card %q lost after the second resize:\n%s", title, out)
	}
}

// TestOverviewMeter pins the bar: exact width, threshold colour classes and a
// grey idle bar.
func TestOverviewMeter(t *testing.T) {
	m := newTestModel(t, 120, 40)
	for _, pct := range []float64{-5, 0, 12.5, 50, 80, 100, 140} {
		got := m.meter(pct, 20)
		if w := lipgloss.Width(got); w != 20 {
			t.Fatalf("meter(%v) is %d cells, want 20 (%q)", pct, w, got)
		}
		if strings.ContainsRune(got, 0x1b) {
			t.Fatalf("meter(%v) carries SGR under NO_COLOR", pct)
		}
	}
	if got := m.meter(0, 10); got != strings.Repeat("░", 10) {
		t.Fatalf("idle meter = %q, want an empty bar", got)
	}
	if got := m.meter(100, 10); got != strings.Repeat("█", 10) {
		t.Fatalf("full meter = %q, want a filled bar", got)
	}
}

// tallOverview builds a 32-thread model — the shape of a portrait dashboard —
// with the Overview open.
func tallOverview(t *testing.T, w, h int) Model {
	t.Helper()
	m := newTestModel(t, w, h)
	m.cpu.PerThreadPct = make([]float64, 32)
	for i := range m.cpu.PerThreadPct {
		m.cpu.PerThreadPct[i] = float64((i * 7) % 100)
	}
	m.cpu.LogicalCPUs = 32
	// A real machine has hundreds of processes; give the cards a realistic
	// tail so the fill test is not limited by the five-process fixture.
	for i := range 20 {
		pid := uint32(500 + i)
		m.table.Procs[pid] = &models.Process{
			PID: pid, Parent: 1, Name: fmt.Sprintf("worker-%02d", i),
			Usage: models.UsageStats{CPUPct: float64(20 - i), MemoryBytes: uint64(300-10*i) << 20},
		}
	}
	return press(t, m, "o")
}

// TestOverviewFillsTallScreen pins the expansion that a portrait dashboard
// needs (768x1360 px is about 90x75 cells in a typical terminal font): the
// cards grow into the body instead of leaving a blank tail, and the extra room
// is spent on real metrics rather than padding.
func TestOverviewFillsTallScreen(t *testing.T) {
	// 92x66 is a 768x1360 px window at the host font (~8.3x20.5 px cells).
	for _, size := range [][2]int{{92, 66}, {90, 75}, {96, 80}, {100, 90}, {120, 60}} {
		m := tallOverview(t, size[0], size[1])
		body := m.overviewHeight()
		frame, _ := m.overviewFrame()
		if len(frame) > body {
			t.Fatalf("%dx%d: frame is %d rows, body is %d", size[0], size[1], len(frame), body)
		}
		if len(frame) < body-1 {
			t.Fatalf("%dx%d: frame uses %d of %d body rows, leaving a blank tail",
				size[0], size[1], len(frame), body)
		}
		out := m.render()
		for _, want := range []string{
			"per-core",
			"free", "modified", "standby", "dirty", "zram", "arc",
			"vram hist", "enc/dec", "top processes",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("%dx%d: expanded content %q missing:\n%s", size[0], size[1], want, out)
			}
		}
		// Every logical CPU is listed: the grid is the card's primary content.
		if !strings.Contains(out, "cpu31") {
			t.Fatalf("%dx%d: not all 32 cores are listed:\n%s", size[0], size[1], out)
		}
		if strings.Contains(out, "per-core · package temp (first") {
			t.Fatalf("%dx%d: cores were elided: %q", size[0], size[1], out)
		}
		// Every logical CPU is listed with its own row: the grid is the card's
		// primary content and is never elided at these sizes.
		if !strings.Contains(out, "cpu31") {
			t.Fatalf("%dx%d: not all 32 cores are listed:\n%s", size[0], size[1], out)
		}
		if strings.Contains(out, "per-core · package temp (first") {
			t.Fatalf("%dx%d: cores were elided: %q", size[0], size[1], out)
		}
		lines := strings.Split(out, "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines, want %d", size[0], size[1], len(lines), size[1])
		}
		for i, l := range lines[1 : len(lines)-1] {
			if got := lipgloss.Width(l); got != size[0] {
				t.Fatalf("%dx%d: body line %d is %d cells, want %d: %q", size[0], size[1], i+1, got, size[0], l)
			}
		}
	}
}

// TestOverviewCardExpansionIsBudgeted checks the growth is monotonic and never
// overshoots the requested content budget: a taller viewport adds lines, a
// shorter one drops them, and no card renders more than its budget.
func TestOverviewCardExpansionIsBudgeted(t *testing.T) {
	m := tallOverview(t, 90, 75)
	prev := 0
	for _, budget := range []int{6, 10, 14, 20, 30} {
		content := m.overviewContent(m.overviewCards()[0], 88, budget)
		if len(content) > budget {
			t.Fatalf("budget %d produced %d CPU lines", budget, len(content))
		}
		if len(content) < prev {
			t.Fatalf("budget %d shrank the card: %d -> %d lines", budget, prev, len(content))
		}
		prev = len(content)
		for i, line := range content {
			if got := lipgloss.Width(line); got > 88 {
				t.Fatalf("budget %d line %d is %d cells: %q", budget, i, got, line)
			}
		}
	}
	if prev < 20 {
		t.Fatalf("a large budget only produced %d CPU lines; the card cannot fill a tall screen", prev)
	}
}

// TestOverviewGolden keeps the two canonical frames byte-stable.
func TestOverviewGolden(t *testing.T) {
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		_ = os.MkdirAll("testdata/golden", 0o755)
	}
	for _, size := range []struct {
		w, h int
		tall bool
	}{
		{120, 40, false}, {100, 50, false}, {90, 75, true},
	} {
		var m Model
		if size.tall {
			m = tallOverview(t, size.w, size.h)
		} else {
			m = overviewOf(t, size.w, size.h)
		}
		name := fmt.Sprintf("performance_overview_%dx%d.txt", size.w, size.h)
		path := filepath.Join("testdata", "golden", name)
		got := m.render()
		if os.Getenv("UPDATE_GOLDEN") == "1" {
			if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("missing golden %s (run UPDATE_GOLDEN=1 go test ./internal/tui)", path)
		}
		if got != string(want) {
			t.Errorf("%s mismatch:\n--- got ---\n%s\n--- want ---\n%s", name, got, want)
		}
	}
}

// TestOverviewColourSemantics checks the card palette on a colour terminal:
// category accents for the sparklines and load severity for the bars.
func TestOverviewColourSemantics(t *testing.T) {
	m := newTestModel(t, 120, 50)
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	m.pal = newPalette()
	m = press(t, m, "o")
	out := m.render()
	// CPU util 37.5 % is "low" (green 71) and its sparkline is blue (67);
	// memory's usage bar is green and its sparkline magenta (132); the GPU
	// sparkline is green (71).
	for _, want := range []string{"38;5;71", "38;5;67", "38;5;132"} {
		if !strings.Contains(out, want) {
			t.Fatalf("overview is missing accent %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "—") {
		t.Fatalf("overview printed a dash placeholder:\n%s", out)
	}
}

// TestOverviewFocusMarkerSurvivesNoColour pins the monochrome focus cue: the
// border colour is gone under NO_COLOR, so the ▸ title marker must identify the
// focused card.
func TestOverviewFocusMarkerSurvivesNoColour(t *testing.T) {
	m := overviewOf(t, 120, 40)
	if !strings.Contains(m.render(), "▸ CPU") {
		t.Fatalf("focused CPU card has no marker:\n%s", m.render())
	}
	m = press(t, m, "j")
	out := m.render()
	if strings.Contains(out, "▸ CPU") {
		t.Fatalf("focus marker stuck on the CPU card:\n%s", out)
	}
	if !strings.Contains(out, "▸ GPU 0:") {
		t.Fatalf("focus marker did not follow the cursor:\n%s", out)
	}
}

// TestOverviewFocusClampedWhenGPUsChange covers GPU rediscovery: a vanished
// card must not leave the focus index out of range.
func TestOverviewFocusClampedWhenGPUsChange(t *testing.T) {
	m := overviewOf(t, 120, 40)
	m = press(t, m, "G")
	if m.ovFocus != 4 {
		t.Fatalf("focus = %d, want the last GPU card", m.ovFocus)
	}
	next, _ := m.Update(GPUMsg{Snap: m.gpus[:1]})
	m = next.(Model)
	if m.ovFocus >= len(m.overviewCards()) {
		t.Fatalf("focus %d out of range after GPUs changed", m.ovFocus)
	}
	if n := len(strings.Split(m.render(), "\n")); n != 40 {
		t.Fatalf("%d lines after GPU change, want 40", n)
	}
}

// TestOverviewCoreGridShowsEveryCoreAndTemp pins the btop-style core grid: all
// logical CPUs appear with their own meter and percentage, each with its own
// temperature when the platform reports per-core sensors; a package-only
// platform repeats the package reading and labels it as such.
func TestOverviewCoreGridShowsEveryCoreAndTemp(t *testing.T) {
	m := tallOverview(t, 92, 66)
	m.cpu.PerThreadTempC = make([]models.Opt[float64], len(m.cpu.PerThreadPct))
	for i := range m.cpu.PerThreadTempC {
		m.cpu.PerThreadTempC[i] = models.Some(40 + float64(i))
	}
	grid := strings.Join(m.ovCoreGrid(m.cpu, 88, 40), "\n")
	if strings.Contains(grid, "package temp") {
		t.Fatalf("per-core sensors were labelled as a package fallback:\n%s", grid)
	}
	if !strings.Contains(grid, "per-core") {
		t.Fatalf("no per-core heading:\n%s", grid)
	}
	for i := range m.cpu.PerThreadPct {
		if !strings.Contains(grid, fmt.Sprintf("cpu%d ", i)) {
			t.Fatalf("core %d missing from the grid:\n%s", i, grid)
		}
		if !strings.Contains(grid, fmt.Sprintf("%.0f°C", 40+float64(i))) {
			t.Fatalf("temperature for core %d missing:\n%s", i, grid)
		}
	}
	if strings.Contains(grid, "first ") {
		t.Fatalf("a 40-line budget elided cores:\n%s", grid)
	}
	for i, line := range strings.Split(grid, "\n") {
		if got := lipgloss.Width(line); got > 88 {
			t.Fatalf("grid line %d is %d cells: %q", i, got, line)
		}
	}

	// Package-only platform: the package reading is repeated and named.
	m.cpu.PerThreadTempC = nil
	grid = strings.Join(m.ovCoreGrid(m.cpu, 88, 40), "\n")
	if !strings.Contains(grid, "package temp") {
		t.Fatalf("package fallback is not labelled:\n%s", grid)
	}
	if !strings.Contains(grid, "62°C") {
		t.Fatalf("package temperature missing from the core rows:\n%s", grid)
	}
	if strings.Contains(grid, "cpu3 62°C") {
		t.Fatalf("unexpected grid shape:\n%s", grid)
	}
}

// TestOverviewCoreGridWithoutTemp covers a machine with no CPU temperature at
// all: the rows must stay sans temperature instead of printing a placeholder.
func TestOverviewCoreGridWithoutTemp(t *testing.T) {
	m := tallOverview(t, 92, 66)
	m.cpu.TempC = models.None[float64]()
	m.cpu.PerThreadTempC = nil
	grid := strings.Join(m.ovCoreGrid(m.cpu, 88, 40), "\n")
	if strings.Contains(grid, "°C") || strings.Contains(grid, "—") {
		t.Fatalf("temp placeholder rendered without a sensor:\n%s", grid)
	}
	if !strings.Contains(grid, "cpu0 ") {
		t.Fatalf("core rows missing:\n%s", grid)
	}
}

// cardBlock returns the frame lines of the card titled title (from its top
// border to its bottom border inclusive).
func cardBlock(t *testing.T, frame, title string) []string {
	t.Helper()
	lines := strings.Split(frame, "\n")
	start := -1
	for i, l := range lines {
		if strings.Contains(l, "─ "+title+" ") || strings.Contains(l, "▸ "+title+" ") {
			start = i
			break
		}
	}
	if start < 0 {
		t.Fatalf("card %q not found in frame:\n%s", title, frame)
	}
	var out []string
	for _, l := range lines[start:] {
		out = append(out, l)
		if strings.HasPrefix(l, "╰") || strings.HasPrefix(l, "╰─") {
			break
		}
	}
	return out
}

// TestOverviewMemoryShowsAtLeastSixProcesses pins the memory card's tail
// priority: memory consumers reserve space before the meminfo breakdown (5
// under the default Full preset, and at least 6 when TopProcs is set to 8).
func TestOverviewMemoryShowsAtLeastSixProcesses(t *testing.T) {
	countMemProcs := func(lines []string) int {
		rows := 0
		for _, l := range lines {
			if strings.Contains(l, "worker-") || strings.Contains(l, "gnome-shell") {
				rows++
			}
		}
		return rows
	}

	// Default Full preset caps TopProcs at 5; memory still protects all 5 rows
	// ahead of the meminfo breakdown.
	for _, size := range [][2]int{{92, 66}, {90, 75}, {96, 80}} {
		m := tallOverview(t, size[0], size[1])
		block := cardBlock(t, m.render(), "Memory")
		if rows := countMemProcs(block); rows < 5 {
			t.Fatalf("%dx%d (Full): memory card lists %d processes, want 5:\n%s",
				size[0], size[1], rows, strings.Join(block, "\n"))
		}

		// With TopProcs=8, screens with room must list at least six memory
		// consumers, including under a tight 12-line card budget.
		m.ovCfg.TopProcs = 8
		m.syncTopProcsState()
		block = cardBlock(t, m.render(), "Memory")
		if rows := countMemProcs(block); rows < 6 {
			t.Fatalf("%dx%d (TopProcs=8): memory card lists %d processes, want at least 6:\n%s",
				size[0], size[1], rows, strings.Join(block, "\n"))
		}
		content := m.overviewMem(88, 12)
		if len(content) > 12 {
			t.Fatalf("%dx%d: memory card rendered %d lines for a 12-line budget", size[0], size[1], len(content))
		}
		if rows := countMemProcs(content); rows < 6 {
			t.Fatalf("%dx%d: budget 12 gave %d memory processes, want at least 6:\n%s",
				size[0], size[1], rows, strings.Join(content, "\n"))
		}
	}

	// Too-short cards keep whatever fits and never overflow the budget.
	m := tallOverview(t, 100, 50)
	for _, budget := range []int{6, 8, 10} {
		content := m.overviewMem(88, budget)
		if len(content) > budget {
			t.Fatalf("budget %d produced %d memory lines", budget, len(content))
		}
		if !strings.Contains(strings.Join(content, "\n"), "used") {
			t.Fatalf("budget %d lost the headline used/total row", budget)
		}
	}
}
