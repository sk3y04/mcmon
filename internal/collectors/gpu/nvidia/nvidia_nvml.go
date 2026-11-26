//go:build cgo && nvml && !nonvml

package nvidia

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/NVIDIA/go-nvml/pkg/nvml"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/models"
)

type Collector struct {
	devs     []nvml.Device
	ids      []string
	lastSeen []uint64 // per device: newest ProcessUtilizationSample.TimeStamp
	inited   bool
}

// New returns a collector. It does not touch NVML until Discover.
func New() *Collector { return &Collector{} }

func (c *Collector) Vendor() models.Vendor { return models.VendorNVIDIA }

// normPCI converts NVML "00000000:03:00.0" to "0000:03:00.0".
func normPCI(b string) string {
	b = strings.ToLower(b)
	if i := strings.IndexByte(b, ':'); i > 4 {
		b = b[i-4:]
	}
	return b
}

func (c *Collector) Discover(ctx context.Context) ([]models.GPUStatic, error) {
	if ret := nvml.Init(); ret != nvml.SUCCESS {
		// Library missing or driver not loaded: vendor absent, not an error.
		return nil, fmt.Errorf("%w: nvml.Init: %s", gpu.ErrVendorAbsent, nvml.ErrorString(ret))
	}
	c.inited = true
	n, ret := nvml.DeviceGetCount()
	if ret != nvml.SUCCESS {
		return nil, fmt.Errorf("nvml.DeviceGetCount: %s", nvml.ErrorString(ret))
	}
	var out []models.GPUStatic
	for i := 0; i < n; i++ {
		d, ret := nvml.DeviceGetHandleByIndex(i)
		if ret != nvml.SUCCESS {
			continue
		}
		pci, _ := d.GetPciInfo()
		busID := make([]byte, 0, len(pci.BusId))
		for _, b := range pci.BusId {
			if b == 0 {
				break
			}
			busID = append(busID, byte(b))
		}
		name, _ := d.GetName()
		id := normPCI(string(busID))
		c.devs, c.ids, c.lastSeen = append(c.devs, d), append(c.ids, id), append(c.lastSeen, 0)
		out = append(out, models.GPUStatic{ID: id, Vendor: models.VendorNVIDIA, Driver: "nvidia", Name: name,
			VendorID: 0x10de, DeviceID: uint16(pci.PciDeviceId >> 16)})
	}
	return out, nil
}

func (c *Collector) SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(c.devs))
	for i, d := range c.devs {
		dyn := models.GPUDynamic{ID: c.ids[i], At: now}
		if u, r := d.GetUtilizationRates(); r == nvml.SUCCESS {
			dyn.UtilizationPct, dyn.UtilizationSrc = models.Some(float64(u.Gpu)), "device"
		}
		if m, r := d.GetMemoryInfo_v2(); r == nvml.SUCCESS && m.Total > 0 {
			dyn.VRAMTotal, dyn.VRAMUsed = models.Some(m.Total), models.Some(m.Used)
		}
		if v, _, r := d.GetEncoderUtilization(); r == nvml.SUCCESS {
			dyn.EncoderPct = models.Some(float64(v))
		}
		if v, _, r := d.GetDecoderUtilization(); r == nvml.SUCCESS {
			dyn.DecoderPct = models.Some(float64(v))
		}
		if v, r := d.GetTemperature(nvml.TEMPERATURE_GPU); r == nvml.SUCCESS {
			dyn.TempC = models.Some(float64(v))
		}
		if v, r := d.GetPowerUsage(); r == nvml.SUCCESS {
			dyn.PowerW = models.Some(float64(v) / 1000)
		}
		if v, r := d.GetEnforcedPowerLimit(); r == nvml.SUCCESS {
			dyn.MaxPowerW = models.Some(float64(v) / 1000)
		}
		if v, r := d.GetFanSpeed(); r == nvml.SUCCESS {
			dyn.FanPct = models.Some(float64(v))
		}
		if v, r := d.GetClockInfo(nvml.CLOCK_GRAPHICS); r == nvml.SUCCESS {
			dyn.ClockMHz = models.Some(float64(v))
		}
		if v, r := d.GetMaxClockInfo(nvml.CLOCK_GRAPHICS); r == nvml.SUCCESS {
			dyn.MaxClockMHz = models.Some(float64(v))
		}
		if v, r := d.GetClockInfo(nvml.CLOCK_MEM); r == nvml.SUCCESS {
			dyn.MemClockMHz = models.Some(float64(v))
		}
		if v, r := d.GetCurrPcieLinkGeneration(); r == nvml.SUCCESS {
			dyn.PCIeGen = models.Some(v)
		}
		if v, r := d.GetCurrPcieLinkWidth(); r == nvml.SUCCESS {
			dyn.PCIeLanes = models.Some(v)
		}
		out = append(out, dyn)
	}
	return out, nil
}

func (c *Collector) SampleProcesses(ctx context.Context, now time.Time) (map[string]map[uint32]models.GPUProcessUsage, error) {
	res := map[string]map[uint32]models.GPUProcessUsage{}
	for i, d := range c.devs {
		procs := map[uint32]models.GPUProcessUsage{}
		add := func(list []nvml.ProcessInfo, kind models.GPUKind) {
			for _, p := range list {
				u := procs[p.Pid]
				u.PID, u.Kind, u.Valid = p.Pid, u.Kind|kind, true
				if p.UsedGpuMemory != ^uint64(0) { // NVML_VALUE_NOT_AVAILABLE
					u.MemoryBytes = models.Some(p.UsedGpuMemory)
				}
				procs[p.Pid] = u
			}
		}
		if l, r := d.GetGraphicsRunningProcesses(); r == nvml.SUCCESS {
			add(l, models.KindGraphical)
		}
		if l, r := d.GetComputeRunningProcesses(); r == nvml.SUCCESS {
			add(l, models.KindCompute)
		}
		if l, r := d.GetMPSComputeRunningProcesses(); r == nvml.SUCCESS {
			add(l, models.KindCompute)
		}
		samples, r := d.GetProcessUtilization(c.lastSeen[i])
		if r == nvml.SUCCESS {
			for _, s := range samples {
				u, ok := procs[s.Pid]
				if !ok || s.TimeStamp <= c.lastSeen[i] || s.SmUtil > 100 || s.EncUtil > 100 || s.DecUtil > 100 {
					continue
				}
				u.GPUPct = models.Some(float64(s.SmUtil))
				u.EncodePct = models.Some(float64(s.EncUtil))
				u.DecodePct = models.Some(float64(s.DecUtil))
				procs[s.Pid] = u
				if s.TimeStamp > c.lastSeen[i] {
					c.lastSeen[i] = s.TimeStamp
				}
			}
		}
		res[c.ids[i]] = procs
	}
	return res, nil
}

func (c *Collector) Close() error {
	if c.inited {
		nvml.Shutdown()
		c.inited = false
	}
	return nil
}

var (
	_ gpu.GPUCollector   = (*Collector)(nil)
	_ gpu.ProcessSampler = (*Collector)(nil)
)
