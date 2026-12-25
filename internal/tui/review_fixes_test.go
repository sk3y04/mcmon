package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors"
	"github.com/sk3y04/mcmon/internal/models"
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
	m.opts.Actions.Kill = func(pid uint32, _ string, _ uint64) error {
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
	m.opts.Actions.Kill = func(pid uint32, _ string, _ uint64) error {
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
	m.addWarnings("process", []string{"process: already prefixed"}, time.Now())
	if got := m.latestWarn(); got != "process: already prefixed" {
		t.Fatalf("latestWarn doubled domain prefix: %q", got)
	}
	for _, routine := range []struct {
		domain, msg string
	}{
		{"process", "process: 2 pids vanished between readdir and read"},
		{"process", "process: disk io unreadable (EACCES) for 465 pids; their disk_bps is 0"},
		{"cpu", "cpu: RAPL energy_uj unreadable (needs root/CAP_SYS_ADMIN); power_w is null"},
		{"gpu", "drmfd: 400 pids unreadable (EACCES) on fd/"},
		{"gpu", "0000:43:00.0: xe PMU busy counter needs CAP_PERFMON (perf_event_open: permission denied); utilisation falls back to the per-process sum"},
	} {
		m.warns = nil
		m.addWarnings(routine.domain, []string{routine.msg}, time.Now())
		if got := m.latestWarn(); got != "" {
			t.Fatalf("routine %s notice should not hijack footer: %q", routine.domain, got)
		}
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

func TestPauseFreezesDisplayUpdates(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "p")
	if !m.paused {
		t.Fatal("p must pause updates")
	}
	if !strings.Contains(m.renderHeader(), "PAUSED") {
		t.Fatalf("header missing PAUSED badge: %q", m.renderHeader())
	}
	cpu := m.cpu
	cpu.UtilizationPct = 99.0
	next, _ := m.Update(CPUMsg{Snap: cpu, At: time.Now()})
	m = next.(Model)
	if m.cpu.UtilizationPct != 37.5 {
		t.Fatalf("paused model applied CPU update: %v", m.cpu.UtilizationPct)
	}
	m = press(t, m, "p")
	if m.paused {
		t.Fatal("second p must resume updates")
	}
	next, _ = m.Update(CPUMsg{Snap: cpu, At: time.Now()})
	m = next.(Model)
	if m.cpu.UtilizationPct != 99.0 {
		t.Fatalf("resumed model ignored CPU update: %v", m.cpu.UtilizationPct)
	}
}

func TestFilterSupportsSpaceCtrlUAndCtrlW(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "2") // Apps tab (has "GNOME Shell")
	m = press(t, m, "/")
	for _, k := range []string{"g", "n", "o", "m", "e", "space", "s", "h"} {
		m = press(t, m, k)
	}
	if m.filter != "gnome sh" {
		t.Fatalf("filter = %q, want %q", m.filter, "gnome sh")
	}
	if got := len(m.appRows()); got != 1 {
		t.Fatalf("space filter matched %d rows, want 1", got)
	}
	m = press(t, m, "ctrl+w")
	if m.filter != "gnome " {
		t.Fatalf("after ctrl+w filter = %q, want %q", m.filter, "gnome ")
	}
	m = press(t, m, "ctrl+u")
	if m.filter != "" {
		t.Fatalf("after ctrl+u filter = %q, want empty", m.filter)
	}
}

func TestHelpOverlayOpensAndCloses(t *testing.T) {
	m := newTestModel(t, 100, 35)
	m = press(t, m, "?")
	if !m.showHelp {
		t.Fatal("? must open help overlay")
	}
	out := m.render()
	for _, want := range []string{"Keybindings", "Navigation", "Performance", "Apps & Processes", "Services", "pause"} {
		if !strings.Contains(out, want) {
			t.Fatalf("help overlay missing %q:\n%s", want, out)
		}
	}
	m = press(t, m, "esc")
	if m.showHelp {
		t.Fatal("esc must close help overlay")
	}
}

func TestAppsExpandedChildEnterAndSignal(t *testing.T) {
	var got []string
	m := newTestModel(t, 120, 40)
	m.opts.Actions.Kill = func(pid uint32, sig string, _ uint64) error {
		got = append(got, fmt.Sprintf("%d:%s", pid, sig))
		return nil
	}
	m = press(t, m, "2")
	m.apps.selKey = "org.gnome.Shell"
	m = press(t, m, "enter") // expand
	if !m.apps.expanded["org.gnome.Shell"] {
		t.Fatal("enter did not expand app")
	}
	m = press(t, m, "j") // move to expanded primary child PID 10
	if m.apps.selKey != "app:org.gnome.Shell:10" {
		t.Fatalf("selKey = %q, want expanded child", m.apps.selKey)
	}
	m = press(t, m, "x")
	if m.confirm == nil || !strings.Contains(m.confirm.question, "pid 10") {
		t.Fatalf("child signal confirm = %+v", m.confirm)
	}
	next, cmd := m.handleKeyString("y")
	m = next.(Model)
	if cmd == nil {
		t.Fatal("child kill produced no cmd")
	}
	cmd()
	if len(got) != 1 || got[0] != "10:TERM" {
		t.Fatalf("killed = %v, want [10:TERM]", got)
	}
	m = press(t, m, "enter") // collapse parent from child row
	if m.apps.expanded["org.gnome.Shell"] || m.apps.selKey != "org.gnome.Shell" {
		t.Fatalf("enter on child did not collapse parent: expanded=%v sel=%q", m.apps.expanded, m.apps.selKey)
	}
}

func TestPaneBottomBorderPreserved(t *testing.T) {
	for _, overview := range []bool{false, true} {
		m := newTestModel(t, 120, 40)
		m.overview = overview
		next, _ := m.Update(GPUMsg{Snap: []models.GPUSnapshot{{
			Static:             models.GPUStatic{ID: "0000:43:00.0", Vendor: models.VendorIntel, Name: "Arc"},
			Dynamic:            models.GPUDynamic{UtilizationPct: models.Some(5.0), UtilizationSrc: "process_sum"},
			AttributionLimited: true,
		}}, At: time.Now()})
		m = next.(Model)
		lines := strings.Split(m.render(), "\n")
		if len(lines) != 40 {
			t.Fatalf("overview=%v: %d lines, want 40", overview, len(lines))
		}
		if !strings.Contains(lines[38], "╰") {
			t.Fatalf("overview=%v: bottom border missing on line 38:\n%s", overview, lines[38])
		}
	}
}

func TestAllTableColumnsSortableAndShownInHeader(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "2") // Apps: 7 sortable columns
	seenCols := map[int]bool{m.apps.sortCol: true}
	for range appSortCols {
		m = press(t, m, "s")
		seenCols[m.apps.sortCol] = true
	}
	if len(seenCols) != appSortCols {
		t.Fatalf("apps cycled %d sort cols, want %d", len(seenCols), appSortCols)
	}
	if !strings.Contains(m.renderApps(), "▲") {
		t.Fatalf("apps header missing sort arrow:\n%s", m.renderApps())
	}
	m = press(t, m, "S")
	if !strings.Contains(m.renderApps(), "▼") {
		t.Fatalf("apps header missing reversed sort arrow:\n%s", m.renderApps())
	}
}
