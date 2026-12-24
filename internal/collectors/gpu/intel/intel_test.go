package intel

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fixtureSys = "../../../testdata/sys"

func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		return os.WriteFile(out, b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"amdgpu", "xe", "i915"} {
		_ = os.MkdirAll(filepath.Join(dst, "bus", "pci", "drivers", d), 0o755)
	}
	for _, c := range []struct{ card, drv string }{
		{"card0", "amdgpu"}, {"card1", "xe"}, {"card2", "i915"},
	} {
		link := filepath.Join(dst, "class", "drm", c.card, "device", "driver")
		_ = os.Remove(link)
		if err := os.Symlink("../../../../bus/pci/drivers/"+c.drv, link); err != nil {
			t.Fatal(err)
		}
	}
	return dst
}

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiscover(t *testing.T) {
	c := NewWithOptions(Options{SysRoot: fixtureSys})
	devs, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 2 {
		t.Fatalf("devices = %d", len(devs))
	}
	if devs[0].ID != "0000:03:00.0" || devs[0].Driver != "xe" || devs[0].Vendor != "intel" {
		t.Errorf("xe device = %+v", devs[0])
	}
	if devs[1].ID != "0000:04:00.0" || devs[1].Driver != "i915" {
		t.Errorf("i915 device = %+v", devs[1])
	}
	if devs[0].Integrated || devs[1].Integrated {
		t.Error("discrete Arc cards must not be integrated")
	}
}

func TestXeSampleAndPower(t *testing.T) {
	sys := copyTree(t, fixtureSys)
	hw := filepath.Join(sys, "class", "drm", "card1", "device", "hwmon", "hwmon5")
	put(t, filepath.Join(hw, "energy1_input"), "1000000000\n")

	c := NewWithOptions(Options{SysRoot: sys})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	first, err := c.SampleDevices(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	d := first[0]
	near(t, "clock", d.ClockMHz.V, 2400)
	near(t, "max clock", d.MaxClockMHz.V, 2850)
	near(t, "temp", d.TempC.V, 55)
	near(t, "fan rpm", d.FanRPM.V, 900)
	if d.FanPct.OK {
		t.Errorf("Intel exposes no fan percentage: %v", d.FanPct)
	}
	near(t, "max power", d.MaxPowerW.V, 160)
	if d.PowerW.OK {
		t.Fatalf("first energy sample must be null, got %v", d.PowerW)
	}

	put(t, filepath.Join(hw, "energy1_input"), "1080000000\n")
	second, _ := c.SampleDevices(ctx, t0.Add(time.Second))
	near(t, "power", second[0].PowerW.V, 80)

	// Counter going backwards: skip the sample, rebase, stay null.
	put(t, filepath.Join(hw, "energy1_input"), "5\n")
	third, _ := c.SampleDevices(ctx, t0.Add(2*time.Second))
	if third[0].PowerW.OK {
		t.Fatalf("backwards counter must yield null, got %v", third[0].PowerW)
	}
}

func TestI915Sample(t *testing.T) {
	c := NewWithOptions(Options{SysRoot: fixtureSys})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	dyn, err := c.SampleDevices(context.Background(), time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	d := dyn[1]
	if d.ID != "0000:04:00.0" {
		t.Fatalf("id = %s", d.ID)
	}
	near(t, "clock", d.ClockMHz.V, 1100)
	near(t, "max clock", d.MaxClockMHz.V, 1300)
	near(t, "mem clock", d.MemClockMHz.V, 2667)
	near(t, "temp", d.TempC.V, 48)
	near(t, "power limit", d.MaxPowerW.V, 30)
}

func TestPowerLimitOrder(t *testing.T) {
	hw := t.TempDir()
	put(t, filepath.Join(hw, "power1_max"), "0\n") // disabled
	put(t, filepath.Join(hw, "power2_max"), "50000000\n")
	if v := powerLimit(hw); v.V != 50 {
		t.Fatalf("power2_max = %v", v)
	}
	put(t, filepath.Join(hw, "power2_max"), "0\n")
	put(t, filepath.Join(hw, "power1_cap"), "120000000\n")
	if v := powerLimit(hw); v.V != 120 {
		t.Fatalf("power1_cap = %v", v)
	}
}

func TestMemoryFallbackWarning(t *testing.T) {
	c := NewWithOptions(Options{SysRoot: fixtureSys})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	dyn, _ := c.SampleDevices(context.Background(), time.Unix(1000, 0))
	if dyn[0].VRAMUsed.OK {
		// Only possible when the host really exposes a xe card node; nothing to
		// assert then.
		t.Skip("host exposes a usable xe card node")
	}
	w := strings.Join(c.TakeWarnings(), " ")
	if !strings.Contains(w, "vram_used_from_fdinfo") {
		t.Errorf("warnings = %q", w)
	}
}

func TestAbsentVendor(t *testing.T) {
	c := NewWithOptions(Options{SysRoot: t.TempDir()})
	if _, err := c.Discover(context.Background()); err == nil {
		t.Fatal("an empty sysfs tree must report the vendor as absent")
	}
}

// TestRediscoverKeepsPMUState pins the PMU lifecycle: re-discovery every 30 s
// must not re-prime (and briefly lose) the busy counters, and a disappeared
// device must release its perf fds instead of leaking them.
func TestRediscoverKeepsPMUState(t *testing.T) {
	const pdev = "0000:03:00.0"
	sys := copyTree(t, fixtureSys)
	dir := filepath.Join(sys, "bus", "event_source", "devices", pmuDirName(pdev))
	put(t, filepath.Join(dir, "type"), "22\n")
	put(t, filepath.Join(dir, "events", "engine-active-ticks"), "event=0x02\n")
	put(t, filepath.Join(dir, "events", "engine-total-ticks"), "event=0x03\n")

	seqs := map[int][]uint64{
		100: {1000, 1500, 1600},
		101: {10000, 11000, 12000},
		102: {0, 0, 0}, 103: {0, 0, 0},
	}
	attrs, restore := mockPerf(t, seqs)
	defer restore()
	closes := 0
	origClose := perf.close
	perf.close = func(fd int) error { closes++; return origClose(fd) }
	defer func() { perf.close = origClose }()

	c := NewWithOptions(Options{SysRoot: sys})
	ctx := context.Background()
	if _, err := c.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	t0 := time.Unix(1000, 0)
	if _, err := c.SampleDevices(ctx, t0); err != nil { // prime
		t.Fatal(err)
	}
	if d, _ := c.SampleDevices(ctx, t0.Add(time.Second)); !d[0].UtilizationPct.OK {
		t.Fatalf("first interval util = %+v", d[0].UtilizationPct)
	}
	if len(*attrs) != 4 {
		t.Fatalf("perf opens = %d, want 4", len(*attrs))
	}
	// Re-discover the same device: the open counters and their baseline are
	// kept, so no new perf_event_open and the next interval is still valid.
	if _, err := c.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	got, _ := c.SampleDevices(ctx, t0.Add(2*time.Second))
	if !got[0].UtilizationPct.OK || len(*attrs) != 4 {
		t.Fatalf("after re-discovery util=%+v opens=%d", got[0].UtilizationPct, len(*attrs))
	}
	// Hot-unplug: the second card vanishes and the first keeps its counters.
	put(t, filepath.Join(sys, "class", "drm", "card1", "device", "enable"), "0\n")
	if _, err := c.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	if closes != 4 {
		t.Fatalf("removed device closed %d perf fds, want 4", closes)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}
