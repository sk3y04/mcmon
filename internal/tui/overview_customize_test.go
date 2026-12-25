package tui

import (
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

// TestOverviewCustomizeCardVisibilityAndReorder covers toggling individual
// cards, normalized GPU naming in Cards, and reordering via K/J and Shift+Up/Down.
func TestOverviewCustomizeCardVisibilityAndReorder(t *testing.T) {
	m := overviewOf(t, 120, 45)
	m = press(t, m, "c")
	if !m.ovCustomize {
		t.Fatal("c on Overview did not open Customize overlay")
	}

	out := m.render()
	for _, want := range []string{
		"Customize Overview",
		"[Cards]",
		"Metrics",
		"Layout",
		"GPU 0: NVIDIA GeForce RTX 3090",
		"GPU 1: Intel Arc Pro B60",
		"GPU 2: Intel Arc Pro B60",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("Customize Cards overlay missing %q:\n%s", want, out)
		}
	}

	// Move cursor to GPU 1 (index 3: CPU=0, Mem=1, GPU0=2, GPU1=3) and hide it.
	m = press(t, m, "j")
	m = press(t, m, "j")
	m = press(t, m, "j")
	m = press(t, m, "space")

	vis := m.overviewCards()
	if len(vis) != 4 {
		t.Fatalf("visible cards = %d, want 4 after hiding GPU 1", len(vis))
	}
	for _, c := range vis {
		if c.key == "gpu:0000:43:00.0" {
			t.Fatal("hidden GPU 1 still present in visible overviewCards()")
		}
	}
	if !strings.Contains(m.render(), "[ ] GPU 1: Intel Arc Pro B60") {
		t.Fatalf("hidden GPU 1 not marked [ ] in Cards list:\n%s", m.render())
	}

	// Re-show GPU 1 with enter.
	m = press(t, m, "enter")
	if len(m.overviewCards()) != 5 {
		t.Fatalf("visible cards = %d, want 5 after re-enabling GPU 1", len(m.overviewCards()))
	}

	// Reorder GPU 1 up twice with K and shift+up (index 3 -> 2 -> 1).
	m = press(t, m, "K")
	if m.ovCustIdx != 2 {
		t.Fatalf("cursor after K = %d, want 2", m.ovCustIdx)
	}
	m = press(t, m, "shift+up")
	if m.ovCustIdx != 1 {
		t.Fatalf("cursor after shift+up = %d, want 1", m.ovCustIdx)
	}
	gotOrder := cardKeys(m.overviewCards())
	wantOrder := []string{"cpu", "gpu:0000:43:00.0", "mem", "gpu:0000:01:00.0", "gpu:0000:63:00.0"}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("card order = %v, want %v", gotOrder, wantOrder)
	}

	// Move back down with J and shift+down (index 1 -> 2 -> 3).
	m = press(t, m, "J")
	m = press(t, m, "shift+down")
	if m.ovCustIdx != 3 {
		t.Fatalf("cursor after J + shift+down = %d, want 3", m.ovCustIdx)
	}
	gotOrder = cardKeys(m.overviewCards())
	wantOrder = []string{"cpu", "mem", "gpu:0000:01:00.0", "gpu:0000:43:00.0", "gpu:0000:63:00.0"}
	if strings.Join(gotOrder, ",") != strings.Join(wantOrder, ",") {
		t.Fatalf("card order after moving back = %v, want %v", gotOrder, wantOrder)
	}

	// Boundary moves are safe no-ops.
	m.ovCustIdx = 0
	m = press(t, m, "K")
	if m.ovCustIdx != 0 {
		t.Fatalf("K at top moved cursor to %d", m.ovCustIdx)
	}
	m.ovCustIdx = len(m.allOverviewCards()) - 1
	m = press(t, m, "J")
	if m.ovCustIdx != len(m.allOverviewCards())-1 {
		t.Fatalf("J at bottom moved cursor to %d", m.ovCustIdx)
	}
}

func cardKeys(cards []ovCard) []string {
	out := make([]string, len(cards))
	for i, c := range cards {
		out[i] = c.key
	}
	return out
}

// TestOverviewFocusClampingAndEnterOnVisibleCards checks that hiding the
// active card clamps/reassigns focus cleanly, navigation stays strictly within
// visible cards, and hiding all cards shows the centered fallback safely.
func TestOverviewFocusClampingAndEnterOnVisibleCards(t *testing.T) {
	m := overviewOf(t, 120, 45)
	// Focus GPU 2 (last card, index 4).
	m = press(t, m, "G")
	if m.ovFocusKey() != "gpu:0000:63:00.0" {
		t.Fatalf("focus = %q, want GPU 2", m.ovFocusKey())
	}

	// Hide the focused last card via Customize.
	m = press(t, m, "c")
	for range 4 {
		m = press(t, m, "j")
	}
	m = press(t, m, "space") // hide GPU 2
	m = press(t, m, "esc")
	if m.ovFocus != 3 || m.ovFocusKey() != "gpu:0000:43:00.0" {
		t.Fatalf("focus after hiding last card = (%d, %q), want (3, GPU 1)", m.ovFocus, m.ovFocusKey())
	}

	// Hide Memory (index 1) while focusing Memory; focus reassigns to next visible card (GPU 0).
	m = press(t, m, "g")
	m = press(t, m, "l") // Memory
	if m.ovFocusKey() != "mem" {
		t.Fatalf("focus = %q, want mem", m.ovFocusKey())
	}
	m = press(t, m, "c")
	m.ovCustIdx = 1 // Memory
	m = press(t, m, "space")
	m = press(t, m, "c") // close with c
	if m.ovFocusKey() != "gpu:0000:01:00.0" {
		t.Fatalf("focus after hiding Memory = %q, want GPU 0", m.ovFocusKey())
	}

	// Enter opens the focused visible card's detail view (GPU 0), never a hidden card.
	next, _ := m.handleKeyString("enter")
	detail := next.(Model)
	if detail.overview {
		t.Fatal("enter did not leave overview")
	}
	if got := detail.selKey(); got != "gpu:0000:01:00.0" {
		t.Fatalf("detail selKey = %q, want GPU 0", got)
	}

	// Hide all remaining visible cards and verify centered fallback + safe navigation.
	m = press(t, m, "c")
	for i := range m.allOverviewCards() {
		m.ovCustIdx = i
		if m.allOverviewCards()[i].visible {
			m = press(t, m, "space")
		}
	}
	m = press(t, m, "q") // q closes Customize overlay without quitting app
	if m.ovCustomize {
		t.Fatal("q did not close Customize overlay")
	}
	if len(m.overviewCards()) != 0 {
		t.Fatalf("expected 0 visible cards, got %d", len(m.overviewCards()))
	}

	out := m.render()
	if !strings.Contains(out, emptyOverviewMessage) {
		t.Fatalf("empty overview missing fallback message:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 45 {
		t.Fatalf("empty overview has %d lines, want 45", len(lines))
	}
	for i, l := range lines[1 : len(lines)-1] {
		if w := lipgloss.Width(l); w != 120 {
			t.Fatalf("empty overview line %d width = %d, want 120", i+1, w)
		}
	}
	// Navigation & enter on 0 visible cards must be safe no-ops.
	for _, k := range []string{"h", "j", "k", "l", "g", "G", "pgup", "pgdown", "enter"} {
		m = press(t, m, k)
	}
	if !m.overview {
		t.Fatal("enter on empty overview must not exit overview")
	}
}

// TestOverviewGridReflowAcrossCountsAndColumns tests 0/1/2/3/4/5/6 visible
// cards across Auto/1/2/3 column overrides and verifies exact widths, zero
// placeholder boxes, and h/j/k/l traversal.
func TestOverviewGridReflowAcrossCountsAndColumns(t *testing.T) {
	base := overviewOf(t, 150, 50)
	// Add a 4th GPU so we can exercise up to 6 cards (CPU + Mem + 4 GPUs).
	base.gpus = append(base.gpus, models.GPUSnapshot{
		Static:  models.GPUStatic{ID: "0000:83:00.0", Vendor: models.VendorAMD, Driver: "amdgpu", Name: "Radeon RX 7900 XTX"},
		Dynamic: models.GPUDynamic{UtilizationPct: models.Some(15.0)},
	})
	base.dataGen++
	allKeys := cardKeys(base.detectedOverviewCards()) // 6 cards

	for _, colMode := range []OverviewColumns{ColumnsAuto, ColumnsOne, ColumnsTwo, ColumnsThree} {
		for visCount := 0; visCount <= len(allKeys); visCount++ {
			for _, size := range [][2]int{{60, 20}, {100, 50}, {120, 40}, {150, 50}} {
				m := base
				m.width, m.height = size[0], size[1]
				m.ovCfg = DefaultOverviewConfig(time.Second)
				m.ovCfg.Columns = colMode
				for i, key := range allKeys {
					m.ovCfg.SetCardVisible(key, i < visCount)
				}
				m.clampOverviewFocus()

				out := m.render()
				lines := strings.Split(out, "\n")
				if len(lines) != size[1] {
					t.Fatalf("cols=%s vis=%d %dx%d: %d lines, want %d",
						colMode, visCount, size[0], size[1], len(lines), size[1])
				}
				for i, l := range lines[1 : len(lines)-1] {
					if got := lipgloss.Width(l); got != size[0] {
						t.Fatalf("cols=%s vis=%d %dx%d line %d width=%d want %d: %q",
							colMode, visCount, size[0], size[1], i+1, got, size[0], l)
					}
					if strings.ContainsRune(l, 0x1b) {
						t.Fatalf("cols=%s vis=%d %dx%d line %d leaked SGR under NO_COLOR", colMode, visCount, size[0], size[1], i+1)
					}
				}

				if visCount == 0 {
					if !strings.Contains(out, emptyOverviewMessage) {
						t.Fatalf("cols=%s vis=0 %dx%d missing fallback message", colMode, size[0], size[1])
					}
					continue
				}

				// Verify every visible row has exact card count (no empty placeholder boxes)
				// and the frame renders the exact count of card top borders.
				frame, bounds := m.overviewFrame()
				if len(bounds) != visCount {
					t.Fatalf("cols=%s vis=%d: bounds=%d want %d", colMode, visCount, len(bounds), visCount)
				}
				topCorners := 0
				for _, l := range frame {
					topCorners += strings.Count(l, "╭")
				}
				if topCorners != visCount {
					t.Fatalf("cols=%s vis=%d %dx%d: rendered %d card boxes, want %d",
						colMode, visCount, size[0], size[1], topCorners, visCount)
				}
			}
		}
	}

	// Verify 3-column grid navigation across 5 cards: row0=[0,1,2], row1=[3,4].
	m := overviewOf(t, 150, 50)
	m.ovCfg.Columns = ColumnsThree
	rows := m.overviewRows(len(m.overviewCards()))
	if len(rows) != 2 || len(rows[0]) != 3 || len(rows[1]) != 2 {
		t.Fatalf("3-col 5-card rows = %v, want [[0 1 2] [3 4]]", rows)
	}
	m = press(t, m, "l")
	m = press(t, m, "l")
	if m.ovFocus != 2 {
		t.Fatalf("two l moves in 3-col = %d, want 2", m.ovFocus)
	}
	// Moving down from column 2 into a 2-card row clamps cleanly to index 4 (col 1).
	m = press(t, m, "j")
	if m.ovFocus != 4 {
		t.Fatalf("j from col 2 into 2-card row = %d, want 4", m.ovFocus)
	}
	m = press(t, m, "h")
	if m.ovFocus != 3 {
		t.Fatalf("h on second row = %d, want 3", m.ovFocus)
	}
}

// TestOverviewGranularMetricToggles verifies every shared, CPU, Memory, and GPU
// section toggle plus height/render parity across combinations.
func TestOverviewGranularMetricToggles(t *testing.T) {
	m := tallOverview(t, 120, 60)
	// Give GPU 0 mem clock, enc/dec, and GTT so GPU extra toggle exercises all three.
	m.gpus[0].Dynamic.MemClockMHz = models.Some(9751.0)
	m.gpus[0].Dynamic.MaxMemClockMHz = models.Some(9751.0)
	m.gpus[0].Dynamic.GTTUsed = models.Some(uint64(512 << 20))
	m.gpus[0].Dynamic.GTTTotal = models.Some(uint64(4 << 30))
	// Give GPU 0 ten active processes so TopProcs row caps are observable.
	for pid := uint32(500); pid < 510; pid++ {
		m.gpus[0].Procs[pid] = models.GPUProcessUsage{
			PID: pid, GPUPct: models.Some(float64(20 - (pid - 500))), Valid: true,
		}
	}
	// Populate Zswap on Memory too.
	m.mem.Zswap = 16 << 20
	m.mem.Zswapped = 32 << 20
	m.dataGen++

	// Baseline: all sections visible.
	base := m.render()
	for _, want := range []string{
		"spark", "vram hist", "top processes", "caches", "tuning", "system",
		"per-core", "kernel", "modified", "standby", "dirty", "swap", "zram",
		"sensors", "mem clock", "enc/dec", "gtt",
	} {
		if !strings.Contains(base, want) {
			t.Fatalf("baseline overview missing %q", want)
		}
	}

	// Toggle Sparklines off.
	mm := m
	mm.ovCfg.ShowSpark = false
	out := mm.render()
	if strings.Contains(out, "spark") || strings.Contains(out, "vram hist") {
		t.Fatalf("sparklines still rendered when ShowSpark=false:\n%s", out)
	}

	// Toggle Static metadata off (caches, tuning, system) while kernel stays.
	mm = m
	mm.ovCfg.ShowMeta = false
	out = mm.render()
	for _, gone := range []string{"caches", "tuning", "system"} {
		if strings.Contains(out, gone) {
			t.Fatalf("static metadata %q rendered when ShowMeta=false", gone)
		}
	}
	if !strings.Contains(out, "kernel") {
		t.Fatal("kernel row unexpectedly removed when only ShowMeta=false")
	}

	// Toggle CPU kernel % off.
	mm = m
	mm.ovCfg.ShowKernel = false
	if strings.Contains(mm.render(), "kernel") {
		t.Fatal("kernel row still rendered when ShowKernel=false")
	}

	// CPU per-core: Full -> Compact -> Off.
	fullCPU := m.overviewCPUWithProcs(88, 40, m.cpuProcs())
	mm = m
	mm.ovCfg.PerCore = PerCoreCompact
	compactCPU := mm.overviewCPUWithProcs(88, 40, mm.cpuProcs())
	compactText := strings.Join(compactCPU, "\n")
	if !strings.Contains(compactText, "per-core") || !strings.Contains(compactText, "c31") {
		t.Fatalf("PerCoreCompact missing compact core cells:\n%s", compactText)
	}
	if len(compactCPU) >= len(fullCPU) {
		t.Fatalf("PerCoreCompact (%d lines) should be shorter than PerCoreFull (%d lines)", len(compactCPU), len(fullCPU))
	}
	mm.ovCfg.PerCore = PerCoreOff
	if strings.Contains(strings.Join(mm.overviewCPUWithProcs(88, 40, mm.cpuProcs()), "\n"), "per-core") {
		t.Fatal("PerCoreOff still rendered per-core section")
	}

	// Memory detailed page states off (modified, standby, dirty omitted; free kept).
	mm = m
	mm.ovCfg.ShowMemState = false
	memOut := strings.Join(mm.overviewMem(88, 40), "\n")
	for _, gone := range []string{"modified", "standby", "dirty"} {
		if strings.Contains(memOut, gone) {
			t.Fatalf("memory page state %q still rendered when ShowMemState=false", gone)
		}
	}
	if !strings.Contains(memOut, "free") {
		t.Fatal("free row missing when ShowMemState=false")
	}

	// Memory swap/zram off.
	mm = m
	mm.ovCfg.ShowSwapZram = false
	memOut = strings.Join(mm.overviewMem(88, 40), "\n")
	for _, gone := range []string{"swap", "zram", "zswap"} {
		if strings.Contains(memOut, gone) {
			t.Fatalf("memory row %q still rendered when ShowSwapZram=false", gone)
		}
	}

	// GPU sensors off.
	mm = m
	mm.ovCfg.ShowGPUSens = false
	gpuOut := strings.Join(mm.overviewGPU("0000:01:00.0", 88, 40), "\n")
	if strings.Contains(gpuOut, "sensors") {
		t.Fatalf("GPU sensors still rendered when ShowGPUSens=false:\n%s", gpuOut)
	}

	// GPU extra (enc/dec, mem clock, gtt) off; vram hist stays while ShowSpark=true.
	mm = m
	mm.ovCfg.ShowGPUExtra = false
	gpuOut = strings.Join(mm.overviewGPU("0000:01:00.0", 88, 40), "\n")
	for _, gone := range []string{"mem clock", "enc/dec", "gtt"} {
		if strings.Contains(gpuOut, gone) {
			t.Fatalf("GPU extra %q still rendered when ShowGPUExtra=false:\n%s", gone, gpuOut)
		}
	}
	if !strings.Contains(gpuOut, "vram hist") {
		t.Fatal("vram hist should stay visible when only ShowGPUExtra=false")
	}

	// Top processes count caps (0, 3, 5, 8).
	for _, capN := range []int{0, 3, 5, 8} {
		mm = m
		mm.ovCfg.TopProcs = capN
		mm.syncTopProcsState()
		procs := mm.prepareOverviewProcs()
		if capN == 0 {
			if len(procs.cpu) != 0 || len(procs.mem) != 0 || len(procs.gpu) != 0 {
				t.Fatalf("TopProcs=0 still computed overview procs: %+v", procs)
			}
			continue
		}
		if len(procs.cpu) != capN || len(procs.mem) != capN || len(procs.gpu["0000:01:00.0"]) != capN {
			t.Fatalf("TopProcs=%d produced cpu=%d mem=%d gpu=%d",
				capN, len(procs.cpu), len(procs.mem), len(procs.gpu["0000:01:00.0"]))
		}
	}

	// Height-formula parity across diverse toggle combinations, narrow 3-col widths, and budgets.
	configs := []OverviewConfig{
		DefaultOverviewConfig(time.Second),
		{ShowSpark: false, TopProcs: 0, ShowMeta: false, PerCore: PerCoreOff, ShowKernel: false, ShowMemState: false, ShowSwapZram: false, ShowGPUSens: false, ShowGPUExtra: false},
		{ShowSpark: true, TopProcs: 3, ShowMeta: true, PerCore: PerCoreCompact, ShowKernel: false, ShowMemState: false, ShowSwapZram: true, ShowGPUSens: false, ShowGPUExtra: true},
		{ShowSpark: false, TopProcs: 5, ShowMeta: false, PerCore: PerCoreFull, ShowKernel: true, ShowMemState: true, ShowSwapZram: false, ShowGPUSens: true, ShowGPUExtra: false},
	}
	for ci, cfg := range configs {
		mm = m
		mm.ovCfg = cfg
		mm.syncTopProcsState()
		cards := mm.overviewCards()
		procs := mm.prepareOverviewProcs()
		for _, w := range []int{17, 26, 38, 57, 88, 120} {
			for budget := 4; budget <= 42; budget += 3 {
				for _, c := range cards {
					want := len(mm.overviewContentWithProcs(c, w, budget, procs))
					got := mm.overviewContentHeight(c, w, budget, procs)
					if got != want {
						t.Fatalf("cfg[%d] card=%s w=%d budget=%d: height=%d, rendered=%d",
							ci, c.key, w, budget, got, want)
					}
				}
			}
		}
	}
}

// TestOverviewCustomizeOverlayNavigationResetAndInterval tests section
// switching, item toggling/cycling, live polling interval updates, reset (r),
// close keys (esc/c/q), ctrl+c quit, ? help text, and colored compositing.
func TestOverviewCustomizeOverlayNavigationResetAndInterval(t *testing.T) {
	var intervals []time.Duration
	var procNeed, gpuProcsNeed atomic.Bool
	t.Setenv("NO_COLOR", "1")
	s := synthetic()
	m := New(Options{
		Hostname:       hostname,
		Interval:       time.Second,
		SetInterval:    func(d time.Duration) { intervals = append(intervals, d) },
		ProcNeeded:     &procNeed,
		GPUProcsNeeded: &gpuProcsNeed,
	})
	m.width, m.height = 120, 40
	m.cpu, m.mem, m.disks, m.nets, m.gpus = s.cpu, s.mem, s.disks, s.nets, s.gpus
	m.table, m.svcs = s.table, s.svcs
	m.uptime = s.cpu.UptimeSeconds
	for range 20 {
		m.pushRings("cpu", "mem", "disk", "net", "gpu")
	}

	// c is inert outside Overview.
	m = press(t, m, "c")
	if m.ovCustomize {
		t.Fatal("c opened Customize overlay in Detail mode")
	}

	// Open Overview then Customize overlay.
	m = press(t, m, "o")
	m = press(t, m, "c")
	if !m.ovCustomize || m.ovCustSec != ovSecCards {
		t.Fatalf("Customize state = (%v, sec=%d), want (true, Cards)", m.ovCustomize, m.ovCustSec)
	}

	// Navigate sections with Tab / Shift+Tab / h / l.
	m = press(t, m, "tab")
	if m.ovCustSec != ovSecMetrics {
		t.Fatalf("after tab sec = %d, want Metrics", m.ovCustSec)
	}
	m = press(t, m, "l")
	if m.ovCustSec != ovSecLayout {
		t.Fatalf("after l sec = %d, want Layout", m.ovCustSec)
	}
	m = press(t, m, "tab")
	if m.ovCustSec != ovSecCards {
		t.Fatalf("tab did not wrap to Cards: %d", m.ovCustSec)
	}
	m = press(t, m, "shift+tab")
	if m.ovCustSec != ovSecLayout {
		t.Fatalf("shift+tab did not wrap to Layout: %d", m.ovCustSec)
	}
	m = press(t, m, "h")
	if m.ovCustSec != ovSecMetrics {
		t.Fatalf("h did not move back to Metrics: %d", m.ovCustSec)
	}

	// Metrics: Top processes starts at 5 (Full default); cycle 5 -> 8 -> 0 -> 3 -> 5.
	m = press(t, m, "j") // Top processes rows (idx 1)
	m = press(t, m, "space")
	if m.ovCfg.TopProcs != 8 || !procNeed.Load() || !gpuProcsNeed.Load() {
		t.Fatalf("TopProcs after first press = %d, want 8 with collectors enabled", m.ovCfg.TopProcs)
	}
	m = press(t, m, "space")
	if m.ovCfg.TopProcs != 0 || procNeed.Load() || gpuProcsNeed.Load() {
		t.Fatalf("TopProcs=0 state: top=%d procNeed=%v gpuProcsNeed=%v",
			m.ovCfg.TopProcs, procNeed.Load(), gpuProcsNeed.Load())
	}
	// Cycle 0 -> 3 -> 5 -> 8.
	for _, want := range []int{3, 5, 8} {
		m = press(t, m, "enter")
		if m.ovCfg.TopProcs != want {
			t.Fatalf("TopProcs = %d, want %d", m.ovCfg.TopProcs, want)
		}
		if !procNeed.Load() || !gpuProcsNeed.Load() {
			t.Fatalf("TopProcs=%d must keep collectors enabled", want)
		}
	}
	// Leave TopProcs at 0 and verify switching to Processes tab re-enables ProcNeeded.
	m = press(t, m, "space") // back to 0
	if m.ovCfg.TopProcs != 0 || procNeed.Load() {
		t.Fatalf("expected TopProcs=0 and procNeed=false")
	}
	m = press(t, m, "esc") // close overlay
	m = press(t, m, "3")   // Processes tab
	if !procNeed.Load() {
		t.Fatal("switching to Processes tab must re-enable ProcNeeded")
	}
	m = press(t, m, "1") // back to Overview (TopProcs still 0)
	if procNeed.Load() {
		t.Fatal("returning to Overview with TopProcs=0 should disable ProcNeeded again")
	}

	// Open Customize, switch to Layout, test Layout preset (idx 0), Columns (idx 1), and Interval (idx 2).
	m = press(t, m, "c")
	m = press(t, m, "l") // Metrics
	m = press(t, m, "l") // Layout
	m = press(t, m, "space")
	if m.ovCfg.Preset != PresetClean {
		t.Fatalf("Layout preset cycle = %v, want Clean", m.ovCfg.Preset)
	}
	m = press(t, m, "j") // Grid columns (idx 1)
	for _, wantCol := range []OverviewColumns{ColumnsOne, ColumnsTwo, ColumnsThree, ColumnsAuto} {
		m = press(t, m, "space")
		if m.ovCfg.Columns != wantCol {
			t.Fatalf("Columns = %v, want %v", m.ovCfg.Columns, wantCol)
		}
	}
	m = press(t, m, "space") // leave at ColumnsOne for reset verification

	m = press(t, m, "j") // Refresh interval (idx 2)
	wantIntervals := []time.Duration{2 * time.Second, 5 * time.Second, 500 * time.Millisecond, time.Second}
	for _, want := range wantIntervals {
		m = press(t, m, "space")
		if m.currentInterval() != want {
			t.Fatalf("currentInterval = %v, want %v", m.currentInterval(), want)
		}
		if !strings.Contains(m.View().Content, "· "+want.String()+" ") {
			t.Fatalf("header did not reflect updated interval %v:\n%s", want, strings.Split(m.View().Content, "\n")[0])
		}
	}
	// Move to 500ms, hide CPU card, turn off sparklines, then press r to reset all!
	m = press(t, m, "space") // 2s
	m = press(t, m, "space") // 5s
	m = press(t, m, "space") // 500ms
	m.ovCfg.SetCardVisible("cpu", false)
	m.ovCfg.ShowSpark = false
	m.ovCfg.PerCore = PerCoreOff

	m = press(t, m, "r")
	if !m.ovCfg.IsCardVisible("cpu") || !m.ovCfg.ShowSpark || m.ovCfg.PerCore != PerCoreFull ||
		m.ovCfg.Columns != ColumnsAuto || m.ovCfg.TopProcs != defaultOverviewTopProcs ||
		m.currentInterval() != time.Second || !procNeed.Load() {
		t.Fatalf("r did not reset OverviewConfig cleanly: %+v", m.ovCfg)
	}
	if len(intervals) == 0 || intervals[len(intervals)-1] != time.Second {
		t.Fatalf("SetInterval not called with default 1s on reset: %v", intervals)
	}

	// Live preview geometry on small 60x15 terminal and colored terminal.
	small := m
	small.width, small.height = 60, 15
	small.ovCustSec = ovSecMetrics
	small.ovCustIdx = ovMetricGPUExtra
	smallOut := small.render()
	if lines := strings.Split(smallOut, "\n"); len(lines) != 15 {
		t.Fatalf("60x15 overlay rendered %d lines, want 15", len(lines))
	} else {
		for i, l := range lines[1 : len(lines)-1] {
			if w := lipgloss.Width(l); w != 60 {
				t.Fatalf("60x15 overlay line %d width = %d, want 60: %q", i+1, w, l)
			}
		}
	}

	// Colored terminal overlay compositing keeps exact cell widths.
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	colored := m
	colored.pal = newPalette()
	coloredOut := colored.render()
	for i, l := range strings.Split(coloredOut, "\n")[1:39] {
		if w := lipgloss.Width(l); w != 120 {
			t.Fatalf("colored overlay line %d width = %d, want 120", i+1, w)
		}
	}

	// q closes overlay without quitting; ctrl+c still quits.
	next, cmd := m.handleKeyString("q")
	m = next.(Model)
	if m.ovCustomize || cmd != nil {
		t.Fatalf("q while Customize open: ovCustomize=%v cmd=%v", m.ovCustomize, cmd)
	}
	m = press(t, m, "c")
	_, cmd = m.handleKeyString("ctrl+c")
	if cmd == nil {
		t.Fatal("ctrl+c in Customize overlay must quit")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("ctrl+c returned %T, want tea.QuitMsg", cmd())
	}

	// ? help lists c, v, and e Overview customization keybindings.
	m = press(t, m, "esc")
	m = press(t, m, "?")
	helpOut := m.render()
	for _, want := range []string{"customize overlay / cycle presets", "Overview edit mode", "HJKL / x / p / [/]"} {
		if !strings.Contains(helpOut, want) {
			t.Fatalf("? help missing %q:\n%s", want, helpOut)
		}
	}
}

// TestOverviewTopProcsQuickToggleInterop checks that t restores custom non-zero
// TopProcs counts (e.g. 3) rather than hardcoding 8.
func TestOverviewTopProcsQuickToggleInterop(t *testing.T) {
	m := overviewOf(t, 120, 40)
	m.ovCfg.TopProcs = 3
	m.syncTopProcsState()

	m = press(t, m, "t") // hide
	if m.ovCfg.TopProcs != 0 || !m.hideTopProcs {
		t.Fatalf("after first t: top=%d hide=%v", m.ovCfg.TopProcs, m.hideTopProcs)
	}
	m = press(t, m, "t") // restore
	if m.ovCfg.TopProcs != 3 || m.hideTopProcs {
		t.Fatalf("after second t: top=%d hide=%v, want (3, false)", m.ovCfg.TopProcs, m.hideTopProcs)
	}
}

// TestOverviewCustomOrderSurvivesGPURediscovery verifies hot-unplug/re-rank
// preserves hidden cards and custom order without leaving ghost entries.
func TestOverviewCustomOrderSurvivesGPURediscovery(t *testing.T) {
	m := overviewOf(t, 120, 45)
	m.ovCfg.CardOrder = []string{"gpu:0000:43:00.0", "cpu", "mem", "gpu:0000:01:00.0", "gpu:0000:63:00.0"}
	m.ovCfg.SetCardVisible("gpu:0000:01:00.0", false)
	m = press(t, m, "c")
	m.ovCustIdx = 4 // last item

	// Drop GPU 2 and add a new GPU 3 via GPUMsg.
	newGPUs := []models.GPUSnapshot{
		m.gpus[0],
		m.gpus[1],
		{
			Static:  models.GPUStatic{ID: "0000:99:00.0", Vendor: models.VendorAMD, Driver: "amdgpu", Name: "Radeon RX 7800 XT"},
			Dynamic: models.GPUDynamic{UtilizationPct: models.Some(42.0)},
		},
	}
	next, _ := m.Update(GPUMsg{Snap: newGPUs, At: time.Now()})
	m = next.(Model)

	got := cardKeys(m.overviewCards())
	want := []string{"gpu:0000:43:00.0", "cpu", "mem", "gpu:0000:99:00.0"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("visible cards after rediscovery = %v, want %v", got, want)
	}
	if m.ovCustIdx >= len(m.allOverviewCards()) {
		t.Fatalf("Customize cursor %d out of range (%d)", m.ovCustIdx, len(m.allOverviewCards()))
	}
	// Verify card count stays accurate in output.
	out := m.render()
	if !strings.Contains(out, fmt.Sprintf("GPU 2: %s", gpuDisplayName(newGPUs[2].Static))) {
		t.Fatalf("new GPU missing from Customize Cards list:\n%s", out)
	}
}

// TestOverviewPresetsPreserveCardsAndTransitionToCustom verifies all 4 presets
// (Full, Clean, Compact, Vertical) via v and the Customize overlay, ensuring
// hidden cards and custom order survive preset cycling, manual edits flip the
// state to Custom, and r resets everything.
func TestOverviewPresetsPreserveCardsAndTransitionToCustom(t *testing.T) {
	var procNeed, gpuProcsNeed atomic.Bool
	t.Setenv("NO_COLOR", "1")
	s := synthetic()
	m := New(Options{
		Hostname:       hostname,
		Interval:       time.Second,
		ProcNeeded:     &procNeed,
		GPUProcsNeeded: &gpuProcsNeed,
	})
	m.width, m.height = 120, 45
	m.cpu, m.mem, m.disks, m.nets, m.gpus = s.cpu, s.mem, s.disks, s.nets, s.gpus
	m.table, m.svcs = s.table, s.svcs
	m.uptime = s.cpu.UptimeSeconds
	for range 20 {
		m.pushRings("cpu", "mem", "disk", "net", "gpu")
	}

	m = press(t, m, "o")
	// Default Full state: unmodified header has no preset badge.
	if m.ovCfg.Preset != PresetFull || m.ovCfg.TopProcs != 5 || m.ovCfg.PerCore != PerCoreFull || m.ovCfg.Columns != ColumnsAuto {
		t.Fatalf("default Full config mismatch: %+v", m.ovCfg)
	}
	if m.overviewPresetBadge() != "" {
		t.Fatalf("unmodified default header badge = %q, want empty", m.overviewPresetBadge())
	}

	// Hide GPU 1 and reorder GPU 0 before Memory; state becomes Custom.
	m.ovCfg.CardOrder = []string{"cpu", "gpu:0000:01:00.0", "mem", "gpu:0000:43:00.0", "gpu:0000:63:00.0"}
	m.ovCfg.SetCardVisible("gpu:0000:43:00.0", false)
	m.ovCfg.Preset = PresetCustom
	wantVis := []string{"cpu", "gpu:0000:01:00.0", "mem", "gpu:0000:63:00.0"}

	// Quick-cycle v: Clean -> Compact -> Vertical -> Full, preserving hidden cards & order.
	m = press(t, m, "v")
	if m.ovCfg.Preset != PresetClean || m.ovCfg.TopProcs != 0 || m.ovCfg.ShowMeta || m.ovCfg.ShowMemState ||
		!m.ovCfg.ShowSpark || !m.ovCfg.ShowGPUSens {
		t.Fatalf("Clean preset mismatch: %+v", m.ovCfg)
	}
	if procNeed.Load() || gpuProcsNeed.Load() {
		t.Fatal("Clean preset (TopProcs=0) must disable ProcNeeded/GPUProcsNeeded on Overview")
	}
	if !strings.Contains(m.renderHeader(), "Clean") {
		t.Fatalf("header missing Clean preset indicator: %q", m.renderHeader())
	}
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != strings.Join(wantVis, ",") {
		t.Fatalf("Clean preset altered cards: %v, want %v", got, wantVis)
	}

	m = press(t, m, "v")
	if m.ovCfg.Preset != PresetCompact || m.ovCfg.PerCore != PerCoreCompact || m.ovCfg.TopProcs != 0 ||
		m.ovCfg.ShowMeta || m.ovCfg.ShowGPUExtra || !m.ovCfg.ShowSpark {
		t.Fatalf("Compact preset mismatch: %+v", m.ovCfg)
	}
	if !strings.Contains(m.renderHeader(), "Compact") {
		t.Fatalf("header missing Compact preset indicator: %q", m.renderHeader())
	}
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != strings.Join(wantVis, ",") {
		t.Fatalf("Compact preset altered cards: %v, want %v", got, wantVis)
	}

	m = press(t, m, "v")
	if m.ovCfg.Preset != PresetVertical || m.ovCfg.Columns != ColumnsOne ||
		m.ovCfg.PerCore != PerCoreCompact || m.ovCfg.TopProcs != 3 {
		t.Fatalf("Vertical preset mismatch: %+v", m.ovCfg)
	}
	if !procNeed.Load() || !gpuProcsNeed.Load() {
		t.Fatal("Vertical preset (TopProcs=3) must re-enable ProcNeeded/GPUProcsNeeded")
	}
	if !strings.Contains(m.renderHeader(), "Vertical") {
		t.Fatalf("header missing Vertical preset indicator: %q", m.renderHeader())
	}
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != strings.Join(wantVis, ",") {
		t.Fatalf("Vertical preset altered cards: %v, want %v", got, wantVis)
	}

	// Any manual modification transitions Preset to Custom and updates header.
	m = press(t, m, "c")
	m = press(t, m, "tab")   // Metrics
	m = press(t, m, "space") // toggle Sparklines
	if m.ovCfg.Preset != PresetCustom {
		t.Fatalf("manual metric toggle left preset = %v, want Custom", m.ovCfg.Preset)
	}
	if !strings.Contains(m.renderHeader(), "Custom") {
		t.Fatalf("header missing Custom indicator: %q", m.renderHeader())
	}

	// Next v from Custom advances from Vertical -> Full while keeping hidden cards & order.
	m = press(t, m, "esc")
	m = press(t, m, "v")
	if m.ovCfg.Preset != PresetFull || m.ovCfg.TopProcs != 5 || m.ovCfg.Columns != ColumnsAuto ||
		m.ovCfg.PerCore != PerCoreFull || !m.ovCfg.ShowSpark || !m.ovCfg.ShowMeta ||
		!m.ovCfg.ShowMemState || !m.ovCfg.ShowGPUExtra {
		t.Fatalf("Full preset mismatch: %+v", m.ovCfg)
	}
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != strings.Join(wantVis, ",") {
		t.Fatalf("Full preset altered cards: %v, want %v", got, wantVis)
	}

	// Full reset (r via Customize) resets cards, order, and preset back to clean Full.
	m = press(t, m, "c")
	m = press(t, m, "r")
	if m.ovCfg.Preset != PresetFull || len(m.overviewCards()) != 5 || m.ovCfg.hasCustomCards() {
		t.Fatalf("reset did not restore all cards/defaults: %+v", m.ovCfg)
	}
	if m.overviewPresetBadge() != "" {
		t.Fatalf("reset header badge = %q, want empty", m.overviewPresetBadge())
	}
}

// TestOverviewInPlaceEditModeSwapsAndControls covers e edit mode: visual
// indicators, H/J/K/L swaps across multi-column and 1-column grids (including
// with hidden cards), p/[/]/c/r controls, hiding down to the last visible card,
// and escaping/exiting edit mode.
func TestOverviewInPlaceEditModeSwapsAndControls(t *testing.T) {
	m := overviewOf(t, 120, 45)

	// Enter edit mode with e; verify visual indicator in header, focused card, and footer.
	m = press(t, m, "e")
	if !m.ovEditMode {
		t.Fatal("e did not enter Overview edit mode")
	}
	out := m.render()
	for _, want := range []string{"EDIT", "▸ [EDIT] CPU", "HJKL move", "x hide", "[/] cols"} {
		if !strings.Contains(out, want) {
			t.Fatalf("edit mode frame missing %q:\n%s", want, out)
		}
	}

	// Colored terminal uses distinct accent style (yellow 179) on the edited card border.
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	colored := m
	colored.pal = newPalette()
	if !strings.Contains(colored.render(), "38;5;179") {
		t.Fatal("edit mode colored frame missing accent border colour")
	}
	t.Setenv("NO_COLOR", "1")

	// Multi-column (2-col) swaps: initial [cpu, mem][gpu0, gpu1][gpu2], focus on cpu (0,0).
	m = press(t, m, "L") // swap cpu with mem -> [mem, cpu][gpu0, gpu1][gpu2], focus stays on cpu (idx 1)
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != "mem,cpu,gpu:0000:01:00.0,gpu:0000:43:00.0,gpu:0000:63:00.0" {
		t.Fatalf("after L order = %v", got)
	}
	if m.ovFocus != 1 || m.ovFocusKey() != "cpu" {
		t.Fatalf("focus did not follow swapped card after L: (%d, %q)", m.ovFocus, m.ovFocusKey())
	}
	if m.ovCfg.Preset != PresetCustom {
		t.Fatalf("swap did not transition preset to Custom: %v", m.ovCfg.Preset)
	}

	m = press(t, m, "J") // swap cpu (0,1) with gpu1 (1,1)
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != "mem,gpu:0000:43:00.0,gpu:0000:01:00.0,cpu,gpu:0000:63:00.0" {
		t.Fatalf("after J order = %v", got)
	}
	if m.ovFocus != 3 || m.ovFocusKey() != "cpu" {
		t.Fatalf("focus after J = (%d, %q), want (3, cpu)", m.ovFocus, m.ovFocusKey())
	}

	m = press(t, m, "J") // swap cpu (1,1) into partial final row gpu2 (2,0)
	if got := cardKeys(m.overviewCards()); strings.Join(got, ",") != "mem,gpu:0000:43:00.0,gpu:0000:01:00.0,gpu:0000:63:00.0,cpu" {
		t.Fatalf("after J into partial row order = %v", got)
	}
	if m.ovFocus != 4 || m.ovFocusKey() != "cpu" {
		t.Fatalf("focus after partial-row J = (%d, %q)", m.ovFocus, m.ovFocusKey())
	}

	m = press(t, m, "K") // swap cpu (2,0) up with gpu0 (1,0)
	if m.ovFocus != 2 || m.ovFocusKey() != "cpu" {
		t.Fatalf("focus after K = (%d, %q), want (2, cpu)", m.ovFocus, m.ovFocusKey())
	}
	m = press(t, m, "H") // already col 0 -> safe no-op
	if m.ovFocus != 2 || m.ovFocusKey() != "cpu" {
		t.Fatalf("H at col 0 moved focus to (%d, %q)", m.ovFocus, m.ovFocusKey())
	}

	// Cycle columns with ] and [ in edit mode; verify 1-column vertical swaps with hidden card.
	m = press(t, m, "]") // Auto -> 1
	if m.ovCfg.Columns != ColumnsOne {
		t.Fatalf("] columns = %v, want 1", m.ovCfg.Columns)
	}
	m = press(t, m, "]") // 1 -> 2
	m = press(t, m, "]") // 2 -> 3
	if m.ovCfg.Columns != ColumnsThree {
		t.Fatalf("]]] columns = %v, want 3", m.ovCfg.Columns)
	}
	m = press(t, m, "[") // 3 -> 2
	m = press(t, m, "[") // 2 -> 1
	if m.ovCfg.Columns != ColumnsOne {
		t.Fatalf("[[ columns = %v, want 1", m.ovCfg.Columns)
	}

	// Hide focused card (cpu) with x, then swap remaining cards in 1-column stack.
	m = press(t, m, "x")
	if m.ovCfg.IsCardVisible("cpu") {
		t.Fatal("x in edit mode did not hide focused cpu card")
	}
	if len(m.overviewCards()) != 4 {
		t.Fatalf("visible cards after x = %d, want 4", len(m.overviewCards()))
	}
	beforeKey := m.ovFocusKey()
	m = press(t, m, "K") // move up in 1-column stack skipping hidden cpu cleanly
	if m.ovFocusKey() != beforeKey {
		t.Fatalf("1-col K focus = %q, want %q", m.ovFocusKey(), beforeKey)
	}
	if m.ovCfg.IsCardVisible("cpu") {
		t.Fatal("1-col swap accidentally unhid cpu")
	}
	// H/L in 1-column stack are harmless no-ops.
	orderBefore := strings.Join(cardKeys(m.overviewCards()), ",")
	m = press(t, m, "H")
	m = press(t, m, "L")
	if got := strings.Join(cardKeys(m.overviewCards()), ","); got != orderBefore {
		t.Fatalf("1-col H/L altered order: %s -> %s", orderBefore, got)
	}

	// p in edit mode cycles top processes (5 -> 8 -> 0 -> 3 -> 5) without pausing.
	for _, want := range []int{8, 0, 3, 5} {
		m = press(t, m, "p")
		if m.ovCfg.TopProcs != want || m.paused {
			t.Fatalf("edit mode p: topProcs=%d paused=%v, want (%d, false)", m.ovCfg.TopProcs, m.paused, want)
		}
	}

	// Hide EVERY remaining visible card with x until 0 remain -> centered fallback, safe no-ops.
	for len(m.overviewCards()) > 0 {
		m = press(t, m, "x")
	}
	if len(m.overviewCards()) != 0 {
		t.Fatalf("expected 0 visible cards, got %d", len(m.overviewCards()))
	}
	if !strings.Contains(m.render(), emptyOverviewMessage) {
		t.Fatalf("hiding last card in edit mode missing fallback:\n%s", m.render())
	}
	// Extra x/H/J/K/L on empty grid must not panic.
	for _, k := range []string{"x", "h", "j", "k", "l", "H", "J", "K", "L"} {
		m = press(t, m, k)
	}

	// c from edit mode opens full Customize overlay; esc returns to edit mode; r restores all.
	m = press(t, m, "c")
	if !m.ovCustomize {
		t.Fatal("c in edit mode did not open Customize overlay")
	}
	m = press(t, m, "esc")
	if m.ovCustomize || !m.ovEditMode {
		t.Fatalf("after closing overlay from edit mode: customize=%v edit=%v", m.ovCustomize, m.ovEditMode)
	}
	m = press(t, m, "r")
	if len(m.overviewCards()) != 5 || m.ovCfg.Preset != PresetFull {
		t.Fatalf("r in edit mode did not restore defaults: vis=%d preset=%v", len(m.overviewCards()), m.ovCfg.Preset)
	}

	// Exit edit mode with esc, re-enter with e, exit with e.
	m = press(t, m, "esc")
	if m.ovEditMode {
		t.Fatal("esc did not exit edit mode")
	}
	m = press(t, m, "e")
	if !m.ovEditMode {
		t.Fatal("second e did not re-enter edit mode")
	}
	m = press(t, m, "e")
	if m.ovEditMode {
		t.Fatal("e toggle did not exit edit mode")
	}
}

// TestOverviewEditModeExitsOnTabSwitchAndDoesNotLeak ensures switching tabs
// exits edit mode automatically and edit/preset keys stay scoped to Overview.
func TestOverviewEditModeExitsOnTabSwitchAndDoesNotLeak(t *testing.T) {
	// Switching via 2, 3, 4, tab, shift+tab exits edit mode.
	for _, key := range []string{"2", "3", "4", "tab", "shift+tab"} {
		m := overviewOf(t, 120, 40)
		m = press(t, m, "e")
		if !m.ovEditMode {
			t.Fatalf("failed to enter edit mode before %q", key)
		}
		m = press(t, m, key)
		if m.ovEditMode {
			t.Fatalf("tab switch %q did not exit edit mode", key)
		}
		if m.tab == tabPerformance {
			t.Fatalf("key %q did not switch away from Performance tab", key)
		}
	}

	// e and v must not enter edit mode or cycle Overview presets on other tabs or Detail view.
	m := newTestModel(t, 120, 40) // Performance Detail
	m = press(t, m, "e")
	if m.ovEditMode {
		t.Fatal("e entered edit mode on Performance Detail")
	}
	m = press(t, m, "v")
	if m.ovCfg.Preset != PresetFull || !m.showVirtual {
		t.Fatalf("v on Performance Detail must toggle virtual NICs, not preset: preset=%v showVirtual=%v",
			m.ovCfg.Preset, m.showVirtual)
	}

	// On Processes: e/v do nothing to Overview; x still triggers SIGTERM confirmation.
	m = press(t, m, "3")
	m = press(t, m, "e")
	m = press(t, m, "v")
	if m.ovEditMode || m.ovCfg.Preset != PresetFull {
		t.Fatalf("e/v leaked on Processes tab: edit=%v preset=%v", m.ovEditMode, m.ovCfg.Preset)
	}
	m = press(t, m, "x")
	if m.confirm == nil {
		t.Fatal("x on Processes tab should still open signal confirmation")
	}
	m = press(t, m, "esc")

	// On Services: e still prompts enable-unit confirmation (does not enter edit mode).
	m = press(t, m, "4")
	m = press(t, m, "e")
	if m.ovEditMode {
		t.Fatal("e entered edit mode on Services tab")
	}
	if m.confirm == nil || !strings.Contains(m.confirm.question, "enable") {
		t.Fatalf("e on Services tab lost enable confirmation: %+v", m.confirm)
	}
}
