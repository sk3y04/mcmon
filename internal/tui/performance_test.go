package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

// TestPerformanceLayoutMode pins the breakpoint: the Performance tab stacks
// vertically on narrow or portrait terminals and stays side-by-side otherwise.
func TestPerformanceLayoutMode(t *testing.T) {
	cases := []struct {
		w, h    int
		stacked bool
	}{
		{120, 40, false},
		{110, 40, false},
		{160, 60, false},
		{109, 40, true},
		{100, 60, true},
		{100, 120, true},
		{120, 70, false},
		{80, 24, true},
		{60, 20, true},
	}
	for _, c := range cases {
		m := newTestModel(t, c.w, c.h)
		if got := m.stackedLayout(); got != c.stacked {
			t.Errorf("%dx%d: stacked=%v, want %v", c.w, c.h, got, c.stacked)
		}
	}
}

// TestPerformanceRendersBothPanes checks that both orientations draw two
// bordered panes that fill the terminal without overflow.
func TestPerformanceRendersBothPanes(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {100, 60}, {80, 24}, {101, 49}} {
		m := newTestModel(t, size[0], size[1])
		out := m.render()
		if !strings.Contains(out, "╭") || !strings.Contains(out, "╰") {
			t.Fatalf("%dx%d: no rounded pane borders:\n%s", size[0], size[1], out)
		}
		if !strings.Contains(out, "Devices") {
			t.Fatalf("%dx%d: resource list pane title missing", size[0], size[1])
		}
		if !strings.Contains(out, "CPU  AMD Ryzen 9 7950X") {
			t.Fatalf("%dx%d: inspector title missing", size[0], size[1])
		}
		lines := strings.Split(out, "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines, want %d", size[0], size[1], len(lines), size[1])
		}
		// Body rows are pane rows: they must be exactly the terminal width,
		// otherwise a border rune is misplaced or a line wraps.
		for i := 1; i < size[1]-1; i++ {
			if got := lipgloss.Width(lines[i]); got != size[0] {
				t.Fatalf("%dx%d body line %d width %d, want %d: %q", size[0], size[1], i, got, size[0], lines[i])
			}
		}
	}
}

// TestPerformanceSectionsInsteadOfPrefixes pins the grouped list: section
// headers replace the repeated "Disk "/"Net " row prefixes.
func TestPerformanceSectionsInsteadOfPrefixes(t *testing.T) {
	m := newTestModel(t, 120, 40)
	out := m.render()
	for _, want := range []string{"SYSTEM", "GPUS", "DISKS", "NETWORK"} {
		if !strings.Contains(out, want) {
			t.Fatalf("section %q missing:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Disk nvme0n1") {
		t.Fatalf("old 'Disk ' row prefix is still rendered:\n%s", out)
	}
	if strings.Contains(out, "Net eth0") {
		t.Fatalf("old 'Net ' row prefix is still rendered:\n%s", out)
	}
	if !strings.Contains(out, "nvme0n1") || !strings.Contains(out, "eth0") {
		t.Fatalf("disk/interface rows missing from the list:\n%s", out)
	}
}

// withVirtuals adds container/virtual interfaces plus a primary tunnel.
func withVirtuals(m Model) Model {
	m.nets = append(m.nets,
		models.NetSnapshot{Name: "veth1a2b", Kind: "virtual", RxBps: 100 << 10, TxBps: 50 << 10},
		models.NetSnapshot{Name: "br-8f21", Kind: "bridge", RxBps: 20 << 10},
		models.NetSnapshot{Name: "docker0", Kind: "docker", RxBps: 28 << 10},
		models.NetSnapshot{Name: "tailscale0", Kind: "vpn", RxBps: 5 << 10},
	)
	m.dataGen++ // direct data injection must invalidate the derived caches
	return m
}

// TestVirtualInterfacesCollapsedByDefault covers the collapsed summary row and
// the v / enter toggles that expand it.
func TestVirtualInterfacesCollapsedByDefault(t *testing.T) {
	m := withVirtuals(newTestModel(t, 120, 40))
	out := m.render()
	if !strings.Contains(out, "Virtual / Docker (3)") {
		t.Fatalf("collapsed virtual summary missing:\n%s", out)
	}
	for _, name := range []string{"veth1a2b", "br-8f21", "docker0"} {
		if strings.Contains(out, name) {
			t.Fatalf("virtual interface %q rendered while collapsed:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "tailscale0") {
		t.Fatalf("primary tunnel interface hidden while virtuals collapsed:\n%s", out)
	}

	m = press(t, m, "v")
	out = m.render()
	for _, name := range []string{"veth1a2b", "br-8f21", "docker0"} {
		if !strings.Contains(out, name) {
			t.Fatalf("v did not expand %q:\n%s", name, out)
		}
	}
	if !strings.Contains(out, "▾ Virtual / Docker (3)") {
		t.Fatalf("expanded summary marker missing:\n%s", out)
	}

	m = press(t, m, "v")
	out = m.render()
	if strings.Contains(out, "veth1a2b") {
		t.Fatalf("v did not collapse virtuals again:\n%s", out)
	}

	// Enter (or space) on the performance tab toggles the same group.
	m = press(t, m, "enter")
	if !strings.Contains(m.render(), "veth1a2b") {
		t.Fatal("enter did not expand the virtual group")
	}
	m = press(t, m, "space")
	if strings.Contains(m.render(), "veth1a2b") {
		t.Fatal("space did not collapse the virtual group")
	}
}

// TestIdleFilterToggle covers the i keybind: idle disks/NICs are hidden and
// restored.
func TestIdleFilterToggle(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.disks = append(m.disks, models.DiskSnapshot{ID: "sdz", Kind: "hdd"})
	m.nets = append(m.nets, models.NetSnapshot{Name: "eth9", Kind: "wired"})
	m.dataGen++
	out := m.render()
	for _, want := range []string{"sdz", "eth9"} {
		if !strings.Contains(out, want) {
			t.Fatalf("idle device %q missing with the filter off:\n%s", want, out)
		}
	}
	m = press(t, m, "i")
	out = m.render()
	for _, gone := range []string{"sdz", "eth9"} {
		if strings.Contains(out, gone) {
			t.Fatalf("idle device %q still rendered with the filter on:\n%s", gone, out)
		}
	}
	m = press(t, m, "i")
	if !strings.Contains(m.render(), "sdz") {
		t.Fatal("i did not restore idle devices")
	}
}

// TestGPUDetailOmitsUnavailableFields pins the dynamic omission: an NVIDIA
// card without GTT support and a card without sensors must not render empty
// rows for fields it does not have.
func TestGPUDetailOmitsUnavailableFields(t *testing.T) {
	m := newTestModel(t, 120, 40)

	nv := strings.Join(m.gpuDetail(90, 24, "0000:01:00.0"), "\n")
	if strings.Contains(nv, "gtt") {
		t.Fatalf("NVIDIA detail renders GTT rows it does not support:\n%s", nv)
	}
	if strings.Contains(nv, "fan") {
		t.Fatalf("NVIDIA detail renders a fan row without a fan reading:\n%s", nv)
	}
	for _, want := range []string{"util", "vram", "clock", "temp", "pcie"} {
		if !strings.Contains(nv, want) {
			t.Fatalf("NVIDIA detail missing %q:\n%s", want, nv)
		}
	}

	bare := strings.Join(m.gpuDetail(90, 24, "0000:63:00.0"), "\n")
	for _, gone := range []string{"gtt", "vram", "clock", "temp", "power", "fan", "pcie"} {
		if strings.Contains(bare, gone) {
			t.Fatalf("sensorless GPU detail renders %q:\n%s", gone, bare)
		}
	}
	if !strings.Contains(bare, "util") {
		t.Fatalf("sensorless GPU detail lost the util row:\n%s", bare)
	}
}

// TestGPUDetailTwoColumnGrid checks the wide inspector spends its width on two
// metric columns instead of one.
func TestGPUDetailTwoColumnGrid(t *testing.T) {
	m := newTestModel(t, 120, 40)
	lines := m.gpuDetail(90, 24, "0000:01:00.0")
	for _, l := range lines {
		if strings.Contains(l, "util") && strings.Contains(l, "clock") {
			return
		}
	}
	t.Fatalf("no util|clock grid row in:\n%s", strings.Join(lines, "\n"))
}

// TestGPUDetailTopProcessesShowNames pins the wider process table: name, PID,
// GPU % and VRAM all appear now that the inspector has the full width.
func TestGPUDetailTopProcessesShowNames(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.table.Procs[7] = &models.Process{PID: 7, Name: "python3"}
	text := strings.Join(m.gpuDetail(90, 30, "0000:01:00.0"), "\n")
	for _, want := range []string{"PID", "GPU %", "VRAM", "python3"} {
		if !strings.Contains(text, want) {
			t.Fatalf("top-process table missing %q:\n%s", want, text)
		}
	}
}

// TestSemanticLoadClasses pins the severity thresholds used by the colours.
func TestSemanticLoadClasses(t *testing.T) {
	p := newPalette()
	cases := []struct {
		v    float64
		want string
	}{
		{-1, "idle"}, {0, "idle"}, {0.1, "low"}, {49.9, "low"},
		{50, "busy"}, {80, "busy"}, {80.1, "hot"}, {100, "hot"},
	}
	for _, c := range cases {
		if got := p.loadClass(c.v); got != c.want {
			t.Errorf("loadClass(%v) = %q, want %q", c.v, got, c.want)
		}
	}
}

// TestResizeKeepsLayoutAndSelection checks the viewport math after a resize in
// both directions: the new size is fully used and the cursor stays valid.
func TestResizeKeepsLayoutAndSelection(t *testing.T) {
	m := newTestModel(t, 120, 40)
	next, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 60})
	m = next.(Model)
	if !m.stackedLayout() {
		t.Fatal("resize to portrait did not switch to the stacked layout")
	}
	out := m.render()
	lines := strings.Split(out, "\n")
	if len(lines) != 60 {
		t.Fatalf("after resize: %d lines, want 60", len(lines))
	}
	for i, l := range lines {
		if lipgloss.Width(l) > 100 {
			t.Fatalf("after resize line %d width %d: %q", i, lipgloss.Width(l), l)
		}
	}
	if m.devSel >= len(m.devices()) {
		t.Fatalf("selection index %d out of range after resize", m.devSel)
	}

	next, _ = m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	m = next.(Model)
	if m.stackedLayout() {
		t.Fatal("resize back to landscape did not restore side-by-side")
	}
	if n := len(strings.Split(m.render(), "\n")); n != 40 {
		t.Fatalf("after resize back: %d lines, want 40", n)
	}
}

// TestPerformanceListScrollsToSelection covers the scrollable resource list:
// with more devices than the pane can show, G must bring the last row (and its
// cursor marker) into view without overflowing the terminal.
func TestPerformanceListScrollsToSelection(t *testing.T) {
	m := newTestModel(t, 100, 24) // stacked: the list pane is short
	for i := range 40 {
		m.disks = append(m.disks, models.DiskSnapshot{
			ID: fmt.Sprintf("sd%c", 'a'+i), Kind: "hdd", BusyPct: 5,
		})
	}
	m.dataGen++
	m = press(t, m, "G")
	out := m.render()
	if !strings.Contains(out, "> eth0") {
		t.Fatalf("last device is not visible with its cursor after G:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 24 {
		t.Fatalf("%d lines, want 24", len(lines))
	}
	for i, l := range lines {
		if lipgloss.Width(l) > 100 {
			t.Fatalf("line %d width %d overflows: %q", i, lipgloss.Width(l), l)
		}
	}
}

// TestAccentPaletteModes pins the colour escape hatches: accents default to
// xterm 256-colour indexes (so a grey ANSI palette cannot erase them), and
// MCMON_COLOR=theme restores the theme-adaptive ANSI 0-15 accents.
func TestAccentPaletteModes(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("MCMON_COLOR", "")
	p := newPalette()
	if got := p.red.Render("x"); !strings.Contains(got, "38;5;167") {
		t.Fatalf("default red accent = %q, want the muted 256-colour index 167", got)
	}
	t.Setenv("MCMON_COLOR", "theme")
	p = newPalette()
	if got := p.red.Render("x"); !strings.Contains(got, "\x1b[31m") {
		t.Fatalf("theme red accent = %q, want ANSI SGR 31", got)
	}
}

func TestZeroBasedGPUNavigationAndSelectionConsistency(t *testing.T) {
	m := newTestModel(t, 120, 40)
	// Walk from CPU (0) -> Memory (1) -> GPU 0 (2) -> GPU 1 (3) -> GPU 2 (4).
	m = press(t, m, "j")
	m = press(t, m, "j")
	if got := m.inspectorTitle(); !strings.HasPrefix(got, "GPU 0  NVIDIA GeForce RTX 3090") {
		t.Fatalf("inspector title for GPU 0 = %q", got)
	}
	m = press(t, m, "l")
	if got := m.inspectorTitle(); !strings.HasPrefix(got, "GPU 1  Intel Arc Pro B60  xe  0000:43:00.0") {
		t.Fatalf("inspector title for GPU 1 = %q", got)
	}
	// Toggling Overview lands focus on GPU 1's card; pressing enter returns to GPU 1.
	m = press(t, m, "o")
	if got := m.overviewCards()[m.ovFocus].title; got != "GPU 1: Intel Arc Pro B60" {
		t.Fatalf("overview focused card = %q, want GPU 1", got)
	}
	// If GPUs reorder on update, selection and focus follow the physical GPU by PCI ID.
	reordered := []models.GPUSnapshot{m.gpus[1], m.gpus[0], m.gpus[2]}
	next, _ := m.Update(GPUMsg{Snap: reordered})
	m = next.(Model)
	if got := m.overviewCards()[m.ovFocus].key; got != "gpu:0000:43:00.0" {
		t.Fatalf("overview focus lost physical GPU after reorder: %q", got)
	}
	if got := m.overviewCards()[m.ovFocus].title; got != "GPU 0: Intel Arc Pro B60" {
		t.Fatalf("overview title after reorder = %q, want GPU 0", got)
	}
	next, _ = m.handleKeyString("enter")
	m = next.(Model)
	if got := m.selKey(); got != "gpu:0000:43:00.0" {
		t.Fatalf("detail selection after enter = %q, want gpu:0000:43:00.0", got)
	}
	if got := m.inspectorTitle(); !strings.HasPrefix(got, "GPU 0  Intel Arc Pro B60  xe  0000:43:00.0") {
		t.Fatalf("detail inspector title after reorder = %q", got)
	}
	// Raw device name remains available in detailed inspection when normalized differs.
	detail := strings.Join(m.gpuDetail(90, 24, "0000:43:00.0"), "\n")
	if !strings.Contains(detail, "Battlemage G21 [Arc Pro B60]") {
		t.Fatalf("raw device name missing from gpuDetail:\n%s", detail)
	}
}

func TestNormalizedGPUHeadersAndNarrowTruncation(t *testing.T) {
	m := newTestModel(t, 60, 24)
	m.gpus = []models.GPUSnapshot{
		{
			Static: models.GPUStatic{
				ID: "0000:01:00.0", Vendor: models.VendorAMD, Driver: "amdgpu",
				VendorID: 0x1002, DeviceID: 0x743f,
				Name: "Navi 24 [Radeon RX 6400/6500 XT/6500M]",
			},
			Dynamic: models.GPUDynamic{UtilizationPct: models.Some(15.0)},
		},
		{
			Static: models.GPUStatic{
				ID: "0000:00:02.0", Vendor: models.VendorIntel, Driver: "i915",
				VendorID: 0x8086, DeviceID: 0x0412, Integrated: true,
				Name: "Xeon E3-1200 v3/4th Gen Core Processor Integrated Graphics Controller",
			},
			Dynamic: models.GPUDynamic{UtilizationPct: models.Some(0.0)},
		},
	}
	m.dataGen++

	cards := m.overviewCards()
	if cards[2].title != "GPU 0: AMD Radeon RX 6400/6500 XT/6500M" {
		t.Fatalf("card 0 title = %q", cards[2].title)
	}
	if cards[3].title != "GPU 1: Intel HD Graphics 4600" {
		t.Fatalf("card 1 title = %q", cards[3].title)
	}

	// Render in Overview at both minimum narrow (60x24) and narrow landscape (110x40)
	// to verify titles truncate gracefully without breaking border widths.
	for _, size := range [][2]int{{60, 24}, {110, 40}} {
		m.width, m.height = size[0], size[1]
		m.overview = true
		out := m.render()
		lines := strings.Split(out, "\n")
		if len(lines) != size[1] {
			t.Fatalf("%dx%d: %d lines, want %d", size[0], size[1], len(lines), size[1])
		}
		for i, l := range lines[1 : len(lines)-1] {
			if got := lipgloss.Width(l); got != size[0] {
				t.Fatalf("%dx%d line %d width = %d, want %d: %q", size[0], size[1], i+1, got, size[0], l)
			}
		}
	}
}

// TestPerformanceDetailSparkLeftGPULabelsAndWideRates pins the polish fixes on
// the Performance Detail view: left-aligned inspector sparklines, progressive
// GPU labels without chopped model/PCI suffixes, and 12-char ANSI-styled rates.
func TestPerformanceDetailSparkLeftGPULabelsAndWideRates(t *testing.T) {
	m := newTestModel(t, 120, 40)
	// Inspector sparkline starts immediately after the 14-cell label column
	// even on a wide pane with only 5 samples.
	m.rings["cpu"] = NewRing(120)
	for range 5 {
		m.rings["cpu"].Push(25)
	}
	cpuLines := m.cpuDetail(100, 40)
	foundSpark := false
	for _, l := range cpuLines {
		if strings.HasPrefix(l, "spark") {
			foundSpark = true
			if !strings.HasPrefix(l, "spark         ▃▃▃▃▃") {
				t.Fatalf("inspector sparkline not left-aligned: %q", l)
			}
		}
	}
	if !foundSpark {
		t.Fatal("spark row missing from cpuDetail")
	}

	// Device list GPU labels keep full model name on landscape (120x40) without
	// chopping "RTX 3090" or "xe" into ellipses.
	out := m.render()
	if !strings.Contains(out, "GPU 0  NVIDIA GeForce RTX 3090 ") {
		t.Fatalf("landscape Devices truncated GPU 0 model name:\n%s", out)
	}
	if strings.Contains(out, "RTX 309…") || strings.Contains(out, "xe …") {
		t.Fatalf("landscape Devices still truncates GPU label suffixes:\n%s", out)
	}

	// 12-char ANSI-styled rate (e.g. "1000.5 KiB/s") renders intact without
	// corrupting ANSI escape codes into "1…".
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	colored := newTestModel(t, 92, 45)
	colored.pal = newPalette()
	colored.zpools = []models.ZFSPool{{Name: "tank", Layout: "raidz2", State: "ONLINE", Members: []string{"nvme0n1"}}}
	colored.disks[0].ReadBps = 1000.5 * 1024
	colored.disks[0].WriteBps = 0
	colored.dataGen++
	rendered := colored.render()
	if !strings.Contains(rendered, "1000.5 KiB/s") {
		t.Fatalf("12-char colored ZFS rate truncated/corrupted:\n%s", rendered)
	}
	if got := PadLeft(colored.pal.cyan.Render("1000.5 KiB/s"), 8); !strings.Contains(got, "1000.5") {
		t.Fatalf("ANSI-aware PadLeft corrupted escape sequence: %q", got)
	}
}
