package process

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/models"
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

// mkProc builds a fake /proc with 8 CPUs and three processes.
func mkProc(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	var stat []byte
	stat = append(stat, []byte("cpu  0 0 0 0 0 0 0 0 0 0\n")...)
	for i := range 8 {
		stat = append(stat, []byte("cpu"+string(rune('0'+i))+" 0 0 0 0 0 0 0 0 0 0\n")...)
	}
	put(t, filepath.Join(root, "stat"), stat)
	for _, f := range []string{"4242/stat", "4242/status", "4242/io", "4242/cmdline", "4242/maps",
		"4243/stat", "4243/status", "4243/io", "4243/maps",
		"4244/stat", "4244/status", "4244/maps"} {
		put(t, filepath.Join(root, f), fixture(t, "proc/"+f))
	}
	for _, d := range []string{"4242/task/4242", "4242/task/4243", "4243/task/4243", "4244/task/4244"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestParseStat(t *testing.T) {
	si, ok := parseStat(fixture(t, "proc/4242/stat"))
	if !ok {
		t.Fatal("parse failed")
	}
	if si.pid != 4242 || si.comm != "a b) c" {
		t.Fatalf("pid/comm = %d %q", si.pid, si.comm)
	}
	if si.state != models.StateSleeping || si.ppid != 1 {
		t.Errorf("state/ppid = %v %d", si.state, si.ppid)
	}
	if si.utime != 150 || si.stime != 50 || si.starttime != 12345 {
		t.Errorf("times = %d %d %d", si.utime, si.stime, si.starttime)
	}
}

func TestStateLetters(t *testing.T) {
	cases := map[byte]models.ProcState{
		'R': models.StateRunning, 'S': models.StateSleeping, 'D': models.StateDiskSleep,
		'Z': models.StateZombie, 'T': models.StateStopped, 't': models.StateTracing,
		'X': models.StateDead, 'x': models.StateDead, 'K': models.StateWakeKill,
		'W': models.StateWaking, 'P': models.StateParked, '?': models.StateUnknown,
	}
	for c, want := range cases {
		if got := stateFromLetter(c); got != want {
			t.Errorf("%c -> %v, want %v", c, got, want)
		}
	}
}

func TestHybridPSSCPUAndDisk(t *testing.T) {
	proc := mkProc(t)
	c := New(Options{ProcRoot: proc, CPUScale: "machine"})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)

	first, err := c.Collect(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	p := first[4242]
	if p == nil {
		t.Fatal("pid 4242 missing")
	}
	if p.Valid || p.Usage.CPUPct != 0 {
		t.Errorf("first sight must be invalid with cpu 0: %+v", p)
	}
	if p.Name != "a b) c" || p.State != models.StateSleeping || p.Parent != 1 {
		t.Errorf("identity = %+v", p)
	}
	if p.TaskCount != 2 {
		t.Errorf("task count = %d", p.TaskCount)
	}
	if len(p.Cmd) != 3 || p.Cmd[0] != "myapp" || p.Cmd[2] != "value" {
		t.Errorf("cmd = %v", p.Cmd)
	}
	// RssAnon 100 MiB + RssShmem 0 + RssFile 40 MiB / share 2 = 120 MiB.
	if p.Usage.MemoryBytes != 120<<20 {
		t.Errorf("memory = %d, want %d", p.Usage.MemoryBytes, uint64(120)<<20)
	}
	if p.Usage.SwapBytes != 1<<20 {
		t.Errorf("swap = %d", p.Usage.SwapBytes)
	}
	if len(first[4242].Children) != 1 || first[4242].Children[0] != 4243 {
		t.Errorf("children = %v", first[4242].Children)
	}

	put(t, filepath.Join(proc, "4242", "stat"), fixture(t, "proc/4242/stat_t1"))
	put(t, filepath.Join(proc, "4242", "io"), []byte("read_bytes: 3145728\nwrite_bytes: 2097152\n"))
	second, _ := c.Collect(ctx, t0.Add(time.Second))
	p = second[4242]
	if !p.Valid {
		t.Fatal("second sample must be valid")
	}
	// Δ50 jiffies = 500 ms of CPU over 1 s = 50 % of one core; /8 CPUs = 6.25.
	near(t, "machine cpu", p.Usage.CPUPct, 6.25)
	// Δread 2 MiB over 1 s.
	near(t, "disk", p.Usage.DiskBps, float64(2<<20))
}

func TestCPUScaleCore(t *testing.T) {
	proc := mkProc(t)
	c := New(Options{ProcRoot: proc, CPUScale: "core"})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(ctx, t0); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(proc, "4242", "stat"), fixture(t, "proc/4242/stat_t1"))
	procs, _ := c.Collect(ctx, t0.Add(time.Second))
	near(t, "core cpu", procs[4242].Usage.CPUPct, 50)
}

func TestPIDReuseResetsBaseline(t *testing.T) {
	proc := mkProc(t)
	c := New(Options{ProcRoot: proc})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(ctx, t0); err != nil {
		t.Fatal(err)
	}
	// Same PID, different starttime: a new process re-used the number.
	reused := []byte("4242 (new) S 1 4242 4242 0 -1 4194560 100 0 0 0 900 100 0 0 20 0 1 0 99999 1000000 250 0 0 0 0 0 0 0 0 0 0 0 0 17 3 0 0 0 0 0\n")
	put(t, filepath.Join(proc, "4242", "stat"), reused)
	procs, _ := c.Collect(ctx, t0.Add(time.Second))
	p := procs[4242]
	if p.Valid || p.Usage.CPUPct != 0 {
		t.Fatalf("reused PID must restart its baseline: %+v", p)
	}
	if p.StartTicks != 99999 {
		t.Errorf("start ticks = %d", p.StartTicks)
	}
}

func TestStatmFallback(t *testing.T) {
	proc := t.TempDir()
	put(t, filepath.Join(proc, "stat"), []byte("cpu  0 0 0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0 0 0\n"))
	put(t, filepath.Join(proc, "7", "stat"), []byte("7 (nostatus) S 1 7 7 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 1 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"))
	put(t, filepath.Join(proc, "7", "statm"), []byte("100 42 0 0 0 0 0\n"))
	c := New(Options{ProcRoot: proc})
	procs, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	want := uint64(42) * uint64(os.Getpagesize())
	if procs[7].Usage.MemoryBytes != want {
		t.Fatalf("statm fallback = %d, want %d", procs[7].Usage.MemoryBytes, want)
	}
	if procs[7].Usage.SwapBytes != 0 {
		t.Errorf("swap must be 0 without status")
	}
}

func TestScanShares(t *testing.T) {
	proc := mkProc(t)
	share := scanShares(context.Background(), proc, []uint32{4242, 4243, 4244})
	near(t, "4242 share", share[4242], 2.0)
	near(t, "4243 share", share[4243], 3.0)
}

func TestParseMapsSkipsSpecialPaths(t *testing.T) {
	m := parseMaps(fixture(t, "proc/4242/maps"))
	if len(m) != 2 {
		t.Fatalf("mappings = %d, want A and B only", len(m))
	}
	if m[0].path != "/opt/A.so" || m[0].size != 30<<20 {
		t.Errorf("first mapping = %+v", m[0])
	}
}

func TestMissingProcDegrades(t *testing.T) {
	c := New(Options{ProcRoot: filepath.Join(t.TempDir(), "nope")})
	procs, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatalf("missing proc must not be fatal: %v", err)
	}
	if len(procs) != 0 {
		t.Fatalf("procs = %d", len(procs))
	}
	if len(c.TakeWarnings()) == 0 {
		t.Error("expected a warning")
	}
}

// TestDiskBpsAcrossRotation is the regression test for the io-rotation rate
// bug: the byte delta spans memRotate ticks, so the rate must divide by the
// time since the previous io READ, not the previous sample. PID 7 rotates on
// odd ticks ((7+tick)%2==0); a constant 1 MiB/s workload must read 1 MiB/s on
// every rotation tick, not 2 MiB/s.
func TestDiskBpsAcrossRotation(t *testing.T) {
	root := t.TempDir()
	put := func(rel, content string) {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("stat", "cpu  0 0 0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0 0\n")
	statLine := "7 (t) S 1 7 7 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 1 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"
	put("7/stat", statLine)
	put("7/statm", "100 42 0 0 0 0 0\n")
	put("7/io", "read_bytes: 0\nwrite_bytes: 0\n")

	c := New(Options{ProcRoot: root})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)

	if _, err := c.Collect(ctx, t0); err != nil { // tick 1: first sight, reads io (0 bytes)
		t.Fatal(err)
	}
	if _, err := c.Collect(ctx, t0.Add(time.Second)); err != nil { // tick 2: carry-forward for PID 7
		t.Fatal(err)
	}
	// tick 3: rotation tick. 2 MiB read over 2 s => 1 MiB/s.
	put("7/io", "read_bytes: 2097152\nwrite_bytes: 0\n")
	procs, _ := c.Collect(ctx, t0.Add(2*time.Second))
	near(t, "disk across rotation gap", procs[7].Usage.DiskBps, float64(1<<20))
	// tick 4: carry-forward keeps the correct rate.
	procs, _ = c.Collect(ctx, t0.Add(3*time.Second))
	near(t, "disk carried", procs[7].Usage.DiskBps, float64(1<<20))
	// tick 5: rotation again, another 2 MiB over 2 s.
	put("7/io", "read_bytes: 4194304\nwrite_bytes: 0\n")
	procs, _ = c.Collect(ctx, t0.Add(4*time.Second))
	near(t, "disk second rotation", procs[7].Usage.DiskBps, float64(1<<20))
}

func TestLiveProcesses(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc")
	}
	c := New(Options{})
	ctx := context.Background()
	first, err := c.Collect(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1100 * time.Millisecond)
	second, err := c.Collect(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(second) < 1 {
		t.Fatalf("only %d processes", len(second))
	}
	self := uint32(os.Getpid())
	p, ok := second[self]
	if !ok {
		t.Fatal("own process missing from the snapshot")
	}
	if !p.Valid {
		t.Error("own process must be valid on the second sample")
	}
	if p.Usage.CPUPct < 0 || p.Usage.CPUPct > 100 {
		t.Errorf("own cpu%% = %v", p.Usage.CPUPct)
	}
	if len(first) == 0 || len(p.Cmd) == 0 {
		t.Errorf("cmd = %v", p.Cmd)
	}
}

func TestExecveRefreshesStaticCache(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "stat"), []byte("cpu  0 0 0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "7", "stat"), []byte("7 (bash) S 1 7 7 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "7", "statm"), []byte("100 10 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "7", "cmdline"), []byte("/bin/bash\x00/usr/bin/wrapper\x00"))
	if err := os.Symlink("/bin/bash", filepath.Join(root, "7", "exe")); err != nil {
		t.Fatal(err)
	}

	c := New(Options{ProcRoot: root, Workers: 1})
	t0 := time.Unix(1000, 0)
	first, err := c.Collect(context.Background(), t0)
	if err != nil {
		t.Fatal(err)
	}
	if first[7].Exe != "/bin/bash" {
		t.Fatalf("first exe = %q, want /bin/bash", first[7].Exe)
	}

	// Simulate execve: same PID and starttime (500), new comm, cmdline, and exe.
	put(t, filepath.Join(root, "7", "stat"), []byte("7 (firefox-bin) S 1 7 7 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "7", "cmdline"), []byte("/opt/firefox/firefox-bin\x00"))
	if err := os.Remove(filepath.Join(root, "7", "exe")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/opt/firefox/firefox-bin", filepath.Join(root, "7", "exe")); err != nil {
		t.Fatal(err)
	}

	second, err := c.Collect(context.Background(), t0.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if second[7].Exe != "/opt/firefox/firefox-bin" {
		t.Fatalf("exe after execve = %q, want /opt/firefox/firefox-bin", second[7].Exe)
	}
	if len(second[7].Cmd) != 1 || second[7].Cmd[0] != "/opt/firefox/firefox-bin" {
		t.Fatalf("cmd after execve = %v", second[7].Cmd)
	}
}

func TestIODeniedCachedUntilPIDReuse(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("EACCES test needs non-root uid")
	}
	root := t.TempDir()
	put(t, filepath.Join(root, "stat"), []byte("cpu  0 0 0 0 0 0 0 0 0 0\ncpu0 0 0 0 0 0 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "8", "stat"), []byte("8 (rootd) S 1 8 8 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 500 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"))
	put(t, filepath.Join(root, "8", "statm"), []byte("100 10 0 0 0 0 0\n"))
	ioPath := filepath.Join(root, "8", "io")
	put(t, ioPath, []byte("read_bytes: 100\nwrite_bytes: 0\n"))
	if err := os.Chmod(ioPath, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ioPath, 0o644) })

	c := New(Options{ProcRoot: root, Workers: 1})
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(context.Background(), t0); err != nil {
		t.Fatal(err)
	}
	if len(c.TakeWarnings()) == 0 {
		t.Fatal("expected EACCES io warning on tick 1")
	}

	// Simulate PID reuse (new starttime) with readable io.
	if err := os.Chmod(ioPath, 0o644); err != nil {
		t.Fatal(err)
	}
	put(t, ioPath, []byte("read_bytes: 0\nwrite_bytes: 0\n"))
	put(t, filepath.Join(root, "8", "stat"), []byte("8 (userapp) S 1 8 8 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 999 0 0 0 0 0 0 0 0 0 0 0 0 0 17 0 0 0 0 0 0\n"))
	if _, err := c.Collect(context.Background(), t0.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if w := c.TakeWarnings(); len(w) != 0 {
		t.Fatalf("unexpected warnings after PID reuse: %v", w)
	}
}
