package tui

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

// TestProcRowsCachedPerGeneration pins the row cache: identical state returns
// the identical list; sort, filter, expansion and data changes invalidate it.
func TestProcRowsCachedPerGeneration(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabProcesses
	r1 := m.procRows()
	r2 := m.procRows()
	if len(r1) == 0 || &r1[0] != &r2[0] {
		t.Fatal("rows rebuilt without any invalidation")
	}
	m.procs.sortCol = 2
	r3 := m.procRows()
	if &r3[0] == &r1[0] {
		t.Fatal("sort change did not invalidate the row cache")
	}
	m.filter = "foot"
	r4 := m.procRows()
	if len(r4) >= len(r3) {
		t.Fatalf("filter did not invalidate/narrow: %d -> %d", len(r3), len(r4))
	}
	m.filter = ""
	m.procGen++ // a new process data message
	r5 := m.procRows()
	if &r5[0] == &r4[0] {
		t.Fatal("data generation did not invalidate the row cache")
	}
}

// TestAppRowsExpandInvalidates checks the expansion-version invalidation.
func TestAppRowsExpandInvalidates(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabApps
	r1 := m.appRows()
	r2 := m.appRows()
	if len(r1) == 0 || &r1[0] != &r2[0] {
		t.Fatal("app rows rebuilt without any invalidation")
	}
	m.apps.expanded["org.gnome.Shell"] = true
	m.expandedVer++
	r3 := m.appRows()
	if len(r3) <= len(r1) {
		t.Fatalf("expansion did not add child rows: %d -> %d", len(r1), len(r3))
	}
}

// TestSvcRowsCacheAndData checks the services cache invalidates on new data.
func TestSvcRowsCacheAndData(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabServices
	r1 := m.serviceRows()
	r2 := m.serviceRows()
	if len(r1) == 0 || &r1[0] != &r2[0] {
		t.Fatal("service rows rebuilt without any invalidation")
	}
	m.svcs = append(m.svcs, models.Service{ID: 99, Name: "new.service", ActiveState: "active", LoadState: "loaded"})
	m.svcGen++
	r3 := m.serviceRows()
	if len(r3) != len(r1)+1 {
		t.Fatalf("new service not picked up: %d -> %d", len(r1), len(r3))
	}
}

// TestRowCacheSurvivesMessageFlow exercises the real path: a ProcMsg builds
// the list once (clampSelection), and the render pass reuses it. A message
// from another domain must NOT invalidate the process rows.
func TestRowCacheSurvivesMessageFlow(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabProcesses
	next, _ := m.Update(ProcMsg{Snap: m.table, At: time.Now()})
	m = next.(Model)
	r1 := m.procRows()
	r2 := m.procRows()
	if len(r1) == 0 || &r1[0] != &r2[0] {
		t.Fatal("render pass rebuilt the list clampSelection already built")
	}
	// A CPU message advances dataGen but must leave the process rows cached.
	next, _ = m.Update(CPUMsg{Snap: m.cpu, At: time.Now()})
	m = next.(Model)
	r3 := m.procRows()
	if &r3[0] != &r1[0] {
		t.Fatal("an unrelated domain message invalidated the process rows")
	}
}

func TestOverviewTopProcsToggleAndVisibility(t *testing.T) {
	var procVis, gpuVis, procNeed, appsVis, gpuProcsNeed atomic.Bool
	t.Setenv("NO_COLOR", "1")
	s := synthetic()
	m := New(Options{
		Hostname:       hostname,
		Interval:       time.Second,
		ProcVisible:    &procVis,
		GPUVisible:     &gpuVis,
		ProcNeeded:     &procNeed,
		AppsVisible:    &appsVis,
		GPUProcsNeeded: &gpuProcsNeed,
	})
	m.width, m.height = 120, 50
	m.cpu, m.mem, m.disks, m.nets, m.gpus = s.cpu, s.mem, s.disks, s.nets, s.gpus
	m.table, m.svcs = s.table, s.svcs
	m.uptime = s.cpu.UptimeSeconds

	// Initial Performance Detail: processes needed (top procs), Apps hidden.
	if !procNeed.Load() || appsVis.Load() || !gpuProcsNeed.Load() {
		t.Fatalf("initial flags procNeed=%v appsVis=%v gpuProcsNeed=%v",
			procNeed.Load(), appsVis.Load(), gpuProcsNeed.Load())
	}

	// Open Overview: top processes enabled by default.
	m = press(t, m, "o")
	if !strings.Contains(m.render(), "top processes") {
		t.Fatal("overview must show top processes by default")
	}
	if !procNeed.Load() || !gpuProcsNeed.Load() {
		t.Fatalf("overview with top procs on: procNeed=%v gpuProcsNeed=%v", procNeed.Load(), gpuProcsNeed.Load())
	}

	// Press t on Overview: hide top processes and let collectors skip process/fdinfo work.
	m = press(t, m, "t")
	if !m.hideTopProcs {
		t.Fatal("t on Overview did not disable top processes")
	}
	if strings.Contains(m.render(), "top processes") {
		t.Fatal("top processes still rendered after t on Overview")
	}
	if procNeed.Load() || gpuProcsNeed.Load() {
		t.Fatalf("overview with top procs off: procNeed=%v gpuProcsNeed=%v, want both false",
			procNeed.Load(), gpuProcsNeed.Load())
	}
	if !gpuVis.Load() {
		t.Fatal("GPUVisible must stay true on Overview for GPU utilisation")
	}

	// Press t again: re-enable top processes.
	m = press(t, m, "t")
	if m.hideTopProcs || !procNeed.Load() || !gpuProcsNeed.Load() {
		t.Fatalf("re-enabling top procs failed: hide=%v procNeed=%v gpuProcsNeed=%v",
			m.hideTopProcs, procNeed.Load(), gpuProcsNeed.Load())
	}
	if !strings.Contains(m.render(), "top processes") {
		t.Fatal("top processes did not reappear after second t")
	}

	// Apps tab sets AppsVisible true; Processes tab clears it.
	m = press(t, m, "2")
	if !appsVis.Load() || !procVis.Load() || !procNeed.Load() {
		t.Fatalf("Apps tab flags apps=%v proc=%v need=%v", appsVis.Load(), procVis.Load(), procNeed.Load())
	}
	m = press(t, m, "3")
	if appsVis.Load() || !procVis.Load() || !procNeed.Load() {
		t.Fatalf("Processes tab flags apps=%v proc=%v need=%v", appsVis.Load(), procVis.Load(), procNeed.Load())
	}

	// Pausing clears needed/apps/gpu-procs flags; resuming restores them.
	m = press(t, m, "p")
	if procNeed.Load() || appsVis.Load() || gpuProcsNeed.Load() {
		t.Fatalf("paused flags procNeed=%v appsVis=%v gpuProcsNeed=%v",
			procNeed.Load(), appsVis.Load(), gpuProcsNeed.Load())
	}
	m = press(t, m, "p")
	if !procNeed.Load() || !gpuProcsNeed.Load() {
		t.Fatalf("resumed flags procNeed=%v gpuProcsNeed=%v", procNeed.Load(), gpuProcsNeed.Load())
	}
}

func TestOverviewContentHeightMatchesRendered(t *testing.T) {
	for _, hide := range []bool{false, true} {
		m := overviewOf(t, 120, 50)
		m.hideTopProcs = hide
		cards := m.overviewCards()
		procs := m.prepareOverviewProcs()
		for _, w := range []int{36, 56, 88, 120} {
			for budget := 6; budget <= 45; budget++ {
				for _, c := range cards {
					want := len(m.overviewContentWithProcs(c, w, budget, procs))
					got := m.overviewContentHeight(c, w, budget, procs)
					if got != want {
						t.Fatalf("hide=%v card=%s w=%d budget=%d: height=%d, rendered=%d",
							hide, c.key, w, budget, got, want)
					}
				}
			}
		}
	}
}

func TestViewCachePausedAndOffTab(t *testing.T) {
	m := newTestModel(t, 120, 40)
	// Prime View cache.
	v1 := m.View().Content
	if !m.cache.frameValid || m.cache.frame != v1 {
		t.Fatal("View did not populate frame cache")
	}

	// Pause: incoming CPU telemetry must hit the exact cached frame string.
	m = press(t, m, "p")
	pausedFrame := m.View().Content
	snap := m.cpu
	snap.UtilizationPct = 99.0
	snap.UptimeSeconds += 3600
	next, _ := m.Update(CPUMsg{Snap: snap, At: time.Now()})
	m = next.(Model)
	if got := m.View().Content; got != pausedFrame {
		t.Fatal("paused View output changed after ignored CPUMsg")
	}
	m = press(t, m, "p") // resume

	// On Processes tab: CPU update within the same uptime minute must reuse the cached frame.
	m = press(t, m, "3")
	procFrame := m.View().Content
	keyBefore := m.cache.frameKey
	snap = m.cpu
	snap.UtilizationPct = 87.5
	next, _ = m.Update(CPUMsg{Snap: snap, At: time.Now()})
	m = next.(Model)
	got := m.View().Content
	if got != procFrame || m.cache.frameKey != keyBefore {
		t.Fatal("unrelated CPUMsg invalidated Processes frame cache")
	}

	// Uptime rolling over a minute must invalidate the header cache.
	snap.UptimeSeconds += 60
	next, _ = m.Update(CPUMsg{Snap: snap, At: time.Now()})
	m = next.(Model)
	if got2 := m.View().Content; got2 == procFrame {
		t.Fatal("uptime minute rollover did not invalidate frame cache")
	}
}

func TestOverviewFrameCachePersistsAcrossView(t *testing.T) {
	m := overviewOf(t, 120, 30)
	_ = m.View()
	lines1 := m.cache.ovFrameLines
	if len(lines1) == 0 {
		t.Fatal("View did not populate overview frame cache")
	}
	next, _ := m.Update(tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelDown})
	m = next.(Model)
	_ = m.View()
	lines2 := m.cache.ovFrameLines
	if len(lines2) == 0 || &lines1[0] != &lines2[0] {
		t.Fatal("wheel scroll rebuilt overview frame instead of reusing cached slice")
	}
}
