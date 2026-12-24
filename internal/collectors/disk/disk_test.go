package disk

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

// mkSys copies the sys fixture tree (including the ignored block devices).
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

func find(t *testing.T, ds []models.DiskSnapshot, id string) models.DiskSnapshot {
	t.Helper()
	for _, d := range ds {
		if d.ID == id {
			return d
		}
	}
	t.Fatalf("device %s not in output (%d entries)", id, len(ds))
	return models.DiskSnapshot{}
}

func TestDiskRates(t *testing.T) {
	sys := mkSys(t)
	proc := t.TempDir()
	put(t, filepath.Join(proc, "self", "mountinfo"), fixture(t, "proc/self/mountinfo"))
	stat := filepath.Join(sys, "block", "nvme0n1", "stat")
	put(t, stat, fixture(t, "sys/block/nvme0n1/stat_t0"))

	c := New(Options{ProcRoot: proc, SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	first, err := c.Collect(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 {
		t.Fatalf("ignored devices leaked: %v", ids(first))
	}
	d := first[0]
	if d.ID != "nvme0n1" {
		t.Fatalf("id = %s", d.ID)
	}
	if d.ReadBps != 0 || d.WriteBps != 0 || d.BusyPct != 0 {
		t.Fatalf("first sample must be 0: %+v", d)
	}
	if d.CapacityBytes.V != 2000409*512 {
		t.Errorf("capacity = %v", d.CapacityBytes)
	}
	if d.Kind != "nvme" {
		t.Errorf("kind = %s", d.Kind)
	}
	if d.Model.V != "Samsung SSD 990 PRO 2TB" {
		t.Errorf("model = %q", d.Model.V)
	}
	if len(d.Mounts) != 2 || d.Mounts[0] != "/" || d.Mounts[1] != "/home" {
		t.Errorf("mounts = %v", d.Mounts)
	}
	if d.ReadTotal != 2000*512 || d.WriteTotal != 4000*512 {
		t.Errorf("totals = %d %d", d.ReadTotal, d.WriteTotal)
	}

	put(t, stat, fixture(t, "sys/block/nvme0n1/stat_t1"))
	second, _ := c.Collect(ctx, t0.Add(time.Second))
	if len(second) != 1 {
		t.Fatalf("entries = %d", len(second))
	}
	d = second[0]
	near(t, "read_bps", d.ReadBps, 1024000)
	near(t, "write_bps", d.WriteBps, 4096000)
	near(t, "busy", d.BusyPct, 50)
	near(t, "response", d.ResponseMs, 1.0)
}

func TestCounterReset(t *testing.T) {
	sys := mkSys(t)
	stat := filepath.Join(sys, "block", "nvme0n1", "stat")
	put(t, stat, fixture(t, "sys/block/nvme0n1/stat_t1"))
	c := New(Options{ProcRoot: t.TempDir(), SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(ctx, t0); err != nil {
		t.Fatal(err)
	}
	put(t, stat, []byte("0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n"))
	ds, _ := c.Collect(ctx, t0.Add(time.Second))
	d := find(t, ds, "nvme0n1")
	if d.ReadBps != 0 || d.WriteBps != 0 || d.BusyPct != 0 {
		t.Fatalf("reset counters must yield 0: %+v", d)
	}
}

func TestMissingBlockDirDegrades(t *testing.T) {
	c := New(Options{ProcRoot: t.TempDir(), SysRoot: t.TempDir()})
	ds, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatalf("missing /sys/block must not be fatal: %v", err)
	}
	if len(ds) != 0 {
		t.Fatalf("entries = %d", len(ds))
	}
	if len(c.TakeWarnings()) == 0 {
		t.Error("expected a warning")
	}
}

func TestIgnoredPrefixes(t *testing.T) {
	for _, name := range []string{"loop0", "loop15", "ram0", "zram0", "fd0", "md0", "md127", "dm-0", "zd0"} {
		if !isIgnored(name) {
			t.Errorf("%s should be ignored", name)
		}
	}
	for _, name := range []string{"nvme0n1", "sda", "sdb1", "mmcblk0", "sr0", "vda"} {
		if isIgnored(name) {
			t.Errorf("%s should not be ignored", name)
		}
	}
}

func TestLiveDisks(t *testing.T) {
	if _, err := os.Stat("/sys/block"); err != nil {
		t.Skip("no /sys/block")
	}
	c := New(Options{})
	if _, err := c.Collect(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
}

func ids(ds []models.DiskSnapshot) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.ID
	}
	return out
}
