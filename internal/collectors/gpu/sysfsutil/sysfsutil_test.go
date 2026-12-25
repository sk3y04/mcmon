package sysfsutil

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sk3y04/mcmon/internal/models"
)

const fixtureSys = "../../../testdata/sys"

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEnumerateDRM(t *testing.T) {
	devs, err := EnumerateDRM(fixtureSys)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 3 {
		t.Fatalf("devices = %d", len(devs))
	}
	want := []struct {
		pdev, driver string
		vendor       uint16
		render       string
	}{
		{"0000:0a:00.0", "amdgpu", 0x1002, "/dev/dri/renderD128"},
		{"0000:03:00.0", "xe", 0x8086, "/dev/dri/renderD129"},
		{"0000:04:00.0", "i915", 0x8086, "/dev/dri/renderD130"},
	}
	for i, w := range want {
		d := devs[i]
		if d.PDev != w.pdev || d.Driver != w.driver || d.VendorID != w.vendor {
			t.Errorf("dev %d = %+v", i, d)
		}
		if d.RenderNode.Or("") != w.render {
			t.Errorf("dev %d render = %v", i, d.RenderNode)
		}
		if !d.Enable {
			t.Errorf("dev %d should be enabled", i)
		}
	}
}

func TestEnumerateDRMSkipsConnectors(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "class", "drm", "card0", "device", "uevent"), "PCI_SLOT_NAME=0000:00:02.0\n")
	put(t, filepath.Join(root, "class", "drm", "card0-DP-1", "status"), "connected\n")
	put(t, filepath.Join(root, "class", "drm", "renderD128"), "")
	devs, err := EnumerateDRM(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].CardName != "card0" {
		t.Fatalf("devs = %+v", devs)
	}
}

func TestPCIGen(t *testing.T) {
	cases := map[string]int{
		"2.5 GT/s PCIe": 1, "5.0 GT/s PCIe": 2, "8.0 GT/s PCIe": 3,
		"16.0 GT/s PCIe": 4, "32.0 GT/s PCIe": 5, "64.0 GT/s PCIe": 6,
	}
	for in, want := range cases {
		got := GenFromSpeed(models.Some(in))
		if !got.OK || got.V != want {
			t.Errorf("%q -> %v, want %d", in, got, want)
		}
	}
	if GenFromSpeed(models.Some("unknown")).OK {
		t.Error("unknown speed must be absent")
	}
	if GenFromSpeed(models.None[string]()).OK {
		t.Error("absent speed must be absent")
	}
}

func TestPCIeLinkMinOverBridges(t *testing.T) {
	root := t.TempDir()
	br := filepath.Join(root, "bus", "pci", "devices", "0000:00:01.1")
	ep := filepath.Join(br, "0000:0a:00.0")
	put(t, filepath.Join(br, "current_link_speed"), "8.0 GT/s PCIe\n")
	put(t, filepath.Join(br, "current_link_width"), "8\n")
	put(t, filepath.Join(br, "max_link_speed"), "32.0 GT/s PCIe\n")
	put(t, filepath.Join(br, "max_link_width"), "16\n")
	if err := os.MkdirAll(filepath.Join(root, "bus", "pci", "drivers", "pcieport"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../drivers/pcieport", filepath.Join(br, "driver")); err != nil {
		t.Fatal(err)
	}
	// Real sysfs exposes the endpoint as a symlink under bus/pci/devices.
	if err := os.Symlink(filepath.Join("0000:00:01.1", "0000:0a:00.0"),
		filepath.Join(root, "bus", "pci", "devices", "0000:0a:00.0")); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(ep, "current_link_speed"), "16.0 GT/s PCIe\n")
	put(t, filepath.Join(ep, "current_link_width"), "16\n")

	got := PCIeLink(root, "0000:0a:00.0")
	if got.CurGen.V != 3 || got.CurWidth.V != 8 {
		t.Fatalf("current link = %+v", got)
	}
	if got.MaxGen.V != 5 || got.MaxWidth.V != 16 {
		t.Fatalf("max link = %+v", got)
	}
}

func TestPCIeLinkDiscardsContradictoryMaxima(t *testing.T) {
	root := t.TempDir()
	br := filepath.Join(root, "bus", "pci", "devices", "0000:00:01.1")
	ep := filepath.Join(br, "0000:0a:00.0")
	put(t, filepath.Join(br, "current_link_speed"), "8.0 GT/s PCIe\n")
	put(t, filepath.Join(br, "current_link_width"), "8\n")
	put(t, filepath.Join(br, "max_link_speed"), "2.5 GT/s PCIe\n") // broken: below current
	put(t, filepath.Join(br, "max_link_width"), "1\n")
	if err := os.MkdirAll(filepath.Join(root, "bus", "pci", "drivers", "pcieport"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(ep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../drivers/pcieport", filepath.Join(br, "driver")); err != nil {
		t.Fatal(err)
	}
	// Real sysfs exposes the endpoint as a symlink under bus/pci/devices.
	if err := os.Symlink(filepath.Join("0000:00:01.1", "0000:0a:00.0"),
		filepath.Join(root, "bus", "pci", "devices", "0000:0a:00.0")); err != nil {
		t.Fatal(err)
	}
	got := PCIeLink(root, "0000:0a:00.0")
	if got.MaxGen.OK || got.MaxWidth.OK {
		t.Fatalf("both maxima must be discarded: %+v", got)
	}
	if got.CurGen.V != 3 {
		t.Fatalf("current gen = %v", got.CurGen)
	}
}

func TestPCIeLinkSkipsOnCardSwitch(t *testing.T) {
	root := t.TempDir()
	// 0000:42:01.0 is the on-card switch: it reports 1x gen1 to the GPU.
	sw := filepath.Join(root, "bus", "pci", "devices", "0000:00:02.0", "0000:42:01.0")
	ep := filepath.Join(sw, "0000:43:00.0")
	host := filepath.Join(root, "bus", "pci", "devices", "0000:00:02.0")
	put(t, filepath.Join(host, "current_link_speed"), "16.0 GT/s PCIe\n")
	put(t, filepath.Join(host, "current_link_width"), "8\n")
	put(t, filepath.Join(host, "max_link_speed"), "32.0 GT/s PCIe\n")
	put(t, filepath.Join(host, "max_link_width"), "8\n")
	put(t, filepath.Join(sw, "current_link_speed"), "2.5 GT/s PCIe\n")
	put(t, filepath.Join(sw, "current_link_width"), "1\n")
	put(t, filepath.Join(sw, "max_link_speed"), "2.5 GT/s PCIe\n")
	put(t, filepath.Join(sw, "max_link_width"), "1\n")
	if err := os.MkdirAll(filepath.Join(root, "bus", "pci", "drivers", "pcieport"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{host, sw} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink("../../../drivers/pcieport", filepath.Join(d, "driver")); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(ep, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("0000:00:02.0", "0000:42:01.0", "0000:43:00.0"),
		filepath.Join(root, "bus", "pci", "devices", "0000:43:00.0")); err != nil {
		t.Fatal(err)
	}
	got := PCIeLink(root, "0000:43:00.0")
	if got.CurGen.V != 4 || got.CurWidth.V != 8 {
		t.Fatalf("current = %+v", got)
	}
	if got.MaxGen.V != 5 || got.MaxWidth.V != 8 {
		t.Fatalf("max = %+v", got)
	}
}

func TestFindHwmonByName(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "hwmon", "hwmon7", "name"), "xe\n")
	put(t, filepath.Join(root, "hwmon", "hwmon3", "name"), "amdgpu\n")
	if d, ok := FindHwmon(root, "amdgpu"); !ok || filepath.Base(d) != "hwmon3" {
		t.Fatalf("amdgpu hwmon = %q %v", d, ok)
	}
	if _, ok := FindHwmon(root, "i915"); ok {
		t.Fatal("i915 hwmon must be absent")
	}
}

func TestHwmonTempPreference(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "temp1_input"), "61000\n")
	put(t, filepath.Join(root, "temp1_label"), "edge\n")
	put(t, filepath.Join(root, "temp2_input"), "72000\n")
	put(t, filepath.Join(root, "temp2_label"), "junction\n")
	if v := HwmonTemp(root); v.V != 61 {
		t.Fatalf("edge preferred: %v", v)
	}
	// Without `edge`, junction wins over an unlabelled sensor.
	put(t, filepath.Join(root, "temp1_label"), "mem\n")
	put(t, filepath.Join(root, "temp3_input"), "50000\n")
	if v := HwmonTemp(root); v.V != 72 {
		t.Fatalf("junction preferred: %v", v)
	}
}

func TestLookupNameFallsBack(t *testing.T) {
	if got := LookupName(0x1002, 0xffff); got != "AMD GPU ffff" {
		t.Errorf("amd fallback = %q", got)
	}
	if got := LookupName(0x10de, 0xffff); got != "NVIDIA GPU ffff" {
		t.Errorf("nvidia fallback = %q", got)
	}
	if got := LookupName(0x8086, 0xffff); got != "Intel GPU ffff" {
		t.Errorf("intel fallback = %q", got)
	}
}

func TestDRMRankingHelpers(t *testing.T) {
	root := t.TempDir()
	drmDir := filepath.Join(root, "class", "drm")
	put(t, filepath.Join(drmDir, "card2", "device", "uevent"), "PCI_SLOT_NAME=0000:02:00.0\n")
	put(t, filepath.Join(drmDir, "card2", "device", "boot_vga"), "0\n")
	put(t, filepath.Join(drmDir, "card2-DP-1", "status"), "disconnected\n")

	put(t, filepath.Join(drmDir, "card10", "device", "uevent"), "PCI_SLOT_NAME=0000:0a:00.0\n")
	put(t, filepath.Join(drmDir, "card10", "device", "boot_vga"), "1\n")
	put(t, filepath.Join(drmDir, "card10-DP-1", "status"), "connected\n")

	put(t, filepath.Join(root, "bus", "pci", "devices", "0000:03:00.0", "boot_vga"), "1\n")

	devs, err := EnumerateDRM(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 2 || devs[0].CardName != "card2" || devs[1].CardName != "card10" {
		t.Fatalf("numeric card ordering failed: %+v", devs)
	}

	conn := ConnectedDRMCards(drmDir)
	if conn["card2"] || !conn["card10"] {
		t.Fatalf("connected = %v, want card2=false card10=true", conn)
	}
	if BootVGA(filepath.Join(drmDir, "card2"), root, "0000:02:00.0") {
		t.Error("card2 must not be boot_vga")
	}
	if !BootVGA(filepath.Join(drmDir, "card10", "device"), root, "0000:0a:00.0") {
		t.Error("card10/device must normalize and report boot_vga=true")
	}
	if !BootVGA("", root, "0000:03:00.0") {
		t.Error("PCI fallback must report boot_vga=true")
	}
	if idx, ok := CardIndex(filepath.Join(drmDir, "card10", "device")); !ok || idx != 10 {
		t.Fatalf("CardIndex = %d %v, want 10 true", idx, ok)
	}
	if _, ok := CardIndex("renderD128"); ok {
		t.Fatal("render node must not parse as card index")
	}
}
