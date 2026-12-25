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

	"github.com/sk3y04/mcmon/internal/collectors/gpu"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/drmfd"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/fsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// Options configures the collector.
type Options struct {
	SysRoot string
}

type device struct {
	st           models.GPUStatic
	devDir       string
	card         string
	hwmon        string
	hasHwm       bool
	pciePorts    []string
	vramTotal    models.Opt[uint64]
	gttTotal     models.Opt[uint64]
	hasPCIeBW    bool
	tempPath     string
	powerPath    string
	maxPowerPath string
	hasPWM       bool
	pwmMax       uint64
	hasFanInput  bool
	fanMax       uint64
	hasFreq1     bool
	hasFreq2     bool
	sclkMax      models.Opt[float64]
	mclkMax      models.Opt[float64]
}

// Collector implements gpu.Collector and gpu.DRMBackend for amdgpu.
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

// Vendor implements gpu.Collector.
func (*Collector) Vendor() models.Vendor { return models.VendorAMD }

// Drivers implements gpu.DRMBackend.
func (*Collector) Drivers() []string { return []string{"amdgpu"} }

// DeviceByPDev implements gpu.DRMBackend.
func (c *Collector) DeviceByPDev(pdev string) (id string, integrated, ok bool) {
	pdev = strings.ToLower(pdev)
	integrated, ok = c.byPDev[pdev]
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

// Discover enumerates amdgpu DRM cards and caches static sysfs/hwmon paths and
// hardware capacities so SampleDevices avoids redundant directory walks and
// file probes on every 1 Hz tick.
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
		vramTotal, okV := fsutil.ReadUint(filepath.Join(d.DeviceDir, "mem_info_vram_total"))
		gttTotal, okG := fsutil.ReadUint(filepath.Join(d.DeviceDir, "mem_info_gtt_total"))
		st.Integrated = isIntegrated(d.DeviceDir, vramTotal, okV, gttTotal, okG)
		ports, link := sysfsutil.PCIeResolve(c.sysRoot, d.PDev)
		st.MaxPCIeGen, st.MaxPCIeLanes = link.MaxGen, link.MaxWidth
		hw, ok := sysfsutil.FindHwmon(d.DeviceDir, "amdgpu")
		dev := device{
			st:        st,
			devDir:    d.DeviceDir,
			card:      d.CardName,
			hwmon:     hw,
			hasHwm:    ok,
			pciePorts: ports,
			hasPCIeBW: fileExists(filepath.Join(d.DeviceDir, "pcie_bw")),
			pwmMax:    255,
		}
		if okV {
			dev.vramTotal = models.Some(vramTotal)
		}
		if okG {
			dev.gttTotal = models.Some(gttTotal)
		}
		if ok {
			dev.tempPath = sysfsutil.FindHwmonTemp(hw)
			dev.powerPath = firstExisting(hw, "power1_average", "power1_input")
			dev.maxPowerPath = firstExisting(hw, "power1_cap", "power1_cap_default")
			dev.hasPWM = fileExists(filepath.Join(hw, "pwm1_enable")) && fileExists(filepath.Join(hw, "pwm1"))
			if m, okM := fsutil.ReadUint(filepath.Join(hw, "pwm1_max")); okM && m > 0 {
				dev.pwmMax = m
			}
			dev.hasFanInput = fileExists(filepath.Join(hw, "fan1_input"))
			if m, okM := fsutil.ReadUint(filepath.Join(hw, "fan1_max")); okM && m > 0 {
				dev.fanMax = m
			}
			dev.hasFreq1 = fileExists(filepath.Join(hw, "freq1_input"))
			dev.hasFreq2 = fileExists(filepath.Join(hw, "freq2_input"))
		}
		if _, maxMHz, okS := parseDPM(filepath.Join(d.DeviceDir, "pp_dpm_sclk")); okS {
			dev.sclkMax = models.Some(float64(maxMHz))
		}
		if _, maxMHz, okM := parseDPM(filepath.Join(d.DeviceDir, "pp_dpm_mclk")); okM {
			dev.mclkMax = models.Some(float64(maxMHz))
		}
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
func isIntegrated(devDir string, vram uint64, okV bool, gtt uint64, okG bool) bool {
	const twoGiB = 2 << 30
	if okV && okG && vram < twoGiB && gtt >= twoGiB {
		return true
	}
	if v, ok := fsutil.ReadUint(filepath.Join(devDir, "boot_vga")); ok && v == 1 {
		if b, err := os.ReadFile(filepath.Join(devDir, "pp_dpm_mclk")); err != nil || strings.TrimSpace(string(b)) == "" {
			return true
		}
	}
	return false
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func firstExisting(dir string, names ...string) string {
	for _, name := range names {
		p := filepath.Join(dir, name)
		if fileExists(p) {
			return p
		}
	}
	return ""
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

// SampleDevices implements gpu.Collector.
func (c *Collector) SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(c.devs))
	for _, d := range c.devs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		dyn := models.GPUDynamic{
			ID:        d.st.ID,
			At:        now,
			VRAMTotal: d.vramTotal,
			GTTTotal:  d.gttTotal,
		}
		if v, ok := fsutil.ReadUint(filepath.Join(d.devDir, "gpu_busy_percent")); ok {
			dyn.UtilizationPct = models.Some(float64(v))
			dyn.UtilizationSrc = "device"
		}
		if v, ok := fsutil.ReadUint(filepath.Join(d.devDir, "mem_info_vram_used")); ok {
			dyn.VRAMUsed = models.Some(v)
		}
		if v, ok := fsutil.ReadUint(filepath.Join(d.devDir, "mem_info_gtt_used")); ok {
			dyn.GTTUsed = models.Some(v)
		}
		if d.hasPCIeBW {
			if b, ok := readPCIeBW(filepath.Join(d.devDir, "pcie_bw")); ok {
				dyn.PCIeRxKiBs, dyn.PCIeTxKiBs = models.Some(b[0]), models.Some(b[1])
			}
		}
		dyn.PCIeGen, dyn.PCIeLanes = sysfsutil.PCIeCurrentLink(d.pciePorts)

		if d.hasHwm {
			if d.tempPath != "" {
				if t := sysfsutil.ReadFloatScaled(d.tempPath, 1.0/1000); t.OK {
					dyn.TempC = t
				}
			}
			if d.powerPath != "" {
				dyn.PowerW = readPowerPath(d.powerPath)
			}
			if d.maxPowerPath != "" {
				dyn.MaxPowerW = readPowerPath(d.maxPowerPath)
			}
			dyn.FanPct, dyn.FanRPM = readFanCached(d)
			if d.hasFreq1 {
				if v, ok := fsutil.ReadUint(filepath.Join(d.hwmon, "freq1_input")); ok && v > 0 {
					dyn.ClockMHz = models.Some(float64(v) / 1e6)
				}
			}
			if d.hasFreq2 {
				if v, ok := fsutil.ReadUint(filepath.Join(d.hwmon, "freq2_input")); ok && v > 0 {
					dyn.MemClockMHz = models.Some(float64(v) / 1e6)
				}
			}
		} else if !c.warned["hwmon:"+d.st.ID] {
			c.warned["hwmon:"+d.st.ID] = true
			c.warn("amdgpu: no hwmon for %s; temperature/power/fan/clock are null", d.st.ID)
		}

		// Use cached DPM maxima when hwmon supplied current clocks; fall back
		// to reading pp_dpm_* only when a current clock is missing.
		if dyn.ClockMHz.OK {
			dyn.MaxClockMHz = d.sclkMax
		} else if sclk, sclkMax, okS := parseDPM(filepath.Join(d.devDir, "pp_dpm_sclk")); okS {
			dyn.ClockMHz = models.Some(float64(sclk))
			dyn.MaxClockMHz = models.Some(float64(sclkMax))
		}
		if dyn.MemClockMHz.OK {
			dyn.MaxMemClockMHz = d.mclkMax
		} else if mclk, mclkMax, okM := parseDPM(filepath.Join(d.devDir, "pp_dpm_mclk")); okM {
			dyn.MemClockMHz = models.Some(float64(mclk))
			dyn.MaxMemClockMHz = models.Some(float64(mclkMax))
		}
		out = append(out, dyn)
	}
	return out, nil
}

// Close implements gpu.Collector.
func (*Collector) Close() error { return nil }

func readPowerPath(path string) models.Opt[float64] {
	if v, ok := fsutil.ReadUint(path); ok && v > 0 {
		return models.Some(float64(v) / 1e6)
	}
	return models.None[float64]()
}

// readFanCached prefers the PWM duty cycle and falls back to the fan RPM sensor.
func readFanCached(d device) (pct, rpm models.Opt[float64]) {
	if d.hasPWM {
		if en, ok := fsutil.ReadUint(filepath.Join(d.hwmon, "pwm1_enable")); ok && en > 0 {
			if v, ok := fsutil.ReadUint(filepath.Join(d.hwmon, "pwm1")); ok {
				pct = models.Some(float64(v) / float64(d.pwmMax) * 100)
			}
		}
	}
	if d.hasFanInput {
		if v, ok := fsutil.ReadUint(filepath.Join(d.hwmon, "fan1_input")); ok {
			rpm = models.Some(float64(v))
			if !pct.OK && d.fanMax > 0 {
				pct = models.Some(float64(v) / float64(d.fanMax) * 100)
			}
		}
	}
	return pct, rpm
}

// parseDPM reads a DPM table such as "0: 500Mhz\n1: 1500Mhz\n2: 2500Mhz *" and
// returns the active frequency (line marked with '*') and the highest level.
func parseDPM(path string) (active, maxMHz int, ok bool) {
	var stack [512]byte
	b, err := fsutil.ReadInto(path, stack[:])
	if err != nil {
		return 0, 0, false
	}
	for line := range strings.SplitSeq(string(b), "\n") {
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
		v, err := strconv.Atoi(strings.TrimSpace(mhz))
		if err != nil {
			continue
		}
		if v > maxMHz {
			maxMHz = v
		}
		if starred {
			active = v
			ok = true
		}
	}
	if !ok && maxMHz > 0 {
		active, ok = maxMHz, true
	}
	return active, maxMHz, ok && maxMHz > 0
}

// readPCIeBW decodes "rx_packets tx_packets max_payload" into KiB/s.
func readPCIeBW(path string) ([2]float64, bool) {
	var out [2]float64
	var stack [128]byte
	b, err := fsutil.ReadInto(path, stack[:])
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

var (
	_ gpu.Collector  = (*Collector)(nil)
	_ gpu.DRMBackend = (*Collector)(nil)
)
