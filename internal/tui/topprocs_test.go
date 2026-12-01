package tui

import (
	"strings"
	"testing"

	"github.com/example/mcmon/internal/models"
)

func TestTopUsageProcsRanking(t *testing.T) {
	table := models.ProcessTable{Procs: map[uint32]*models.Process{
		1: {PID: 1, Name: "a", Usage: models.UsageStats{CPUPct: 5, MemoryBytes: 100}},
		2: {PID: 2, Name: "b", Usage: models.UsageStats{CPUPct: 50, MemoryBytes: 10}},
		3: {PID: 3, Name: "c", Usage: models.UsageStats{CPUPct: 20, MemoryBytes: 300}},
		4: {PID: 4, Name: "idle", Usage: models.UsageStats{CPUPct: 0, MemoryBytes: 0}},
		5: nil,
	}}
	cpu := topUsageProcs(table, true)
	if len(cpu) != 3 {
		t.Fatalf("byCPU len=%d, want 3 (zero-CPU and nil skipped)", len(cpu))
	}
	if cpu[0].pid != 2 || cpu[1].pid != 3 || cpu[2].pid != 1 {
		t.Errorf("byCPU order=%v, want pids [2 3 1]", cpu)
	}
	mem := topUsageProcs(table, false)
	if len(mem) != 3 {
		t.Fatalf("byMem len=%d, want 3 (zero-RSS and nil skipped)", len(mem))
	}
	if mem[0].pid != 3 || mem[1].pid != 1 || mem[2].pid != 2 {
		t.Errorf("byMem order=%v, want pids [3 1 2]", mem)
	}
}

func TestTopUsageProcsCapAndTiebreak(t *testing.T) {
	procs := map[uint32]*models.Process{}
	for pid := uint32(1); pid <= 7; pid++ {
		procs[pid] = &models.Process{PID: pid, Usage: models.UsageStats{CPUPct: 10}}
	}
	got := topUsageProcs(models.ProcessTable{Procs: procs}, true)
	if len(got) != 5 {
		t.Fatalf("len=%d, want capped at 5", len(got))
	}
	for i, p := range got {
		if p.pid != uint32(i+1) {
			t.Errorf("equal-CPU tiebreak: got[%d].pid=%d, want %d (pid asc)", i, p.pid, i+1)
		}
	}
}

func TestCPUDetailTopProcesses(t *testing.T) {
	m := newTestModel(t, 120, 40)
	out := strings.Join(m.cpuDetail(100, 40), "\n")
	for _, want := range []string{"top processes by CPU", "gnome-shell", "per-thread"} {
		if !strings.Contains(out, want) {
			t.Errorf("cpuDetail missing %q\n%s", want, out)
		}
	}
	// gnome-shell (3.5%) outranks systemd (0.1%); the zero-CPU kworker is skipped.
	if strings.Index(out, "gnome-shell") > strings.Index(out, "systemd") {
		t.Errorf("gnome-shell should rank above systemd by CPU")
	}
	if strings.Contains(out, "kworker") {
		t.Errorf("zero-CPU kworker should be skipped")
	}
}

func TestMemDetailTopProcesses(t *testing.T) {
	m := newTestModel(t, 120, 40)
	out := strings.Join(m.memDetail(100, 40), "\n")
	for _, want := range []string{"top processes by memory", "gnome-shell", "foot"} {
		if !strings.Contains(out, want) {
			t.Errorf("memDetail missing %q\n%s", want, out)
		}
	}
	// By RSS: gnome-shell 300MiB > foot 80MiB > gnome-helper 50MiB.
	if strings.Index(out, "gnome-shell") > strings.Index(out, "foot") {
		t.Errorf("gnome-shell (300MiB) should rank above foot (80MiB)")
	}
	if strings.Index(out, "foot") > strings.Index(out, "gnome-helper") {
		t.Errorf("foot (80MiB) should rank above gnome-helper (50MiB)")
	}
}

func TestTopProcsHeightBudget(t *testing.T) {
	m := newTestModel(t, 120, 40)
	// memDetail emits 14 kv rows; a 16-row pane leaves <4 for the tail, so the
	// section is omitted whole rather than cut mid-row.
	short := strings.Join(m.memDetail(100, 16), "\n")
	if strings.Contains(short, "top processes by memory") {
		t.Errorf("short pane should omit the process tail\n%s", short)
	}
	tall := strings.Join(m.memDetail(100, 40), "\n")
	if !strings.Contains(tall, "top processes by memory") {
		t.Errorf("tall pane should include the process tail")
	}
}

// TestStackedInspectorFitsTopProcesses pins the portrait layout: the inspector
// is sized to its content so the top-process list is fully visible instead of
// being truncated by a fixed fraction of the screen.
func TestStackedInspectorFitsTopProcesses(t *testing.T) {
	// CPU inspector (default selection) on a tall stacked terminal.
	m := newTestModel(t, 100, 50)
	if !m.stackedLayout() {
		t.Fatal("100x50 should use the stacked layout")
	}
	out := m.render()
	if !strings.Contains(out, "top processes by CPU") {
		t.Errorf("stacked CPU inspector should show its process list\n%s", out)
	}
	if !strings.Contains(out, "Devices") {
		t.Errorf("device list pane should still be present")
	}
	if n := len(strings.Split(out, "\n")); n != 50 {
		t.Errorf("frame has %d lines, want 50", n)
	}
	// Memory inspector after moving the cursor down one row.
	m = press(t, m, "j")
	out = m.render()
	if !strings.Contains(out, "top processes by memory") {
		t.Errorf("stacked Memory inspector should show its process list\n%s", out)
	}
	if !strings.Contains(out, "gnome-shell") {
		t.Errorf("Memory process rows should be visible")
	}
}

// TestStackedInspectorHeightStable walks the cursor through every device and
// asserts the inspector pane keeps one height, so switching resources does not
// make the top section jump.
func TestStackedInspectorHeightStable(t *testing.T) {
	m := newTestModel(t, 100, 50)
	devBorder := func(mm Model) int {
		for i, ln := range strings.Split(mm.render(), "\n") {
			if strings.Contains(ln, "Devices") && strings.Contains(ln, "╭") {
				return i
			}
		}
		return -1
	}
	want := devBorder(m)
	if want < 0 {
		t.Fatal("no Devices pane border found")
	}
	for i := 0; i < len(m.devices()); i++ {
		if got := devBorder(m); got != want {
			t.Errorf("device %d (%s): Devices border at line %d, want %d (inspector jumped)",
				i, m.devices()[m.devSel].label, got, want)
		}
		m = press(t, m, "j")
	}
}
