package nvidia

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// Options configures the collector.
type Options struct {
	ProcRoot string
	SysRoot  string
}

// Collector implements gpu.Collector and gpu.ProcessSampler for NVIDIA.
type Collector struct {
	api      nvmlAPI
	procRoot string
	sysRoot  string

	inited      bool
	devs        []device
	ids         []string
	uma         []bool
	lastSeen    []uint64
	lastProcMem []uint64

	warnings []string
	warned   map[string]bool
	// absentReason is set by the stub constructor so the registry can warn
	// when an NVIDIA driver exists but NVML support was not compiled in.
	absentReason string
}

// newWith builds a collector over api. A nil api means "NVML not compiled in".
func newWith(api nvmlAPI, o Options) *Collector {
	proc, sys := o.ProcRoot, o.SysRoot
	if proc == "" {
		proc = "/proc"
	}
	if sys == "" {
		sys = "/sys"
	}
	return &Collector{api: api, procRoot: proc, sysRoot: sys, warned: map[string]bool{}}
}

// Vendor implements gpu.Collector.
func (*Collector) Vendor() models.Vendor { return models.VendorNVIDIA }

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
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
}

// normPCI converts NVML bus ids ("00000000:03:00.0", "00000001:81:00.0") to the
// lower-case DDDD:BB:DD.F form used as the device identity everywhere else.
func normPCI(b string) string {
	b = strings.ToLower(strings.TrimSpace(b))
	i := strings.IndexByte(b, ':')
	if i > 4 {
		b = b[i-4:]
	}
	return b
}

// Discover initialises NVML and enumerates the devices it owns.
func (c *Collector) Discover(ctx context.Context) ([]models.GPUStatic, error) {
	if c.api == nil {
		return nil, gpu.ErrVendorAbsent
	}
	if r := c.api.Init(); r != retOK {
		// Library missing or driver not loaded: vendor absent, not an error.
		return nil, gpu.ErrVendorAbsent
	}
	c.inited = true
	n, r := c.api.DeviceCount()
	if r != retOK {
		return nil, fmt.Errorf("nvml: device count failed (ret %d)", int(r))
	}
	c.devs = c.devs[:0]
	c.ids = c.ids[:0]
	c.uma = c.uma[:0]
	c.lastSeen = c.lastSeen[:0]
	c.lastProcMem = c.lastProcMem[:0]
	drmByPDev := map[string]sysfsutil.DRMDevice{}
	if drmDevs, err := sysfsutil.EnumerateDRM(c.sysRoot); err == nil {
		for _, d := range drmDevs {
			if d.PDev == "" || !d.Enable {
				continue
			}
			if _, exists := drmByPDev[d.PDev]; !exists {
				drmByPDev[d.PDev] = d
			}
		}
	}
	var out []models.GPUStatic
	for i := range n {
		if ctx.Err() != nil {
			break
		}
		d, r := c.api.Device(i)
		if r != retOK {
			c.warnOnce(fmt.Sprintf("dev%d", i), "nvml: device %d handle failed (ret %d)", i, int(r))
			continue
		}
		info, r := d.Info()
		if r != retOK {
			c.warnOnce(fmt.Sprintf("info%d", i), "nvml: device %d info failed (ret %d)", i, int(r))
			continue
		}
		id := normPCI(info.BusID)
		if id == "" {
			c.warnOnce(fmt.Sprintf("bus%d", i), "nvml: device %d has no PCI bus id", i)
			continue
		}
		name := info.Name
		if name == "" {
			name = "NVIDIA GPU"
		}
		st := models.GPUStatic{
			ID:       id,
			Vendor:   models.VendorNVIDIA,
			Driver:   "nvidia",
			Name:     name,
			VendorID: 0x10de,
			DeviceID: uint16(info.DeviceID >> 16),
		}
		if drm, ok := drmByPDev[id]; ok {
			st.CardPath = models.Some(drm.CardPath)
			st.RenderNode = drm.RenderNode
		}
		if curGen, curWidth, maxGen, maxWidth, r := d.PCIe(); r == retOK {
			_ = curGen
			_ = curWidth
			st.MaxPCIeGen = models.Some(maxGen)
			st.MaxPCIeLanes = models.Some(maxWidth)
		}
		c.devs = append(c.devs, d)
		c.ids = append(c.ids, id)
		c.uma = append(c.uma, false)
		c.lastSeen = append(c.lastSeen, 0)
		c.lastProcMem = append(c.lastProcMem, 0)
		out = append(out, st)
	}
	if len(out) == 0 {
		return nil, gpu.ErrVendorAbsent
	}
	return out, nil
}

// SampleDevices samples every device. Per-process memory sums from the previous
// tick are used for the UMA fallback because NVML cannot report device memory
// on Jetson/GB10-class parts.
func (c *Collector) SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(c.devs))
	for i, d := range c.devs {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		dyn := models.GPUDynamic{ID: c.ids[i], At: now}
		if gpuPct, _, r := d.Utilization(); r == retOK {
			dyn.UtilizationPct, dyn.UtilizationSrc = models.Some(float64(gpuPct)), "device"
		}
		if enc, dec, r := d.EncoderDecoder(); r == retOK {
			dyn.EncoderPct, dyn.DecoderPct = models.Some(float64(enc)), models.Some(float64(dec))
		}
		if total, used, _, r := d.Memory(); r == retOK && total > 0 {
			dyn.VRAMTotal, dyn.VRAMUsed = models.Some(total), models.Some(used)
			c.uma[i] = false
		} else {
			total, _ := readMeminfoBytes(filepath.Join(c.procRoot, "meminfo"))
			if total > 0 {
				c.uma[i] = true
				dyn.VRAMTotal = models.Some(total)
				dyn.VRAMUsed = models.Some(c.lastProcMem[i])
				c.warnOnce("uma", "nvidia: unified memory device; vram_used is the sum of per-process memory")
			}
		}
		if v, r := d.Temperature(); r == retOK {
			dyn.TempC = models.Some(float64(v))
		}
		if draw, limit, r := d.Power(); r == retOK {
			dyn.PowerW = models.Some(float64(draw) / 1000)
			if limit > 0 {
				dyn.MaxPowerW = models.Some(float64(limit) / 1000)
			}
		}
		if v, r := d.Fan(); r == retOK {
			dyn.FanPct = models.Some(float64(v))
		}
		if v, r := d.Clock(clockGraphics); r == retOK {
			dyn.ClockMHz = models.Some(float64(v))
		}
		if v, r := d.Clock(clockMaxGraphics); r == retOK {
			dyn.MaxClockMHz = models.Some(float64(v))
		}
		if v, r := d.Clock(clockMem); r == retOK {
			dyn.MemClockMHz = models.Some(float64(v))
		}
		if v, r := d.Clock(clockMaxMem); r == retOK {
			dyn.MaxMemClockMHz = models.Some(float64(v))
		}
		if gen, width, _, _, r := d.PCIe(); r == retOK {
			dyn.PCIeGen, dyn.PCIeLanes = models.Some(gen), models.Some(width)
		}
		if rx, tx, r := d.PCIeThroughput(); r == retOK {
			dyn.PCIeRxKiBs, dyn.PCIeTxKiBs = models.Some(float64(rx)), models.Some(float64(tx))
		}
		out = append(out, dyn)
	}
	return out, nil
}

// SampleProcesses attributes per-process memory and utilisation. NVML is the
// only source here: NVIDIA cards expose no DRM fdinfo engine data.
func (c *Collector) SampleProcesses(ctx context.Context, _ time.Time) (map[string]map[uint32]models.GPUProcessUsage, error) {
	c.detectContainer()
	res := make(map[string]map[uint32]models.GPUProcessUsage, len(c.devs))
	for i, d := range c.devs {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		procs := map[uint32]models.GPUProcessUsage{}
		add := func(list []procInfo, kind models.GPUKind) {
			for _, p := range list {
				u := procs[p.PID]
				u.PID = p.PID
				u.Kind |= kind
				u.Valid = true
				if p.Memory != unavailable {
					u.MemoryBytes = models.Some(p.Memory)
				}
				procs[p.PID] = u
			}
		}
		if list, r := d.GraphicsProcs(); r == retOK {
			add(list, models.KindGraphical)
		}
		if list, r := d.ComputeProcs(); r == retOK {
			add(list, models.KindCompute)
		}
		if list, r := d.MPSProcs(); r == retOK {
			add(list, models.KindCompute)
		}

		mig, _ := d.MigEnabled()
		if !mig {
			if samples, r := d.ProcUtil(c.lastSeen[i]); r == retOK {
				newest := c.lastSeen[i]
				for _, s := range samples {
					u, ok := procs[s.PID]
					if !ok || s.TimeStamp <= newest || s.SM > 100 || s.Enc > 100 || s.Dec > 100 {
						continue
					}
					u.GPUPct = models.Some(float64(s.SM))
					u.EncodePct = models.Some(float64(s.Enc))
					u.DecodePct = models.Some(float64(s.Dec))
					procs[s.PID] = u
					newest = s.TimeStamp
				}
				c.lastSeen[i] = newest
			}
		}

		var sum uint64
		for _, u := range procs {
			sum += u.MemoryBytes.Or(0)
		}
		c.lastProcMem[i] = sum
		res[c.ids[i]] = procs
	}
	return res, nil
}

// detectContainer warns once when the process runs inside a container, where
// NVML PIDs live in another namespace than /proc.
func (c *Collector) detectContainer() {
	if c.warned["container-check"] {
		return
	}
	c.warned["container-check"] = true
	b, err := os.ReadFile(filepath.Join(c.procRoot, "self", "cgroup"))
	if err != nil {
		return
	}
	for _, marker := range []string{"docker", "kubepods", "lxc", "containerd", "podman"} {
		if strings.Contains(string(b), marker) {
			c.warnings = append(c.warnings, "nvidia: nvml pids may not match host pids (container detected)")
			return
		}
	}
}

// Close shuts NVML down.
func (c *Collector) Close() error {
	if c.inited && c.api != nil {
		c.api.Shutdown()
		c.inited = false
	}
	return nil
}

// readMeminfoBytes returns MemTotal and MemAvailable in bytes.
func readMeminfoBytes(path string) (total, avail uint64) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		v, err := strconv.ParseUint(f[1], 10, 64)
		if err != nil {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = v * 1024
		case "MemAvailable:":
			avail = v * 1024
		}
	}
	return total, avail
}

// AbsentReason explains an absence the user can act on. The stub constructor
// fills it when an NVIDIA kernel driver is present; otherwise it is empty.
func (c *Collector) AbsentReason() string { return c.absentReason }

var (
	_ gpu.Collector      = (*Collector)(nil)
	_ gpu.ProcessSampler = (*Collector)(nil)
)
