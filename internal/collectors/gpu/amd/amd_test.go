package amd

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
	// Preserve the driver symlinks the copy above dropped as dangling files.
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

func TestDiscoverAndSample(t *testing.T) {
	c := NewWithOptions(Options{SysRoot: fixtureSys})
	devs, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 {
		t.Fatalf("devices = %d", len(devs))
	}
	st := devs[0]
	if st.ID != "0000:0a:00.0" || st.Vendor != "amd" || st.Driver != "amdgpu" {
		t.Fatalf("static = %+v", st)
	}
	if st.Name == "" {
		t.Error("name must never be empty")
	}
	if st.Integrated {
		t.Error("a 25 GiB dGPU must not be integrated")
	}
	if id, integrated, ok := c.DeviceByPDev("0000:0A:00.0"); !ok || id != "0000:0a:00.0" || integrated {
		t.Errorf("DeviceByPDev = %q %v %v", id, integrated, ok)
	}

	dyn, err := c.SampleDevices(context.Background(), time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(dyn) != 1 {
		t.Fatalf("dynamic = %d", len(dyn))
	}
	d := dyn[0]
	if d.UtilizationPct.V != 37 || d.UtilizationSrc != "device" {
		t.Errorf("util = %v %q", d.UtilizationPct, d.UtilizationSrc)
	}
	if d.VRAMTotal.V != 25753026560 || d.VRAMUsed.V != 1073741824 {
		t.Errorf("vram = %v/%v", d.VRAMUsed, d.VRAMTotal)
	}
	if d.GTTTotal.V != 33554432000 || d.GTTUsed.V != 268435456 {
		t.Errorf("gtt = %v/%v", d.GTTUsed, d.GTTTotal)
	}
	near(t, "clock", d.ClockMHz.V, 2500)
	near(t, "max clock", d.MaxClockMHz.V, 2500)
	near(t, "mem clock", d.MemClockMHz.V, 1249)
	near(t, "max mem clock", d.MaxMemClockMHz.V, 1249)
	near(t, "temp", d.TempC.V, 61)
	near(t, "power", d.PowerW.V, 180)
	near(t, "max power", d.MaxPowerW.V, 300)
	near(t, "fan pct", d.FanPct.V, 128.0/255.0*100)
	near(t, "fan rpm", d.FanRPM.V, 1500)
	if len(c.Bindings()["0000:0a:00.0"]) == 0 {
		t.Error("bindings must list the files actually probed")
	}
}

func TestNoHwmonDegrades(t *testing.T) {
	sys := copyTree(t, fixtureSys)
	if err := os.RemoveAll(filepath.Join(sys, "class", "drm", "card0", "device", "hwmon")); err != nil {
		t.Fatal(err)
	}
	c := NewWithOptions(Options{SysRoot: sys})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	dyn, err := c.SampleDevices(context.Background(), time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	d := dyn[0]
	if d.UtilizationPct.V != 37 || d.VRAMUsed.V != 1073741824 {
		t.Errorf("device counters must still work: %+v", d)
	}
	if d.TempC.OK || d.PowerW.OK || d.FanPct.OK || d.FanRPM.OK || d.MaxPowerW.OK {
		t.Errorf("hwmon fields must be null: %+v", d)
	}
	near(t, "clock from pp_dpm", d.ClockMHz.V, 2500)
	near(t, "mem clock from pp_dpm", d.MemClockMHz.V, 1249)
	w := strings.Join(c.TakeWarnings(), " ")
	if !strings.Contains(w, "no hwmon") {
		t.Errorf("warnings = %q", w)
	}
}

func TestAbsentVendor(t *testing.T) {
	c := NewWithOptions(Options{SysRoot: t.TempDir()})
	if _, err := c.Discover(context.Background()); err == nil {
		t.Fatal("an empty sysfs tree must report the vendor as absent")
	}
}
