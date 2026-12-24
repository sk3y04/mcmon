package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors"
	"github.com/sk3y04/mcmon/internal/collectors/gpu"
	"github.com/sk3y04/mcmon/internal/collectors/process"
	"github.com/sk3y04/mcmon/internal/collectors/service"
	"github.com/sk3y04/mcmon/internal/models"
)

// TestKillRefusesReusedPID pins the live starttime guard: a mismatching
// starttime must produce an error WITHOUT sending any signal.
func TestKillRefusesReusedPID(t *testing.T) {
	root := mkProcRoot(t) // PID 1, starttime 500
	err := killProcess(root, 1, "TERM", 999)
	if err == nil || !strings.Contains(err.Error(), "reused") {
		t.Fatalf("mismatching starttime must refuse the kill: %v", err)
	}
	err = killProcess(root, 42, "TERM", 0)
	if err == nil || !strings.Contains(err.Error(), "exited") {
		t.Fatalf("vanished PID must refuse the kill: %v", err)
	}
}

// TestKillSignalsLiveProcess exercises the success path against a real child
// process: the correct starttime passes the guard and SIGTERM lands.
func TestKillSignalsLiveProcess(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("linux /proc only")
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	cmd := exec.Command("sleep", "30")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pid := uint32(cmd.Process.Pid)
	ticks, ok := process.StartTicks("/proc", pid)
	if !ok {
		t.Fatal("child starttime unreadable")
	}
	// Wrong starttime: refused, child stays alive.
	if err := killProcess("/proc", pid, "TERM", ticks+1); err == nil {
		t.Fatal("reused starttime must be refused")
	}
	// Correct starttime: the signal lands.
	if err := killProcess("/proc", pid, "TERM", ticks); err != nil {
		t.Fatalf("kill of live process failed: %v", err)
	}
	err := cmd.Wait()
	var ee *exec.ExitError
	if !errors.As(err, &ee) {
		t.Fatalf("child did not exit by signal: %v", err)
	}
	if ws, ok := ee.Sys().(syscall.WaitStatus); !ok || ws.Signal() != syscall.SIGTERM {
		t.Fatalf("child exit status = %v, want SIGTERM", ee.Sys())
	}
}

// fakeSvc is a service.Collector serving canned rows.
type fakeSvc struct {
	svcs    []models.Service
	changes chan struct{}
}

func (f *fakeSvc) Name() string { return "service" }
func (f *fakeSvc) Collect(context.Context, time.Time) ([]models.Service, error) {
	return append([]models.Service(nil), f.svcs...), nil
}
func (f *fakeSvc) Do(context.Context, models.Service, service.Action) error { return nil }
func (f *fakeSvc) Logs(context.Context, models.Service, int) ([]string, error) {
	return nil, nil
}
func (f *fakeSvc) Changes() <-chan struct{} { return f.changes }

// TestRunServicesMergesUsage is the regression test for the TUI/dump parity
// bug: the services runner must merge the MainPID subtree usage from the
// newest published process table, exactly like --dump-json does.
func TestRunServicesMergesUsage(t *testing.T) {
	table := &processTable{}
	table.pub.Store(&models.ProcessTable{Procs: map[uint32]*models.Process{
		1: {PID: 1, Usage: models.UsageStats{CPUPct: 7, MemoryBytes: 1 << 20}},
	}})
	f := &fakeSvc{
		svcs: []models.Service{
			{Name: "a.service", PID: models.Some(uint32(1))},
			{Name: "b.service"}, // no MainPID: usage stays absent
		},
		changes: make(chan struct{}),
	}
	out := make(chan collectors.Update[[]models.Service], 1)
	ctx := t.Context()
	go runServices(ctx, f, table, out)
	u := <-out
	if len(u.Snap) != 2 {
		t.Fatalf("snap = %+v", u.Snap)
	}
	a := u.Snap[0]
	if !a.Usage.OK || a.Usage.V.CPUPct != 7 || a.Usage.V.MemoryBytes != 1<<20 {
		t.Fatalf("service usage not merged from the process table: %+v", a.Usage)
	}
	if u.Snap[1].Usage.OK {
		t.Fatalf("service without MainPID must keep usage absent: %+v", u.Snap[1].Usage)
	}
}

// TestGpuStoreComposesCadence is the regression test for the silently
// discarded --gpu-proc-every flag: the visibility throttle is a FLOOR on the
// user's cadence, never a replacement.
func TestGpuStoreComposesCadence(t *testing.T) {
	for _, c := range []struct {
		name      string
		baseEvery int
		visible   bool
		ticks     int
		want      int
	}{
		{"user cadence kept while idle", 10, false, 6, 1}, // only tick 1 sweeps
		{"user cadence kept while visible", 10, true, 6, 1},
		{"default idles to 5", 1, false, 6, 2}, // ticks 1 and 5
		{"default visible every tick", 1, true, 6, 6},
	} {
		t.Run(c.name, func(t *testing.T) {
			sw := &countSweep{}
			reg := gpu.NewRegistry(sw)
			visible := &atomic.Bool{}
			visible.Store(c.visible)
			store := &gpuStore{feed: gpu.NewCollector(reg), baseEvery: c.baseEvery, active: visible}
			now := time.Unix(100, 0)
			for i := 0; i < c.ticks; i++ {
				if _, err := store.Collect(context.Background(), now.Add(time.Duration(i)*time.Second)); err != nil {
					t.Fatal(err)
				}
			}
			if sw.n != c.want {
				t.Fatalf("sweeps = %d, want %d", sw.n, c.want)
			}
		})
	}
}

type countSweep struct{ n int }

func (c *countSweep) Sweep(context.Context, time.Time) ([]gpu.FdinfoItem, error) {
	c.n++
	return nil, nil
}

// TestProcessTablePublishes checks the atomic publication the services runner
// reads from.
func TestProcessTablePublishes(t *testing.T) {
	p := &processTable{proc: process.New(process.Options{ProcRoot: mkProcRoot(t), Workers: 1})}
	if _, err := p.Collect(context.Background(), time.Unix(1000, 0)); err != nil {
		t.Fatal(err)
	}
	tp := p.pub.Load()
	if tp == nil || tp.Procs[1] == nil {
		t.Fatalf("table not published: %+v", tp)
	}
}

func TestNewMatcherIncludesUserDataHomeWhenXDGDataDirsSet(t *testing.T) {
	home := t.TempDir()
	sys := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_DATA_HOME", "")
	t.Setenv("XDG_DATA_DIRS", sys)

	m := newMatcher(options{procRoot: t.TempDir(), sysRoot: t.TempDir()})
	dirs := m.DataDirs()
	wantHome := home + "/.local/share"
	if len(dirs) < 2 || dirs[0] != wantHome || dirs[1] != sys {
		t.Fatalf("DataDirs = %v, want [%q %q ...]", dirs, wantHome, sys)
	}
}

func TestResolveVersion(t *testing.T) {
	if got := resolveVersion("v1.0.0", func() string { return "v0.9.0" }); got != "v1.0.0" {
		t.Fatalf("injected version = %q, want v1.0.0", got)
	}
	if got := resolveVersion("", func() string { return "v1.0.0" }); got != "v1.0.0" {
		t.Fatalf("build info version = %q, want v1.0.0", got)
	}
	if got := resolveVersion("", func() string { return "(devel)" }); got != defaultVersion {
		t.Fatalf("devel fallback = %q, want %q", got, defaultVersion)
	}
	if got := resolveVersion("", nil); got != defaultVersion {
		t.Fatalf("nil fallback = %q, want %q", got, defaultVersion)
	}
}
