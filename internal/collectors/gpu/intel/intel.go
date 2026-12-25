// Package intel implements the Intel collector for the xe (Arc) and i915
// drivers: sysfs clocks and hwmon telemetry, the device-memory ioctl, and the
// shared fdinfo engine for per-process attribution.
package intel

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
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
	st             models.GPUStatic
	devDir         string
	card           string // cardN
	driver         string
	hwmon          string
	hasHwm         bool
	pciePorts      []string
	tempPath       string
	hasFan         bool
	powerLimitPath string
	curFreqPath    string
	maxClockMHz    models.Opt[float64]
	memClockMHz    models.Opt[float64]
	gttTotal       models.Opt[uint64]
	hasGTTUsed     bool
	memIoctlFailed bool
	energy         energyState
	pmu            pmuState
}

// Collector implements gpu.Collector and gpu.DRMBackend for xe and i915.
type Collector struct {
	sysRoot  string
	devs     []device
	byPDev   map[string]bool
	bindings map[string][]string
	warnings []string
	warned   map[string]bool
}

// New builds an Intel collector rooted at /sys.
func New() *Collector { return NewWithOptions(Options{}) }

// NewWithOptions builds an Intel collector with custom roots.
func NewWithOptions(o Options) *Collector {
	sys := o.SysRoot
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{sysRoot: sys, byPDev: map[string]bool{}, bindings: map[string][]string{}, warned: map[string]bool{}}
}

// Vendor implements gpu.Collector.
func (*Collector) Vendor() models.Vendor { return models.VendorIntel }

// Drivers implements gpu.DRMBackend.
func (*Collector) Drivers() []string { return []string{"xe", "i915"} }

// DeviceByPDev implements gpu.DRMBackend.
func (c *Collector) DeviceByPDev(pdev string) (id string, integrated, ok bool) {
	pdev = strings.ToLower(pdev)
	integrated, ok = c.byPDev[pdev]
	return pdev, integrated, ok
}

// Map implements gpu.DRMBackend: xe uses cycle counters, i915 nanoseconds.
func (c *Collector) Map(rec drmfd.Record, res drmfd.Result, integrated bool) models.GPUProcessUsage {
	if rec.Driver == "i915" {
		return drmfd.MapI915(rec, res, integrated)
	}
	return drmfd.MapXe(rec, res, integrated)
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

func (c *Collector) warnOnce(key, format string, args ...any) {
	if c.warned[key] {
		return
	}
	c.warned[key] = true
	c.warn(format, args...)
}

// Discover enumerates Intel DRM cards and caches static sysfs/hwmon paths so
// SampleDevices avoids repeated globbing and ancestor walks at 1 Hz.
func (c *Collector) Discover(ctx context.Context) ([]models.GPUStatic, error) {
	devs, err := sysfsutil.EnumerateDRM(c.sysRoot)
	if err != nil {
		return nil, gpu.ErrVendorAbsent
	}
	// Keep the per-device runtime state (open PMU counters, energy baseline)
	// across re-discovery so the counters are not re-primed every 30 s (which
	// made utilisation briefly fall back to the process sum). States of devices
	// that disappear are closed below instead of being leaked.
	prev := make(map[string]device, len(c.devs))
	for _, d := range c.devs {
		prev[d.st.ID] = d
	}
	var out []models.GPUStatic
	c.devs = nil
	c.byPDev = map[string]bool{}
	c.bindings = map[string][]string{}
	for _, d := range devs {
		if ctx.Err() != nil {
			break
		}
		if d.VendorID != 0x8086 || (d.Driver != "xe" && d.Driver != "i915") || !d.Enable {
			continue
		}
		st := models.GPUStatic{
			ID:         d.PDev,
			Vendor:     models.VendorIntel,
			Driver:     d.Driver,
			Name:       sysfsutil.LookupName(d.VendorID, d.DeviceID),
			VendorID:   d.VendorID,
			DeviceID:   d.DeviceID,
			CardPath:   models.Some(d.CardPath),
			RenderNode: d.RenderNode,
			Integrated: strings.HasSuffix(d.PDev, ":00:02.0"),
		}
		ports, link := sysfsutil.PCIeResolve(c.sysRoot, d.PDev)
		st.MaxPCIeGen, st.MaxPCIeLanes = link.MaxGen, link.MaxWidth
		hw, ok := sysfsutil.FindHwmon(d.DeviceDir, d.Driver)
		dev := device{
			st:        st,
			devDir:    d.DeviceDir,
			card:      d.CardName,
			driver:    d.Driver,
			hwmon:     hw,
			hasHwm:    ok,
			pciePorts: ports,
		}
		if d.Driver == "xe" {
			dev.curFreqPath = filepath.Join(d.DeviceDir, "tile0", "gt0", "freq0", "cur_freq")
			_, dev.maxClockMHz = xeClocks(d.DeviceDir)
			if v, okG := fsutil.ReadUint(filepath.Join(d.DeviceDir, "mem_info_gtt_total")); okG {
				dev.gttTotal = models.Some(v)
			}
			dev.hasGTTUsed = fileExists(filepath.Join(d.DeviceDir, "mem_info_gtt_used"))
		} else {
			dev.curFreqPath = filepath.Join(d.CardPath, "gt_cur_freq_mhz")
			_, dev.maxClockMHz, dev.memClockMHz = i915Clocks(d.CardPath)
		}
		if ok {
			dev.tempPath = findHwmonTempPath(hw, d.Driver)
			dev.hasFan = fileExists(filepath.Join(hw, "fan1_input"))
			dev.powerLimitPath = findPowerLimitPath(hw)
		}
		if old, ok := prev[d.PDev]; ok {
			if old.driver == dev.driver && old.card == dev.card {
				dev.energy, dev.pmu = old.energy, old.pmu
			} else {
				old.pmu.close()
			}
			delete(prev, d.PDev)
		}
		c.devs = append(c.devs, dev)
		c.byPDev[d.PDev] = st.Integrated
		c.bindings[d.PDev] = probeBindings(d.CardPath, hw, ok, d.Driver)
		out = append(out, st)
	}
	// Devices that are gone (hot-unplug) must release their perf fds.
	for _, gone := range prev {
		gone.pmu.close()
	}
	if len(out) == 0 {
		return nil, gpu.ErrVendorAbsent
	}
	return out, nil
}

func probeBindings(cardPath, hwmon string, hasHw bool, driver string) []string {
	var out []string
	clocks := []string{"tile0/gt0/freq0/cur_freq", "tile0/gt0/freq0/max_freq"}
	if driver == "i915" {
		clocks = []string{"gt_cur_freq_mhz", "gt_max_freq_mhz", "gt/gt0/mem_RP0_freq_mhz"}
	}
	for _, f := range clocks {
		if p := filepath.Join(cardPath, f); fileExists(p) {
			out = append(out, f)
		}
	}
	if hasHw {
		entries, _ := readDirNames(hwmon)
		for _, e := range entries {
			out = append(out, "hwmon/"+e)
		}
	}
	sort.Strings(out)
	return out
}

// SampleDevices implements gpu.Collector.
func (c *Collector) SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(c.devs))
	for i := range c.devs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		d := &c.devs[i]
		dyn := models.GPUDynamic{
			ID:          d.st.ID,
			At:          now,
			MaxClockMHz: d.maxClockMHz,
			MemClockMHz: d.memClockMHz,
			GTTTotal:    d.gttTotal,
		}

		if d.curFreqPath != "" {
			if v, ok := fsutil.ReadUint(d.curFreqPath); ok && v > 0 {
				dyn.ClockMHz = models.Some(float64(v))
			}
		}
		if d.driver == "xe" {
			// Device busy from the xe PMU (needs CAP_PERFMON). When it is
			// unavailable UtilizationPct stays null and the aggregator falls
			// back to the per-process fdinfo sum.
			busy, warn := d.pmu.busy(d.st.ID, c.sysRoot, d.devDir)
			if warn != "" {
				c.warnOnce(d.st.ID+":pmu", "%s", warn)
			}
			if busy.OK {
				dyn.UtilizationPct = busy
			}
		}
		dyn.PCIeGen, dyn.PCIeLanes = sysfsutil.PCIeCurrentLink(d.pciePorts)
		if d.hasHwm {
			if d.tempPath != "" {
				if t := sysfsutil.ReadFloatScaled(d.tempPath, 1.0/1000); t.OK && t.V > 0 {
					dyn.TempC = t
				}
			}
			if d.hasFan {
				if v, ok := fsutil.ReadUint(filepath.Join(d.hwmon, "fan1_input")); ok {
					dyn.FanRPM = models.Some(float64(v))
				}
			}
			if d.powerLimitPath != "" {
				if v, ok := fsutil.ReadUint(d.powerLimitPath); ok && v > 0 {
					dyn.MaxPowerW = models.Some(float64(v) / 1e6)
				}
			}
			dyn.PowerW = d.energy.watts(d.hwmon, d.driver, now)
		} else {
			c.warnOnce(d.st.ID+":hwmon", "%s: no hwmon for %s; temperature/power/fan are null", d.driver, d.st.ID)
		}

		// Device memory through the fixed-size UAPI ioctl. Once the ioctl
		// fails (missing node or permissions), stop re-opening /dev/dri/cardN
		// every second until the next Discover cycle refreshes the device list.
		if !d.memIoctlFailed {
			cardNode := "/dev/dri/" + d.card
			var mem MemInfo
			var err error
			if d.driver == "xe" {
				mem, err = QueryXe(cardNode)
			} else {
				mem, err = QueryI915(cardNode)
			}
			switch {
			case err != nil:
				d.memIoctlFailed = true
				c.warnOnce(d.st.ID+":mem", "%s: memory ioctl on %s failed (%v); vram_used_from_fdinfo", d.driver, cardNode, err)
			default:
				if mem.Total > 0 {
					dyn.VRAMTotal = models.Some(mem.Total)
				}
				if mem.UsedKnown {
					dyn.VRAMUsed = models.Some(mem.Used)
				} else {
					c.warnOnce(d.st.ID+":used", "%s: memory usage not reported without CAP_PERFMON; vram_used_from_fdinfo", d.driver)
				}
			}
		}
		if d.hasGTTUsed {
			if v, ok := fsutil.ReadUint(filepath.Join(d.devDir, "mem_info_gtt_used")); ok {
				dyn.GTTUsed = models.Some(v)
			}
		}
		out = append(out, dyn)
	}
	return out, nil
}

// Close implements gpu.Collector.
func (c *Collector) Close() error {
	for i := range c.devs {
		c.devs[i].pmu.close()
	}
	c.devs = nil
	return nil
}

var (
	_ gpu.Collector  = (*Collector)(nil)
	_ gpu.DRMBackend = (*Collector)(nil)
)
