package cpu

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

const fixtureDir = "../../testdata"

func fixture(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir, rel))
	if err != nil {
		t.Fatalf("fixture %s: %v", rel, err)
	}
	return b
}

func put(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// mkProc builds a fake /proc with the given stat variant and three threads in
// two processes.
func mkProc(t *testing.T, statVariant string) string {
	t.Helper()
	root := t.TempDir()
	put(t, filepath.Join(root, "stat"), fixture(t, "proc/"+statVariant))
	put(t, filepath.Join(root, "cpuinfo"), fixture(t, "proc/cpuinfo"))
	put(t, filepath.Join(root, "loadavg"), fixture(t, "proc/loadavg"))
	put(t, filepath.Join(root, "uptime"), fixture(t, "proc/uptime"))
	put(t, filepath.Join(root, "sys/fs/file-nr"), fixture(t, "proc/sys/fs/file-nr"))
	for _, p := range []string{"42/task/42", "43/task/43", "43/task/44"} {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// mkSys copies the whole sys fixture tree so a test may mutate it.
func mkSys(t *testing.T) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(filepath.Join(fixtureDir, "sys"), func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return err
		}
		rel, err := filepath.Rel(filepath.Join(fixtureDir, "sys"), p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		put(t, filepath.Join(dst, rel), b)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestStatPercentages(t *testing.T) {
	proc := mkProc(t, "stat_t0")
	sys := mkSys(t)
	c := New(Options{ProcRoot: proc, SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)

	first, err := c.Collect(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	if first.UtilizationPct != 0 || first.KernelPct != 0 {
		t.Fatalf("first sample must be 0, got %+v", first)
	}
	if first.LogicalCPUs != 2 || len(first.PerThreadPct) != 2 {
		t.Fatalf("threads: %d %v", first.LogicalCPUs, first.PerThreadPct)
	}

	put(t, filepath.Join(proc, "stat"), fixture(t, "proc/stat_t1"))
	s, err := c.Collect(ctx, t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	near(t, "utilization", s.UtilizationPct, 57.627118)
	near(t, "kernel", s.KernelPct, 19.491525)
	near(t, "cpu0 util", s.PerThreadPct[0], 60.9375)
	near(t, "cpu0 kernel", s.PerThreadKernel[0], 17.96875)
	near(t, "cpu1 util", s.PerThreadPct[1], 53.703704)
	near(t, "cpu1 kernel", s.PerThreadKernel[1], 21.296296)

	// Third sample identical to the second: every delta is 0, no NaN.
	s3, err := c.Collect(ctx, t0.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if s3.UtilizationPct != 0 || s3.KernelPct != 0 || s3.PerThreadPct[0] != 0 {
		t.Fatalf("idle sample must be 0: %+v", s3)
	}
}

func TestStaticFields(t *testing.T) {
	proc := mkProc(t, "stat_t0")
	sys := mkSys(t)
	c := New(Options{ProcRoot: proc, SysRoot: sys})
	s, _ := c.Collect(context.Background(), time.Unix(1000, 0))

	if s.Name != "AMD Ryzen 9 7950X 16-Core Processor ®" {
		t.Errorf("name = %q", s.Name)
	}
	if s.Sockets != 1 {
		t.Errorf("sockets = %d", s.Sockets)
	}
	if s.FreqMHz.V != 3600 || s.FreqSource != "cpufreq" {
		t.Errorf("freq = %v %q", s.FreqMHz, s.FreqSource)
	}
	if s.BaseFreqMHz.V != 3400 {
		t.Errorf("base = %v", s.BaseFreqMHz)
	}
	if s.Governor.V != "powersave" || s.ScalingDriver.V != "amd-pstate-epp" || s.EPP.V != "balance_power" {
		t.Errorf("governor=%v driver=%v epp=%v", s.Governor, s.ScalingDriver, s.EPP)
	}
	if s.TempC.V != 61.5 {
		t.Errorf("temp = %v", s.TempC)
	}
	if s.L1Bytes.V != 64*1024 {
		t.Errorf("l1 = %v", s.L1Bytes)
	}
	if s.L2Bytes.V != 1024*1024 {
		t.Errorf("l2 = %v", s.L2Bytes)
	}
	if s.L3Bytes.V != 32768*1024 {
		t.Errorf("l3 = %v", s.L3Bytes)
	}
	if s.Processes != 2 || s.Threads != 3 {
		t.Errorf("procs=%d threads=%d", s.Processes, s.Threads)
	}
	if s.Handles.V != 1234 {
		t.Errorf("handles = %v", s.Handles)
	}
	if s.UptimeSeconds != 12345 {
		t.Errorf("uptime = %d", s.UptimeSeconds)
	}
	if s.LoadAvg[0].V != 0.52 || s.LoadAvg[2].V != 0.55 {
		t.Errorf("load = %v", s.LoadAvg)
	}
	if s.Virtualization.V != "Intel VT-x" || !s.IsVM {
		t.Errorf("virt = %v isVM=%v", s.Virtualization, s.IsVM)
	}
}

func TestFreqFallbacks(t *testing.T) {
	proc := mkProc(t, "stat_t0")

	// No cpufreq tree at all: /proc/cpuinfo "cpu MHz" wins.
	sys := t.TempDir()
	c := New(Options{ProcRoot: proc, SysRoot: sys})
	s, _ := c.Collect(context.Background(), time.Unix(1000, 0))
	if s.FreqMHz.V != 3600 || s.FreqSource != "cpuinfo" {
		t.Fatalf("cpuinfo fallback: %v %q", s.FreqMHz, s.FreqSource)
	}
	if s.Governor.OK || s.BaseFreqMHz.OK {
		t.Fatalf("absent cpufreq must not invent values: %+v", s)
	}

	// Only BogoMIPS available.
	put(t, filepath.Join(proc, "cpuinfo"), []byte("model name\t: Generic\nBogoMIPS\t: 5000.00\n"))
	s, _ = c.Collect(context.Background(), time.Unix(1001, 0))
	if s.FreqMHz.V != 5000 || s.FreqSource != "bogomips" {
		t.Fatalf("bogomips fallback: %v %q", s.FreqMHz, s.FreqSource)
	}
}

func TestRaplPower(t *testing.T) {
	proc := mkProc(t, "stat_t0")
	sys := mkSys(t)
	dir := filepath.Join(sys, "class/powercap/intel-rapl:0")
	put(t, filepath.Join(dir, "energy_uj"), fixture(t, "sys/class/powercap/intel-rapl:0/energy_uj_t0"))

	c := New(Options{ProcRoot: proc, SysRoot: sys})
	t0 := time.Unix(1000, 0)
	first, _ := c.Collect(context.Background(), t0)
	if first.PowerW.OK {
		t.Fatalf("first RAPL sample must be absent, got %v", first.PowerW)
	}
	put(t, filepath.Join(dir, "energy_uj"), fixture(t, "sys/class/powercap/intel-rapl:0/energy_uj_t1"))
	s, _ := c.Collect(context.Background(), t0.Add(time.Second))
	near(t, "power", s.PowerW.V, 2.0)

	// Unreadable energy_uj (EACCES / absent) degrades to null plus no panic.
	if err := os.Remove(filepath.Join(dir, "energy_uj")); err != nil {
		t.Fatal(err)
	}
	s2, _ := c.Collect(context.Background(), t0.Add(2*time.Second))
	if s2.PowerW.OK {
		t.Fatalf("missing energy_uj must be null: %v", s2.PowerW)
	}
}

func TestRaplWrap(t *testing.T) {
	sys := t.TempDir()
	dir := filepath.Join(sys, "class/powercap/intel-rapl:0")
	put(t, filepath.Join(dir, "name"), []byte("package-0\n"))
	put(t, filepath.Join(dir, "max_energy_range_uj"), []byte("1000\n"))
	put(t, filepath.Join(dir, "energy_uj"), []byte("900\n"))

	r := raplState{}
	t0 := time.Unix(0, 0)
	r.power(sys, t0)
	put(t, filepath.Join(dir, "energy_uj"), []byte("100\n")) // wrapped
	p := r.power(sys, t0.Add(time.Second))
	near(t, "wrapped power", p.V, 200.0/1e6) // (1000-900)+100 = 200 uJ over 1 s
}

func TestHotPluggedCPU(t *testing.T) {
	proc := mkProc(t, "stat_t0")
	sys := mkSys(t)
	c := New(Options{ProcRoot: proc, SysRoot: sys})
	ctx := context.Background()
	c.Collect(ctx, time.Unix(1000, 0))
	// A third CPU appears with only its own counters: it starts at 0.
	put(t, filepath.Join(proc, "stat"), []byte("cpu  1300 100 700 8400 600 20 10 50 0 0\n"+
		"cpu0 700 50 350 4200 300 10 5 25 0 0\ncpu1 600 50 350 4200 300 10 5 25 0 0\n"+
		"cpu2 10 0 10 10 0 0 0 0 0 0\n"))
	s, _ := c.Collect(ctx, time.Unix(1001, 0))
	if s.LogicalCPUs != 3 {
		t.Fatalf("logical cpus = %d", s.LogicalCPUs)
	}
	if s.PerThreadPct[2] != 0 {
		t.Fatalf("new cpu must start at 0, got %v", s.PerThreadPct[2])
	}
}

func TestMissingStatDegrades(t *testing.T) {
	c := New(Options{ProcRoot: t.TempDir(), SysRoot: t.TempDir()})
	s, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatalf("a missing /proc/stat must not be a hard error: %v", err)
	}
	if s.LogicalCPUs != 0 || len(s.PerThreadPct) != 0 {
		t.Fatalf("unexpected data: %+v", s)
	}
	if len(c.TakeWarnings()) == 0 {
		t.Fatal("expected a warning")
	}
}

// TestLiveCPU reads the real /proc and skips when unavailable.
func TestLiveCPU(t *testing.T) {
	if _, err := os.Stat("/proc/stat"); err != nil {
		t.Skip("no /proc/stat")
	}
	c := New(Options{})
	ctx := context.Background()
	c.Collect(ctx, time.Now())
	time.Sleep(120 * time.Millisecond)
	s, err := c.Collect(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if s.LogicalCPUs == 0 || len(s.PerThreadPct) != s.LogicalCPUs {
		t.Fatalf("logical=%d perThread=%d", s.LogicalCPUs, len(s.PerThreadPct))
	}
	for i, v := range s.PerThreadPct {
		if v < 0 || v > 100 {
			t.Fatalf("thread %d out of range: %v", i, v)
		}
	}
	var _ models.Opt[float64] = s.FreqMHz
}

// TestProcCensusKeepsPreviousOnReadError is the regression test for a failed
// /proc listing reporting "0 processes" instead of keeping the last census.
func TestProcCensusKeepsPreviousOnReadError(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "stat"), []byte("cpu  100 0 50 850 0 0 0 0 0 0\ncpu0 100 0 50 850 0 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "uptime"), []byte("1000.0 2000.0\n"))
	for _, pid := range []string{"1", "42"} {
		put(t, filepath.Join(root, pid, "task", pid), []byte(""))
	}
	sys := t.TempDir()
	c := New(Options{ProcRoot: root, SysRoot: sys})
	now := time.Unix(1000, 0)
	s, err := c.Collect(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if s.Processes != 2 || s.Threads != 2 {
		t.Fatalf("census = %d processes / %d threads, want 2/2", s.Processes, s.Threads)
	}
	c.readDir = func(string) ([]os.DirEntry, error) { return nil, os.ErrPermission }
	s, err = c.Collect(context.Background(), now.Add(6*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if s.Processes != 2 || s.Threads != 2 {
		t.Fatalf("after a read error: %d processes / %d threads, want the previous 2/2", s.Processes, s.Threads)
	}
	warns := c.TakeWarnings()
	found := false
	for _, w := range warns {
		if len(w) > 9 && w[:9] == "cpu: proc" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a cpu: proc warning, got %v", warns)
	}
}

// TestReadTempsPerCore covers the Intel coretemp path: per-core channels are
// expanded to logical CPUs through topology/core_id (SMT siblings share the
// core's reading), while a package-only driver keeps the package value and
// leaves the per-core slice empty rather than inventing attribution.
func TestReadTempsPerCore(t *testing.T) {
	root := t.TempDir()
	write := func(rel, body string) { put(t, filepath.Join(root, rel), []byte(body)) }
	write("class/hwmon/hwmon0/name", "coretemp\n")
	write("class/hwmon/hwmon0/temp1_label", "Package id 0\n")
	write("class/hwmon/hwmon0/temp1_input", "55000\n")
	write("class/hwmon/hwmon0/temp2_label", "Core 0\n")
	write("class/hwmon/hwmon0/temp2_input", "41000\n")
	write("class/hwmon/hwmon0/temp3_label", "Core 1\n")
	write("class/hwmon/hwmon0/temp3_input", "43000\n")
	// Four logical CPUs: two physical cores with two SMT siblings each.
	for i := 0; i < 4; i++ {
		write(fmt.Sprintf("devices/system/cpu/cpu%d/topology/core_id", i),
			fmt.Sprintf("%d\n", i/2))
	}
	pkg, per := readTemps(root, 4)
	if !pkg.OK || pkg.V != 55 {
		t.Fatalf("package temp = %+v, want 55", pkg)
	}
	if len(per) != 4 {
		t.Fatalf("per-core temps = %v, want four entries", per)
	}
	want := []float64{41, 41, 43, 43}
	for i, w := range want {
		if !per[i].OK || per[i].V != w {
			t.Fatalf("core %d temp = %+v, want %v", i, per[i], w)
		}
	}

	// AMD k10temp publishes Tctl/Tccd, not per-core channels: package only.
	amd := t.TempDir()
	put(t, filepath.Join(amd, "class/hwmon/hwmon0/name"), []byte("k10temp\n"))
	put(t, filepath.Join(amd, "class/hwmon/hwmon0/temp1_label"), []byte("Tctl\n"))
	put(t, filepath.Join(amd, "class/hwmon/hwmon0/temp1_input"), []byte("78000\n"))
	put(t, filepath.Join(amd, "class/hwmon/hwmon0/temp2_label"), []byte("Tccd1\n"))
	put(t, filepath.Join(amd, "class/hwmon/hwmon0/temp2_input"), []byte("72250\n"))
	pkg, per = readTemps(amd, 16)
	if !pkg.OK || pkg.V != 78 {
		t.Fatalf("k10temp package = %+v, want 78", pkg)
	}
	if per != nil {
		t.Fatalf("k10temp produced per-core temps: %v", per)
	}
}
