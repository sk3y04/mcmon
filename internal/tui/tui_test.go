package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sk3y04/mcmon/internal/models"
)

type syntheticData struct {
	cpu   models.CPUSnapshot
	mem   models.MemorySnapshot
	disks []models.DiskSnapshot
	nets  []models.NetSnapshot
	gpus  []models.GPUSnapshot
	table models.ProcessTable
	svcs  []models.Service
}

func synthetic() syntheticData {
	cpu := models.CPUSnapshot{
		Name: "AMD Ryzen 9 7950X", Sockets: 1, LogicalCPUs: 4,
		UtilizationPct: 37.5, KernelPct: 12.5,
		PerThreadPct:    []float64{10, 20, 30, 90},
		PerThreadKernel: []float64{1, 2, 3, 4},
		FreqMHz:         models.Some(4200.0), FreqSource: "cpufreq",
		BaseFreqMHz:   models.Some(4500.0),
		Governor:      models.Some("powersave"),
		ScalingDriver: models.Some("amd-pstate-epp"),
		EPP:           models.Some("balance_performance"),
		TempC:         models.Some(61.5),
		PowerW:        models.None[float64](),
		L1Bytes:       models.Some(uint64(64 * 1024)),
		L2Bytes:       models.Some(uint64(1 << 20)),
		L3Bytes:       models.Some(uint64(64 << 20)),
		Processes:     120, Threads: 480,
		UptimeSeconds:  3*86400 + 4*3600 + 5*60,
		LoadAvg:        [3]models.Opt[float64]{models.Some(0.5), models.Some(0.6), models.Some(0.7)},
		Virtualization: models.Some("AMD-V"),
	}
	mem := models.MemorySnapshot{
		Total: 64 << 30, Available: 40 << 30, Free: 20 << 30, Used: 24 << 30,
		Modified: 1 << 20, Standby: 15 << 30, Buffers: 1 << 20, Cached: 12 << 30,
		Dirty: 1 << 20, SwapTotal: 8 << 30, SwapUsed: 1 << 30,
		ZramOrig: 100 << 20, ZramCompr: 40 << 20, ARCUsed: models.Some(uint64(2 << 30)),
	}
	disks := []models.DiskSnapshot{
		{ID: "nvme0n1", Kind: "nvme", BusyPct: 12.5, ReadBps: 1 << 20, WriteBps: 2 << 20,
			ResponseMs: 0.4, Model: models.Some("Samsung SSD 990"), CapacityBytes: models.Some(uint64(2 << 40)),
			Mounts: []string{"/", "/home"}},
		{ID: "sda", Kind: "hdd", BusyPct: 0.5, Model: models.Some("ATA ST3000"), CapacityBytes: models.Some(uint64(3 << 40))},
	}
	nets := []models.NetSnapshot{
		{Name: "eth0", Kind: "wired", RxBps: 125000, TxBps: 25000, LinkSpeedBps: models.Some(uint64(125000000)),
			Addrs: []string{"192.0.2.10/24"}},
	}
	gpus := []models.GPUSnapshot{
		{Static: models.GPUStatic{ID: "0000:01:00.0", Vendor: models.VendorNVIDIA, Driver: "nvidia",
			Name: "NVIDIA GeForce RTX 3090", VendorID: 0x10de, MaxPCIeGen: models.Some(4), MaxPCIeLanes: models.Some(16)},
			Dynamic: models.GPUDynamic{UtilizationPct: models.Some(22.0), UtilizationSrc: "device",
				VRAMTotal: models.Some(uint64(24 << 30)), VRAMUsed: models.Some(uint64(2 << 30)),
				TempC: models.Some(40.0), PowerW: models.Some(36.0), MaxPowerW: models.Some(350.0),
				ClockMHz: models.Some(210.0), MaxClockMHz: models.Some(2100.0),
				PCIeGen: models.Some(1), PCIeLanes: models.Some(16),
				EncoderPct: models.Some(0.0), DecoderPct: models.Some(0.0)},
			Procs: map[uint32]models.GPUProcessUsage{
				7: {PID: 7, GPUPct: models.Some(22.0), MemoryBytes: models.Some(uint64(2 << 30)), Valid: true},
			}},
		{Static: models.GPUStatic{ID: "0000:43:00.0", Vendor: models.VendorIntel, Driver: "xe",
			Name: "Battlemage G21 [Arc Pro B60]", MaxPCIeGen: models.Some(4), MaxPCIeLanes: models.Some(8)},
			Dynamic: models.GPUDynamic{UtilizationPct: models.Some(0.0), UtilizationSrc: "process_sum",
				VRAMTotal: models.Some(uint64(24 << 30)), VRAMUsed: models.Some(uint64(30 << 20)),
				TempC: models.Some(62.0), PowerW: models.Some(39.6), MaxPowerW: models.Some(200.0),
				FanRPM: models.Some(988.0), ClockMHz: models.Some(1200.0), MaxClockMHz: models.Some(2400.0),
				PCIeGen: models.Some(4), PCIeLanes: models.Some(8)}},
		{Static: models.GPUStatic{ID: "0000:63:00.0", Vendor: models.VendorIntel, Driver: "xe",
			Name: "Battlemage G21 [Arc Pro B60]"},
			Dynamic: models.GPUDynamic{UtilizationPct: models.Some(0.0)}},
	}
	procs := map[uint32]*models.Process{
		1: {PID: 1, Name: "systemd", State: models.StateSleeping, Children: []uint32{10, 12, 13},
			Usage: models.UsageStats{CPUPct: 0.1, MemoryBytes: 10 << 20}},
		10: {PID: 10, Parent: 1, Name: "gnome-shell", State: models.StateSleeping,
			Children: []uint32{11}, StartTicks: 100,
			Usage: models.UsageStats{CPUPct: 3.5, MemoryBytes: 300 << 20, GPUPct: 22, GPUMemBytes: 2 << 30}},
		11: {PID: 11, Parent: 10, Name: "gnome-helper", State: models.StateRunning,
			Usage: models.UsageStats{CPUPct: 1.5, MemoryBytes: 50 << 20}},
		12: {PID: 12, Parent: 1, Name: "foot", State: models.StateSleeping,
			Usage: models.UsageStats{CPUPct: 0.5, MemoryBytes: 80 << 20}},
		13: {PID: 13, Parent: 1, Name: "kworker/0:1", State: models.StateRunning,
			Usage: models.UsageStats{CPUPct: 0.0}},
	}
	apps := []models.App{
		{ID: "org.gnome.Shell", Name: "GNOME Shell", Command: "/usr/bin/gnome-shell",
			PIDs: []uint32{10, 11}, Primary: []uint32{10}, Source: "exe",
			Usage: models.UsageStats{CPUPct: 5, MemoryBytes: 350 << 20, GPUPct: 22, GPUMemBytes: 2 << 30}},
		{ID: "foot", Name: "Foot", Command: "/usr/bin/foot", PIDs: []uint32{12}, Primary: []uint32{12},
			Source: "cgroup", Usage: models.UsageStats{CPUPct: 0.5, MemoryBytes: 80 << 20}},
	}
	table := models.ProcessTable{At: time.Unix(0, 0), Procs: procs, Apps: apps}
	svcs := []models.Service{
		{ID: 1, Scope: models.ScopeSystem, Name: "sshd.service", Enabled: true, Running: true,
			ActiveState: "active", LoadState: "loaded", PID: models.Some(uint32(812)),
			Description: models.Some("OpenSSH Daemon"),
			// Usage is merged by the services runner (as in runServices):
			// PID 812 is not in the process table, so its subtree is empty.
			Usage: models.Some(models.UsageStats{})},
		{ID: 2, Scope: models.ScopeSystem, Name: "cron.service", ActiveState: "inactive",
			LoadState: "loaded", Description: models.Some("Periodic Command Scheduler")},
		{ID: 3, Scope: models.ScopeUser, Name: "app-gnome-shell@autostart.service",
			Enabled: true, Running: true, ActiveState: "active", LoadState: "loaded",
			PID: models.Some(uint32(10)), User: models.Some("user"),
			// MainPID 10's subtree: gnome-shell + gnome-helper.
			Usage: models.Some(models.UsageStats{CPUPct: 5, MemoryBytes: 350 << 20, GPUPct: 22, GPUMemBytes: 2 << 30})},
	}
	return syntheticData{cpu: cpu, mem: mem, disks: disks, nets: nets, gpus: gpus, table: table, svcs: svcs}
}

const hostname = "testhost"

// newTestModel builds a model with synthetic data at size w×h.
func newTestModel(t *testing.T, w, h int) Model {
	t.Helper()
	t.Setenv("NO_COLOR", "1")
	s := synthetic()
	m := New(Options{Hostname: hostname, Interval: time.Second})
	m.width, m.height = w, h
	m.cpu, m.mem, m.disks, m.nets, m.gpus = s.cpu, s.mem, s.disks, s.nets, s.gpus
	m.table, m.svcs = s.table, s.svcs
	m.uptime = s.cpu.UptimeSeconds
	for range 30 {
		m.pushRings("cpu", "mem", "disk", "net", "gpu")
	}
	m.clampSelection()
	return m
}

// press sends a key and returns the updated model.
func press(t *testing.T, m Model, key string) Model {
	t.Helper()
	next, _ := m.handleKeyString(key)
	nm, ok := next.(Model)
	if !ok {
		t.Fatalf("unexpected model type %T", next)
	}
	return nm
}

func TestTabSwitching(t *testing.T) {
	m := newTestModel(t, 120, 40)
	if m.tab != tabPerformance {
		t.Fatalf("initial tab = %d", m.tab)
	}
	for _, c := range []struct {
		key  string
		want int
	}{
		{"2", tabApps}, {"tab", tabProcesses}, {"tab", tabServices},
		{"tab", tabPerformance}, {"shift+tab", tabServices}, {"1", tabPerformance},
		{"3", tabProcesses}, {"4", tabServices},
	} {
		m = press(t, m, c.key)
		if m.tab != c.want {
			t.Fatalf("after %q tab = %d, want %d", c.key, m.tab, c.want)
		}
	}
}

func TestFilterNarrowsRows(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "3")
	all := len(m.procRows())
	m = press(t, m, "/")
	for _, r := range "foot" {
		m = press(t, m, string(r))
	}
	rows := m.procRows()
	if len(rows) == 0 || len(rows) >= all {
		t.Fatalf("filter did not narrow: %d of %d", len(rows), all)
	}
	for _, r := range rows {
		if !strings.Contains(strings.ToLower(r.cells[0]), "foot") {
			t.Fatalf("row %q does not match the filter", r.cells[0])
		}
	}
	m = press(t, m, "esc")
	if len(m.procRows()) != all {
		t.Fatalf("esc did not clear the filter")
	}
}

func TestSortToggle(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "2")
	if m.apps.sortCol != 0 {
		t.Fatalf("sortCol = %d", m.apps.sortCol)
	}
	m = press(t, m, "s")
	if m.apps.sortCol != 1 {
		t.Fatalf("sortCol after s = %d", m.apps.sortCol)
	}
	m = press(t, m, "S")
	if !m.apps.reverse {
		t.Fatal("S must reverse")
	}
	m = press(t, m, "S")
	if m.apps.reverse {
		t.Fatal("S must toggle back")
	}
}

func TestSelectionStableAcrossRefresh(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "3")
	m = press(t, m, "j")
	m = press(t, m, "j")
	sel := m.procs.selKey
	if sel == "" {
		t.Fatal("no selection")
	}
	// A new process appears and the tree is re-rendered.
	s := synthetic()
	s.table.Procs[99] = &models.Process{PID: 99, Parent: 1, Name: "newproc",
		Usage: models.UsageStats{CPUPct: 9}}
	s.table.Procs[1].Children = append(s.table.Procs[1].Children, 99)
	m, _ = update(m, ProcMsg{Snap: s.table})
	if m.procs.selKey != sel {
		t.Fatalf("selection moved: %q -> %q", sel, m.procs.selKey)
	}
}

// update feeds a tea.Msg and returns the model.
func update(m Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func TestQuit(t *testing.T) {
	m := newTestModel(t, 120, 40)
	next, cmd := m.handleKeyString("q")
	if _, ok := next.(Model); !ok {
		t.Fatal("model type")
	}
	if cmd == nil {
		t.Fatal("q must return a command")
	}
	if _, ok := cmd().(tea.QuitMsg); !ok {
		t.Fatalf("q returned %T, want tea.QuitMsg", cmd())
	}
}

func TestTerminalTooSmall(t *testing.T) {
	m := newTestModel(t, 40, 10)
	if !strings.Contains(m.render(), "terminal too small") {
		t.Fatalf("render:\n%s", m.render())
	}
}

func TestWidthAndHeightInvariants(t *testing.T) {
	for _, size := range [][2]int{{120, 40}, {80, 24}, {100, 60}, {60, 20}, {120, 70}, {101, 49}, {110, 40}} {
		for tab := range tabCount {
			m := newTestModel(t, size[0], size[1])
			m.tab = tab
			out := m.render()
			lines := strings.Split(out, "\n")
			if len(lines) != size[1] {
				t.Fatalf("%dx%d tab %d: %d lines", size[0], size[1], tab, len(lines))
			}
			for i, l := range lines {
				if lipgloss.Width(l) > size[0] {
					t.Fatalf("%dx%d tab %d line %d width %d: %q", size[0], size[1], tab, i, lipgloss.Width(l), l)
				}
			}
		}
	}
}

func TestMixedRigGPUDevices(t *testing.T) {
	m := newTestModel(t, 120, 40)
	var gpuRows []perfDevice
	for _, d := range m.devices() {
		if d.kind == "gpu" {
			gpuRows = append(gpuRows, d)
		}
	}
	if len(gpuRows) != 3 {
		t.Fatalf("gpu rows = %d", len(gpuRows))
	}
	if !strings.HasPrefix(gpuRows[0].label, "GPU 0  ") || !strings.Contains(gpuRows[0].label, "RTX 3090") ||
		!strings.HasPrefix(gpuRows[1].label, "GPU 1  ") || !strings.Contains(gpuRows[1].label, "Arc Pro B60") ||
		!strings.HasPrefix(gpuRows[2].label, "GPU 2  ") || !strings.Contains(gpuRows[2].label, "Arc Pro B60") {
		t.Fatalf("labels = %q %q %q", gpuRows[0].label, gpuRows[1].label, gpuRows[2].label)
	}
}

// TestPerformanceDeviceOrder pins the display order: CPU, memory, GPUs, disks,
// network. GPUs sit directly below memory so the compute devices are visible
// without scrolling past every disk and interface.
func TestPerformanceDeviceOrder(t *testing.T) {
	m := newTestModel(t, 120, 40)
	var kinds []string
	for _, d := range m.devices() {
		kinds = append(kinds, d.kind)
	}
	want := []string{"cpu", "mem", "gpu", "gpu", "gpu", "disk", "disk", "net"}
	if len(kinds) != len(want) {
		t.Fatalf("device kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("device kinds = %v, want %v", kinds, want)
		}
	}
}

func TestActionsAskForConfirmation(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "3")
	m.confirm = nil
	m.status = ""
	m = press(t, m, "x")
	if m.confirm == nil {
		t.Fatal("x must ask for confirmation")
	}
	// 'n' cancels without doing anything.
	m = press(t, m, "n")
	if m.confirm != nil || m.status != "cancelled" {
		t.Fatalf("confirm=%v status=%q", m.confirm, m.status)
	}
}

func TestServiceConfirmation(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m = press(t, m, "4")
	m = press(t, m, "u")
	if m.confirm == nil || !strings.HasPrefix(m.confirm.action, "service:start") {
		t.Fatalf("confirm = %+v", m.confirm)
	}
	m = press(t, m, "n")
	if m.confirm != nil {
		t.Fatal("n must cancel")
	}
}

func TestGoldenViews(t *testing.T) {
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		_ = os.MkdirAll("testdata/golden", 0o755)
	}
	for _, size := range [][2]int{{120, 40}, {80, 24}, {100, 50}} {
		for tab := range tabCount {
			m := newTestModel(t, size[0], size[1])
			m.tab = tab
			name := fmt.Sprintf("%s_%dx%d.txt", strings.ToLower(tabNames[tab]), size[0], size[1])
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
}

func TestDisplayNameVectors(t *testing.T) {
	cases := []struct {
		p    models.Process
		want string
	}{
		{models.Process{Exe: "", Cmd: []string{"/opt/foo bar/baz:"}, Name: "x"}, "foo"},
		{models.Process{Exe: "/usr/bin/wine64-preloader", Cmd: []string{`C:\Program Files\Game\game.exe`}, Name: "wine"}, "game.exe"},
		{models.Process{Exe: "/usr/bin/firefox", Name: "firefox"}, "firefox"},
		{models.Process{Exe: "", Cmd: nil, Name: "kworker/0:1"}, "kworker/0:1"},
	}
	for _, c := range cases {
		if got := DisplayName(&c.p); got != c.want {
			t.Errorf("DisplayName(%+v) = %q, want %q", c.p, got, c.want)
		}
	}
}

func TestFormatHelpers(t *testing.T) {
	if got := FormatBytes(1536); got != "1.5 KiB" {
		t.Errorf("FormatBytes = %q", got)
	}
	if got := FormatBytes(2 << 30); got != "2.0 GiB" {
		t.Errorf("FormatBytes = %q", got)
	}
	if got := FormatRate(1024); got != "1.0 KiB/s" {
		t.Errorf("FormatRate = %q", got)
	}
	if got := Truncate("abcdef", 4); lipgloss.Width(got) != 4 {
		t.Errorf("Truncate width = %d (%q)", lipgloss.Width(got), got)
	}
}

func TestMergedProcessStats(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabProcesses
	m.selKey() // ensure a selection exists
	p := m.table.Procs[10]
	own := m.UsageFor(p)
	if own.CPUPct != 3.5 {
		t.Fatalf("own usage = %+v", own)
	}
	m.procs.merged = true
	merged := m.UsageFor(p)
	if merged.CPUPct != 5.0 || merged.MemoryBytes != 350<<20 {
		t.Fatalf("merged usage = %+v", merged)
	}
}

// TestAppsSigkillSendsSigkill is the regression test for `X` on the Apps tab
// sending SIGTERM: the confirmation must encode the requested signal.
func TestAppsSigkillSendsSigkill(t *testing.T) {
	var got []string
	m := newTestModel(t, 120, 40)
	m.opts.Actions.Kill = func(pid uint32, sig string, _ uint64) error {
		got = append(got, fmt.Sprintf("%d:%s", pid, sig))
		return nil
	}
	m = press(t, m, "2") // Apps tab
	if len(got) != 0 {
		t.Fatalf("kill happened without confirmation: %v", got)
	}
	m = press(t, m, "X")
	if m.confirm == nil {
		t.Fatal("X did not ask for confirmation")
	}
	if !strings.Contains(m.confirm.question, "SIGKILL") {
		t.Fatalf("question does not mention SIGKILL: %q", m.confirm.question)
	}
	next, cmd := m.handleKeyString("y")
	m = next.(Model)
	if cmd == nil {
		t.Fatal("confirmed SIGKILL produced no command")
	}
	cmd()
	if len(got) != 1 || !strings.HasSuffix(got[0], ":KILL") {
		t.Fatalf("expected one SIGKILL, got %v", got)
	}
}

// TestAppsSigtermSendsSigterm keeps the TERM path honest.
func TestAppsSigtermSendsSigterm(t *testing.T) {
	var got []string
	m := newTestModel(t, 120, 40)
	m.opts.Actions.Kill = func(_ uint32, sig string, _ uint64) error {
		got = append(got, sig)
		return nil
	}
	m = press(t, m, "2")
	m = press(t, m, "x")
	next, cmd := m.handleKeyString("y")
	_ = next.(Model)
	if cmd == nil {
		t.Fatal("confirmed SIGTERM produced no command")
	}
	cmd()
	if len(got) != 1 || got[0] != "TERM" {
		t.Fatalf("expected SIGTERM, got %v", got)
	}
}

// TestMissingKillActionDoesNotPanic covers a partially wired Actions struct:
// pressing x with no Kill callback must report, not call a nil func in a Cmd.
func TestMissingKillActionDoesNotPanic(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.opts.Actions.Kill = nil
	m.opts.Actions.Service = func(models.Service, string) error { return nil }
	m = press(t, m, "3") // Processes
	m = press(t, m, "x")
	next, cmd := m.handleKeyString("y")
	m = next.(Model)
	if cmd != nil {
		// Running the command would have dereferenced the nil callback.
		t.Fatal("nil Kill callback produced a command")
	}
	if !strings.Contains(m.status, "actions unavailable") {
		t.Fatalf("status = %q, want an 'actions unavailable' message", m.status)
	}
}

// TestRingCadencePerDomain is the regression test for pushRings running on
// every domain message: a CPU sample must not advance disk or GPU rings.
func TestRingCadencePerDomain(t *testing.T) {
	s := synthetic()
	m := New(Options{Hostname: hostname, Interval: time.Second})
	m.width, m.height = 120, 40
	m.cpu, m.mem, m.disks, m.nets, m.gpus, m.table = s.cpu, s.mem, s.disks, s.nets, s.gpus, s.table

	for range 3 {
		next, _ := m.Update(CPUMsg{Snap: s.cpu})
		m = next.(Model)
	}
	if got := len(m.rings["cpu"].Values()); got != 3 {
		t.Fatalf("cpu ring has %d samples after 3 CPU messages, want 3", got)
	}
	if r := m.rings["disk:nvme0n1"]; r != nil && len(r.Values()) != 0 {
		t.Fatalf("disk ring advanced on CPU messages: %d samples", len(r.Values()))
	}
	next, _ := m.Update(DiskMsg{Snap: s.disks})
	m = next.(Model)
	if got := len(m.rings["disk:nvme0n1"].Values()); got != 1 {
		t.Fatalf("disk ring has %d samples after 1 disk message, want 1", got)
	}
	if got := len(m.rings["disk:nvme0n1:read"].Values()); got != 1 {
		t.Fatalf("disk read series ring has %d samples, want 1", got)
	}
}

// TestDetailGraphsPresent checks the graphs the spec requires in the detail
// panes: disk read/write and GPU VRAM/GTT, not only the headline series.
func TestDetailGraphsPresent(t *testing.T) {
	s := synthetic()
	m := New(Options{Hostname: hostname, Interval: time.Second})
	m.width, m.height = 120, 40
	m.cpu, m.mem, m.disks, m.nets, m.gpus, m.table = s.cpu, s.mem, s.disks, s.nets, s.gpus, s.table
	for range 3 {
		m.pushRings("disk", "net", "gpu")
	}

	hasSpark := func(lines []string, label string) bool {
		for _, l := range lines {
			if !strings.Contains(l, label) {
				continue
			}
			rest := l[strings.Index(l, label)+len(label):]
			return strings.ContainsAny(rest, "▁▂▃▄▅▆▇█")
		}
		return false
	}
	disk := m.diskDetail(60, "nvme0n1")
	for _, label := range []string{"read graph", "write graph"} {
		if !hasSpark(disk, label) {
			t.Fatalf("disk detail has no %q sparkline:\n%s", label, strings.Join(disk, "\n"))
		}
	}
	net := m.netDetail(60, "eth0")
	for _, label := range []string{"rx graph", "tx graph"} {
		if !hasSpark(net, label) {
			t.Fatalf("network detail has no %q sparkline", label)
		}
	}
	gpu := m.gpuDetail(60, 40, "0000:01:00.0")
	if !hasSpark(gpu, "vram graph") {
		t.Fatalf("GPU detail has no VRAM graph:\n%s", strings.Join(gpu, "\n"))
	}
}

// TestSelectionMarkerVisibleWithoutColour pins the plain-text selection
// marker: with NO_COLOR the row must still be identifiable.
func TestSelectionMarkerVisibleWithoutColour(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabProcesses
	m.procs.selKey = "10:100"
	body := m.renderProcesses()
	found := false
	for line := range strings.SplitSeq(body, "\n") {
		if strings.HasPrefix(line, "> ") {
			found = true
			if !strings.Contains(line, "gnome-shell") {
				t.Fatalf("marker on the wrong row: %q", line)
			}
		}
	}
	if !found {
		t.Fatalf("no '> ' selection marker in:\n%s", body)
	}
}

// TestNoColourEmitsNoEscapes guards the NO_COLOR contract the goldens rely on.
func TestNoColourEmitsNoEscapes(t *testing.T) {
	m := newTestModel(t, 120, 40)
	for _, tab := range []int{tabPerformance, tabApps, tabProcesses, tabServices} {
		m.tab = tab
		if out := m.render(); strings.ContainsRune(out, 0x1b) {
			t.Fatalf("tab %d rendered an escape sequence under NO_COLOR", tab)
		}
	}
}

// TestOrphanProcessIsListed covers a process whose parent is not in the table
// (it exited between samples): it must still appear, not vanish.
func TestOrphanProcessIsListed(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabProcesses
	m.table.Procs[99] = &models.Process{PID: 99, Parent: 4242, Name: "orphan",
		State: models.StateSleeping}
	body := m.renderProcesses()
	if !strings.Contains(body, "orphan") {
		t.Fatalf("orphan process missing from the tree:\n%s", body)
	}
	m.procs.flat = true
	if flat := m.renderProcesses(); !strings.Contains(flat, "orphan") {
		t.Fatalf("orphan process missing from the flat list:\n%s", flat)
	}
}

// TestAppFilterMatchesNameAndPID pins the filter rule for the Apps tab: the
// display name (not only the desktop id) and the PIDs both match.
func TestAppFilterMatchesNameAndPID(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabApps
	rowsFor := func(filter string) int {
		m.filter = filter
		return len(m.appRows())
	}
	if got := rowsFor("GNOME"); got != 1 {
		t.Fatalf("filter by name matched %d rows, want 1", got)
	}
	if got := rowsFor("foot"); got != 1 {
		t.Fatalf("filter by name (lower case) matched %d rows, want 1", got)
	}
	if got := rowsFor("12"); got != 1 {
		t.Fatalf("filter by PID matched %d rows, want 1", got)
	}
	if got := rowsFor("no-such-app"); got != 0 {
		t.Fatalf("filter that matches nothing returned %d rows", got)
	}
}

// TestServiceFilterMatchesPID covers the Services filter rule.
func TestServiceFilterMatchesPID(t *testing.T) {
	m := newTestModel(t, 120, 40)
	m.tab = tabServices
	m.filter = "812"
	rows := m.serviceRows()
	if len(rows) != 1 || !strings.Contains(rows[0].cells[0], "sshd.service") {
		t.Fatalf("PID filter returned %d rows: %+v", len(rows), rows)
	}
}

// TestTabSwitchPublishesProcessVisibility pins the hook main() uses to slow the
// process collector down while no tab needs it.
func TestTabSwitchPublishesProcessVisibility(t *testing.T) {
	var visible atomic.Bool
	m := newTestModel(t, 120, 40)
	m.opts.ProcVisible = &visible
	if m.tab != tabPerformance {
		t.Fatalf("default tab = %d", m.tab)
	}
	m = press(t, m, "3")
	if !visible.Load() {
		t.Fatal("Processes tab did not mark the table visible")
	}
	m = press(t, m, "2")
	if !visible.Load() {
		t.Fatal("Apps tab did not mark the table visible")
	}
	m = press(t, m, "1")
	if visible.Load() {
		t.Fatal("Performance tab did not mark the table hidden")
	}
	m = press(t, m, "4")
	if visible.Load() {
		t.Fatal("Services tab did not mark the table hidden")
	}
}

// TestOtherTabsUseSemanticColours checks the Apps, Processes and Services
// tables colour values with the same severity rules as the Performance tab.
func TestOtherTabsUseSemanticColours(t *testing.T) {
	m := newTestModel(t, 120, 40)
	t.Setenv("TERM", "xterm-256color")
	t.Setenv("NO_COLOR", "")
	m.pal = newPalette()
	// A hot process gives the Processes tab a red CPU cell; it must not be the
	// selected row (selected rows stay plain under reverse video).
	m.table.Procs[50] = &models.Process{PID: 50, Parent: 1, Name: "hotproc",
		State: models.StateRunning, Usage: models.UsageStats{CPUPct: 95}}
	m.table.Procs[1].Children = append(m.table.Procs[1].Children, 50)
	m.procs.selKey = "1:0"
	m.apps.selKey = "org.gnome.Shell"
	m.svc.selKey = "1"

	cases := []struct {
		tab  int
		want string
		why  string
	}{
		{tabProcesses, "38;5;167", "95% CPU is hot"},
		{tabApps, "38;5;71", "Foot at 0.5% CPU is low"},
		{tabServices, "38;5;71", "an active unit is green"},
	}
	for _, c := range cases {
		m.tab = c.tab
		out := m.render()
		if !strings.Contains(out, c.want) {
			t.Fatalf("tab %d (%s): no %s in:\n%s", c.tab, c.why, c.want, out)
		}
	}
}

// TestColouredTablesKeepLayout checks that styling table cells neither changes
// the visible text nor the row widths: colours are applied to the padded cell.
func TestColouredTablesKeepLayout(t *testing.T) {
	plain := newTestModel(t, 120, 40) // NO_COLOR
	for _, tab := range []int{tabApps, tabProcesses, tabServices} {
		plain.tab = tab
		want := strings.Split(plain.render(), "\n")

		col := newTestModel(t, 120, 40)
		t.Setenv("TERM", "xterm-256color")
		t.Setenv("NO_COLOR", "")
		col.pal = newPalette()
		col.tab = tab
		got := strings.Split(col.render(), "\n")

		if len(got) != len(want) {
			t.Fatalf("tab %d: %d lines, want %d", tab, len(got), len(want))
		}
		for i := range want {
			if stripped := ansi.Strip(got[i]); stripped != want[i] {
				t.Fatalf("tab %d line %d text changed:\n got %q\nwant %q", tab, i, stripped, want[i])
			}
			if lipgloss.Width(got[i]) != lipgloss.Width(want[i]) {
				t.Fatalf("tab %d line %d width %d, want %d", tab, i, lipgloss.Width(got[i]), lipgloss.Width(want[i]))
			}
		}
	}
}
