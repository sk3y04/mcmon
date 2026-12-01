package tui

import (
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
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
