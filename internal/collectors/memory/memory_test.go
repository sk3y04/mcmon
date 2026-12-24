package memory

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestMeminfoComposition(t *testing.T) {
	proc := t.TempDir()
	put(t, filepath.Join(proc, "meminfo"), fixture(t, "proc/meminfo"))
	c := New(Options{ProcRoot: proc, SysRoot: t.TempDir()})
	s, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	const k = 1024
	cases := []struct {
		name string
		got  uint64
		want uint64
	}{
		{"total", s.Total, 16000000 * k},
		{"available", s.Available, 9000000 * k},
		{"free", s.Free, 2000000 * k},
		{"used", s.Used, 7000000 * k},
		{"modified", s.Modified, 100000 * k},
		{"standby", s.Standby, 6900000 * k},
		{"swap_used", s.SwapUsed, 1000000 * k},
		{"hugepages_total", s.HugePagesTotal, 16},
		{"hugepages_free", s.HugePagesFree, 12},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
	if s.ARCUsed.OK {
		t.Errorf("no arcstats fixture: ARC must stay absent")
	}
}

func TestAvailGreaterThanTotal(t *testing.T) {
	proc := t.TempDir()
	put(t, filepath.Join(proc, "meminfo"), fixture(t, "proc/meminfo_avail_gt_total"))
	c := New(Options{ProcRoot: proc, SysRoot: t.TempDir()})
	s, _ := c.Collect(context.Background(), time.Unix(0, 0))
	if s.Available != s.Free {
		t.Errorf("available must fall back to MemFree: %d vs %d", s.Available, s.Free)
	}
	if s.Used != 14000000*1024 {
		t.Errorf("used = %d", s.Used)
	}
}

func TestMissingMemAvailable(t *testing.T) {
	proc := t.TempDir()
	put(t, filepath.Join(proc, "meminfo"), []byte("MemTotal: 1000 kB\nMemFree: 400 kB\n"))
	c := New(Options{ProcRoot: proc, SysRoot: t.TempDir()})
	s, _ := c.Collect(context.Background(), time.Unix(0, 0))
	if s.Used != 600*1024 {
		t.Errorf("used = %d", s.Used)
	}
	if len(c.TakeWarnings()) == 0 {
		t.Error("expected a warning about MemAvailable")
	}
}

func TestZramAndARC(t *testing.T) {
	proc := t.TempDir()
	sys := t.TempDir()
	put(t, filepath.Join(proc, "meminfo"), fixture(t, "proc/meminfo"))
	put(t, filepath.Join(sys, "block", "zram0", "mm_stat"),
		[]byte("1000 400 300 0 0 0 0 0 0 0 0\n"))
	put(t, filepath.Join(sys, "block", "zram1", "mm_stat"),
		[]byte("100 50 20 0 0 0 0 0 0 0 0\n"))
	put(t, filepath.Join(proc, "spl", "kstat", "zfs", "arcstats"),
		[]byte("13 1 0x01 128 8 1\nname type data\nsize 4 1000000\nc_min 4 400000\n"))

	c := New(Options{ProcRoot: proc, SysRoot: sys})
	s, _ := c.Collect(context.Background(), time.Unix(0, 0))
	if s.ZramOrig != 1100 || s.ZramCompr != 450 {
		t.Errorf("zram orig=%d compr=%d", s.ZramOrig, s.ZramCompr)
	}
	if !s.ARCUsed.OK || s.ARCUsed.V != 600000 {
		t.Errorf("arc = %v", s.ARCUsed)
	}
	// ARC is added to free and available before the composition formulas.
	if s.Free != 2000000*1024+600000 {
		t.Errorf("free = %d", s.Free)
	}
	if s.Used != 16000000*1024-(9000000*1024+600000) {
		t.Errorf("used = %d", s.Used)
	}
}

func TestMissingMeminfoDegrades(t *testing.T) {
	c := New(Options{ProcRoot: t.TempDir(), SysRoot: t.TempDir()})
	s, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatalf("missing meminfo must not be fatal: %v", err)
	}
	if s.Total != 0 {
		t.Errorf("total = %d", s.Total)
	}
	if len(c.TakeWarnings()) == 0 {
		t.Error("expected a warning")
	}
}

func TestLiveMemory(t *testing.T) {
	if _, err := os.Stat("/proc/meminfo"); err != nil {
		t.Skip("no /proc/meminfo")
	}
	c := New(Options{})
	s, err := c.Collect(context.Background(), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if s.Total == 0 || s.Used > s.Total {
		t.Fatalf("implausible memory sample: %+v", s)
	}
}
