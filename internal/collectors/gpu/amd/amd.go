// Package amd implements the amdgpu collector: device metrics through sysfs and
// hwmon (no libdrm), per-process attribution through the shared fdinfo engine.
package amd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/example/mcmon/internal/models"
)

// Options configures the collector.
type Options struct {
	SysRoot string
}

type device struct {
	st      models.GPUStatic
	devDir  string
	card    string
	hwmon   string
	hasHwm  bool
	pptFile string
}

// Collector implements gpu.GPUCollector and gpu.DRMBackend for amdgpu.
type Collector struct {
	sysRoot  string
	devs     []device
	byPDev   map[string]bool
	bindings map[string][]string
	warnings []string
	warned   map[string]bool
}

// New builds an AMD collector rooted at /sys.
func New() *Collector { return NewWithOptions(Options{}) }

// NewWithOptions builds an AMD collector with custom roots.
func NewWithOptions(o Options) *Collector {
	sys := o.SysRoot
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{sysRoot: sys, byPDev: map[string]bool{}, bindings: map[string][]string{}, warned: map[string]bool{}}
}

func (*Collector) Vendor() models.Vendor { return models.VendorAMD }

// Drivers implements gpu.DRMBackend.
func (*Collector) Drivers() []string { return []string{"amdgpu"} }

// DeviceByPDev implements gpu.DRMBackend.
func (c *Collector) DeviceByPDev(pdev string) (string, bool, bool) {
	pdev = strings.ToLower(pdev)
	integrated, ok := c.byPDev[pdev]
	return pdev, integrated, ok
}

// Map implements gpu.DRMBackend.
func (*Collector) Map(rec drmfd.Record, res drmfd.Result, integrated bool) models.GPUProcessUsage {
	return drmfd.MapAMD(rec, res, integrated)
}

// Bindings returns the sysfs/hwmon files this collector actually bound.
func (c *Collector) Bindings() map[string][]string { return c.bindings }

func (c *Collector) warn(format string, args ...any) {
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

// TakeWarnings returns and clears pending warnings.
func (c *Collector) TakeWarnings() []string {
	w := c.warnings
	c.warnings = nil
	return w
}

// Discover enumerates amdgpu DRM cards.
func (c *Collector) Discover(ctx context.Context) ([]models.GPUStatic, error) {
	devs, err := sysfsutil.EnumerateDRM(c.sysRoot)
	if err != nil {
		return nil, gpu.ErrVendorAbsent
	}
	var out []models.GPUStatic
	c.devs = c.devs[:0]
	c.byPDev = map[string]bool{}
	c.bindings = map[string][]string{}
	for _, d := range devs {
		if ctx.Err() != nil {
			break
		}
		if d.Driver != "amdgpu" {
			continue
		}
		st := models.GPUStatic{
			ID:         d.PDev,
			Vendor:     models.VendorAMD,
			Driver:     "amdgpu",
			Name:       sysfsutil.LookupName(d.VendorID, d.DeviceID),
			VendorID:   d.VendorID,
			DeviceID:   d.DeviceID,
			CardPath:   models.Some(d.CardPath),
			RenderNode: d.RenderNode,
		}
		st.Integrated = isIntegrated(d.DeviceDir)
		link := sysfsutil.PCIeLink(c.sysRoot, d.PDev)
		st.MaxPCIeGen, st.MaxPCIeLanes = link.MaxGen, link.MaxWidth
		hw, ok := sysfsutil.FindHwmon(d.DeviceDir, "amdgpu")
		dev := device{st: st, devDir: d.DeviceDir, card: d.CardName, hwmon: hw, hasHwm: ok}
		c.devs = append(c.devs, dev)
		c.byPDev[d.PDev] = st.Integrated
		c.bindings[d.PDev] = c.probeBindings(d.DeviceDir, hw, ok)
		out = append(out, st)
	}
	if len(out) == 0 {
		return nil, gpu.ErrVendorAbsent
	}
	return out, nil
}

// isIntegrated applies the spec heuristic: less than 2 GiB of VRAM while GTT is
// at least 2 GiB, or boot_vga with no memory DPM table.
func isIntegrated(devDir string) bool {
	vram, okV := readUint(filepath.Join(devDir, "mem_info_vram_total"))
	gtt, okG := readUint(filepath.Join(devDir, "mem_info_gtt_total"))
	const twoGiB = 2 << 30
	if okV && okG && vram < twoGiB && gtt >= twoGiB {
		return true
	}
	if v, ok := readUint(filepath.Join(devDir, "boot_vga")); ok && v == 1 {
		if b, err := os.ReadFile(filepath.Join(devDir, "pp_dpm_mclk")); err != nil || len(strings.TrimSpace(string(b))) == 0 {
			return true
		}
	}
	return false
}

func (c *Collector) probeBindings(devDir, hwmon string, hasHw bool) []string {
	var out []string
	for _, f := range []string{"gpu_busy_percent", "mem_info_vram_total", "mem_info_vram_used",
		"mem_info_gtt_total", "mem_info_gtt_used", "pp_dpm_sclk", "pp_dpm_mclk", "pcie_bw"} {
		if _, err := os.Stat(filepath.Join(devDir, f)); err == nil {
			out = append(out, "device/"+f)
		}
	}
	if hasHw {
		entries, _ := os.ReadDir(hwmon)
		for _, e := range entries {
			out = append(out, "hwmon/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}

// SampleDevices implements gpu.GPUCollector.
func (c *Collector) SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(c.devs))
	for _, d := range c.devs {
		if ctx.Err() != nil {
			break
		}
		dyn := models.GPUDynamic{ID: d.st.ID, At: now}
		if v, ok := readUint(filepath.Join(d.devDir, "gpu_busy_percent")); ok {
			dyn.UtilizationPct = models.Some(float64(v))
			dyn.UtilizationSrc = "device"
		}
		if v, ok := readUint(filepath.Join(d.devDir, "mem_info_vram_total")); ok {
			dyn.VRAMTotal = models.Some(v)
		}
		if v, ok := readUint(filepath.Join(d.devDir, "mem_info_vram_used")); ok {
			dyn.VRAMUsed = models.Some(v)
		}
		if v, ok := readUint(filepath.Join(d.devDir, "mem_info_gtt_total")); ok {
			dyn.GTTTotal = models.Some(v)
		}
		if v, ok := readUint(filepath.Join(d.devDir, "mem_info_gtt_used")); ok {
			dyn.GTTUsed = models.Some(v)
		}
		if b, ok := readPCIeBW(filepath.Join(d.devDir, "pcie_bw")); ok {
			dyn.PCIeRxKiBs, dyn.PCIeTxKiBs = models.Some(b[0]), models.Some(b[1])
		}
		link := sysfsutil.PCIeLink(c.sysRoot, d.st.ID)
		dyn.PCIeGen, dyn.PCIeLanes = link.CurGen, link.CurWidth

		if d.hasHwm {
			if t := sysfsutil.HwmonTemp(d.hwmon); t.OK {
				dyn.TempC = t
			}
			dyn.PowerW = readPower(d.hwmon, "power1_average")
			if !dyn.PowerW.OK {
				dyn.PowerW = readPower(d.hwmon, "power1_input")
			}
			if v, ok := readUint(filepath.Join(d.hwmon, "power1_cap")); ok && v > 0 {
				dyn.MaxPowerW = models.Some(float64(v) / 1e6)
			} else if v, ok := readUint(filepath.Join(d.hwmon, "power1_cap_default")); ok && v > 0 {
				dyn.MaxPowerW = models.Some(float64(v) / 1e6)
			}
			dyn.FanPct, dyn.FanRPM = readFan(d.hwmon)
			if v, ok := readUint(filepath.Join(d.hwmon, "freq1_input")); ok && v > 0 {
				dyn.ClockMHz = models.Some(float64(v) / 1e6)
			}
			if v, ok := readUint(filepath.Join(d.hwmon, "freq2_input")); ok && v > 0 {
				dyn.MemClockMHz = models.Some(float64(v) / 1e6)
			}
		} else if !c.warned["hwmon:"+d.st.ID] {
			c.warned["hwmon:"+d.st.ID] = true
			c.warn("amdgpu: no hwmon for %s; temperature/power/fan/clock are null", d.st.ID)
		}

		// Clock fallback (and maxima) from the DPM tables.
		sclk, sclkMax, okS := parseDPM(filepath.Join(d.devDir, "pp_dpm_sclk"))
		if !dyn.ClockMHz.OK && okS {
			dyn.ClockMHz = models.Some(float64(sclk))
		}
		if okS {
			dyn.MaxClockMHz = models.Some(float64(sclkMax))
		}
		mclk, mclkMax, okM := parseDPM(filepath.Join(d.devDir, "pp_dpm_mclk"))
		if !dyn.MemClockMHz.OK && okM {
			dyn.MemClockMHz = models.Some(float64(mclk))
		}
		if okM {
			dyn.MaxMemClockMHz = models.Some(float64(mclkMax))
		}
		out = append(out, dyn)
	}
	return out, nil
}

// Close implements gpu.GPUCollector.
func (*Collector) Close() error { return nil }

func readPower(hwmon, name string) models.Opt[float64] {
	if v, ok := readUint(filepath.Join(hwmon, name)); ok && v > 0 {
		return models.Some(float64(v) / 1e6)
	}
	return models.None[float64]()
}

// readFan prefers the PWM duty cycle and falls back to the fan RPM sensor.
func readFan(hwmon string) (pct, rpm models.Opt[float64]) {
	if en, ok := readUint(filepath.Join(hwmon, "pwm1_enable")); ok && en > 0 {
		if v, ok := readUint(filepath.Join(hwmon, "pwm1")); ok {
			max := uint64(255)
			if m, ok := readUint(filepath.Join(hwmon, "pwm1_max")); ok && m > 0 {
				max = m
			}
			pct = models.Some(float64(v) / float64(max) * 100)
		}
	}
	if v, ok := readUint(filepath.Join(hwmon, "fan1_input")); ok {
		rpm = models.Some(float64(v))
		if !pct.OK {
			if m, ok := readUint(filepath.Join(hwmon, "fan1_max")); ok && m > 0 {
				pct = models.Some(float64(v) / float64(m) * 100)
			}
		}
	}
	return pct, rpm
}

// parseDPM reads a DPM table such as "0: 500Mhz\n1: 1500Mhz\n2: 2500Mhz *" and
// returns the active frequency (line marked with '*') and the highest level.
func parseDPM(path string) (active, max int, ok bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		starred := strings.HasSuffix(line, "*")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		mhz := fields[1]
		mhz = strings.TrimSuffix(strings.TrimSuffix(mhz, "Mhz"), "MHz")
		mhz = strings.TrimSuffix(mhz, "MHz")
		v, err := strconv.Atoi(strings.TrimSpace(mhz))
		if err != nil {
			continue
		}
		if v > max {
			max = v
		}
		if starred {
			active = v
			ok = true
		}
	}
	if !ok && max > 0 {
		active, ok = max, true
	}
	return active, max, ok && max > 0
}

// readPCIeBW decodes "rx_packets tx_packets max_payload" into KiB/s.
func readPCIeBW(path string) ([2]float64, bool) {
	var out [2]float64
	b, err := os.ReadFile(path)
	if err != nil {
		return out, false
	}
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return out, false
	}
	rx, e1 := strconv.ParseFloat(f[0], 64)
	tx, e2 := strconv.ParseFloat(f[1], 64)
	payload, e3 := strconv.ParseFloat(f[2], 64)
	if e1 != nil || e2 != nil || e3 != nil {
		return out, false
	}
	out[0] = rx * payload / 1024
	out[1] = tx * payload / 1024
	return out, true
}

func readUint(path string) (uint64, bool) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, false
	}
	v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

var (
	_ gpu.GPUCollector = (*Collector)(nil)
	_ gpu.DRMBackend   = (*Collector)(nil)
)
