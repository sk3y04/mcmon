package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
)

// TestProcRowKeyCarriesStartTicks pins the reuse-safe row identity: a reused
// PID number is a different row, so selection/expansion cannot hop owners.
func TestProcRowKeyCarriesStartTicks(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabProcesses
	for _, r := range m.procRows() {
		pid, ticks, err := parseProcKey(r.key)
		if err != nil {
			t.Fatalf("row key %q does not parse: %v", r.key, err)
		}
		if p := m.table.Procs[pid]; p == nil || p.StartTicks != ticks {
			t.Fatalf("key %q does not match the process identity", r.key)
		}
	}
	if _, _, err := parseProcKey("10"); err == nil {
		t.Fatal("bare PID key must be rejected")
	}
	if _, err := parsePID("4294967296"); err == nil {
		t.Fatal("2^32 must be rejected, not truncated")
	}
}

// TestKillRefusesReusedPID is the regression test for signalling a bystander:
// when the targeted PID's starttime changes between confirmation and `y`,
// no kill command may be produced.
func TestKillRefusesReusedPID(t *testing.T) {
	m := newTestModel(t, 120, 40)
	var killed []uint32
	m.opts.Actions.Kill = func(pid uint32, sig string, ticks uint64) error {
		killed = append(killed, pid)
		return nil
	}
	m = press(t, m, "3") // Processes
	m.procs.selKey = "10:100"
	m = press(t, m, "x")
	if m.confirm == nil {
		t.Fatal("x did not ask for confirmation")
	}
	// PID 10 exits and its number is reused before the user answers.
	m.table.Procs[10].StartTicks = 999
	next, cmd := m.handleKeyString("y")
	m = next.(Model)
	if cmd != nil {
		t.Fatal("reused PID produced a kill command")
	}
	if len(killed) != 0 {
		t.Fatalf("killed %v despite reuse", killed)
	}
	if !strings.Contains(m.status, "reused") {
		t.Fatalf("status = %q, want a reuse refusal", m.status)
	}
}

// TestKillAppSkipsReusedPrimaries covers the app path: primaries whose
// starttime changed are skipped, and an app with no surviving primary reports
// an error instead of signalling nothing silently.
func TestKillAppSkipsReusedPrimaries(t *testing.T) {
	m := newTestModel(t, 120, 40)
	var killed []uint32
	m.opts.Actions.Kill = func(pid uint32, sig string, ticks uint64) error {
		killed = append(killed, pid)
		return nil
	}
	m = press(t, m, "2") // Apps
	m.apps.selKey = "org.gnome.Shell"
	m = press(t, m, "X")
	if m.confirm == nil {
		t.Fatal("X did not ask for confirmation")
	}
	m.table.Procs[10].StartTicks = 999 // primary reused
	next, cmd := m.handleKeyString("y")
	_ = next.(Model)
	if cmd == nil {
		t.Fatal("confirmed app kill produced no command")
	}
	msg := cmd()
	am, ok := msg.(ActionMsg)
	if !ok || am.Err == nil {
		t.Fatalf("expected a refusal message, got %#v", msg)
	}
	if len(killed) != 0 {
		t.Fatalf("killed %v despite reuse", killed)
	}
}

// TestCycleInProcessGraphTerminates pins the visited guards: a reparenting
// race can produce a parent/child cycle within one snapshot, and neither the
// filter walk nor the descendant walk may loop on it.
func TestCycleInProcessGraphTerminates(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.table.Procs[1].Children = []uint32{10}
	m.table.Procs[10].Children = []uint32{1}
	m.filter = "gnome" // forces the recursive filter walk
	m.procs.flat = true
	_ = m.procRows() // must terminate
	m.procs.flat = false
	_ = m.procRows() // tree walk must terminate too
	_ = m.descendants(1)
	_ = m.descendants(10)
}

// TestServicesSortByUsage is the regression test for the dead sort columns:
// usage arrives merged from the runner, and the sort must order by it.
func TestServicesSortByUsage(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabServices
	m.svc.sortCol = 2 // CPU %
	rows := m.serviceRows()
	if len(rows) == 0 || !strings.Contains(rows[0].cells[0], "app-gnome-shell") {
		t.Fatalf("CPU sort did not put the 5%% unit first: %+v", rows)
	}
	m.svc.sortCol = 3 // memory
	rows = m.serviceRows()
	if len(rows) == 0 || !strings.Contains(rows[0].cells[0], "app-gnome-shell") {
		t.Fatalf("memory sort did not put the 350 MiB unit first: %+v", rows)
	}
}

// TestWarningFooterShownAndExpired pins the footer warning contract: fresh
// collector warnings are visible, stale ones expire instead of lingering.
func TestWarningFooterShownAndExpired(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.addWarnings("gpu", []string{"fresh issue"}, time.Now())
	if !strings.Contains(m.renderFooter(), "fresh issue") {
		t.Fatalf("fresh warning not in footer: %q", m.renderFooter())
	}
	m.warns = nil
	m.addWarnings("gpu", []string{"stale issue"}, time.Now().Add(-warnTTL-time.Second))
	if strings.Contains(m.renderFooter(), "stale issue") {
		t.Fatalf("expired warning still in footer: %q", m.renderFooter())
	}
}

// TestHardErrorSurfaces checks that a collector error (including a contained
// panic) reaches the footer instead of vanishing.
func TestHardErrorSurfaces(t *testing.T) {
	m := newTestModel(t, 120, 40)
	next, _ := m.Update(CPUMsg{Err: errString("collector cpu panicked: boom"), At: time.Now()})
	m = next.(Model)
	if !strings.Contains(m.renderFooter(), "boom") {
		t.Fatalf("hard error not surfaced: %q", m.renderFooter())
	}
}

type errString string

func (e errString) Error() string { return string(e) }

// TestRestrictedDomainNotice covers --only: a tab whose domain was not
// selected says so instead of rendering a silently empty table.
func TestRestrictedDomainNotice(t *testing.T) {
	m := New(Options{Feeds: Feeds{CPU: make(chan collectors.Update[models.CPUSnapshot], 1)}})
	m.width, m.height = 120, 40
	m.tab = tabProcesses
	if !strings.Contains(m.renderProcesses(), "disabled") {
		t.Fatalf("restricted processes tab has no notice: %q", m.renderProcesses())
	}
	m.tab = tabServices
	if !strings.Contains(m.renderServices(), "disabled") {
		t.Fatalf("restricted services tab has no notice: %q", m.renderServices())
	}
	// With no feeds at all (test mode) nothing counts as disabled.
	bare := New(Options{})
	bare.width, bare.height = 120, 40
	if strings.Contains(bare.renderProcesses(), "disabled") {
		t.Fatal("feed-less test model must not report disabled domains")
	}
}
