//go:build cgo && nvml && !nonvml

package nvidia

import (
	"github.com/NVIDIA/go-nvml/pkg/nvml"
)

// New builds the NVML-backed collector.
func New() *Collector { return NewWithOptions(Options{}) }

// NewWithOptions builds the NVML-backed collector with custom /proc and /sys.
func NewWithOptions(o Options) *Collector { return newWith(realAPI{}, o) }

// realAPI binds nvmlAPI to go-nvml. go-nvml loads libnvidia-ml.so at Init()
// through dlopen, so nothing here runs (or needs the driver) before Discover.
type realAPI struct{}

func (realAPI) Init() ret     { return ret(nvml.Init()) }
func (realAPI) Shutdown() ret { return ret(nvml.Shutdown()) }

func (realAPI) DeviceCount() (int, ret) {
	n, r := nvml.DeviceGetCount()
	return n, ret(r)
}

func (realAPI) Device(i int) (device, ret) {
	d, r := nvml.DeviceGetHandleByIndex(i)
	if ret(r) != retOK {
		return nil, ret(r)
	}
	return realDevice{d: d}, retOK
}

type realDevice struct{ d nvml.Device }

func (d realDevice) Info() (deviceInfo, ret) {
	pci, r := d.d.GetPciInfo()
	if ret(r) != retOK {
		return deviceInfo{}, ret(r)
	}
	name, r := d.d.GetName()
	if ret(r) != retOK {
		return deviceInfo{}, ret(r)
	}
	// pci.BusId is a fixed-size NUL-terminated int8 array in the c-for-go
	// bindings.
	buf := make([]byte, 0, len(pci.BusId))
	for _, c := range pci.BusId {
		if c == 0 {
			break
		}
		buf = append(buf, byte(c))
	}
	return deviceInfo{
		BusID:    string(buf),
		DeviceID: pci.PciDeviceId,
		Name:     name,
	}, retOK
}

func (d realDevice) Utilization() (gpu, mem uint32, r ret) {
	u, rr := d.d.GetUtilizationRates()
	return u.Gpu, u.Memory, ret(rr)
}

func (d realDevice) Memory() (total, used, free uint64, r ret) {
	m, rr := d.d.GetMemoryInfo_v2()
	return m.Total, m.Used, m.Free, ret(rr)
}

func (d realDevice) EncoderDecoder() (enc, dec uint32, r ret) {
	e, _, rr := d.d.GetEncoderUtilization()
	if ret(rr) != retOK {
		return 0, 0, ret(rr)
	}
	dc, _, rr := d.d.GetDecoderUtilization()
	return e, dc, ret(rr)
}

func (d realDevice) Temperature() (uint32, ret) {
	v, r := d.d.GetTemperature(nvml.TEMPERATURE_GPU)
	return v, ret(r)
}

func (d realDevice) Power() (draw, limit uint32, r ret) {
	draw, rr := d.d.GetPowerUsage()
	if ret(rr) != retOK {
		return 0, 0, ret(rr)
	}
	limit, rr = d.d.GetEnforcedPowerLimit()
	return draw, limit, ret(rr)
}

func (d realDevice) Fan() (uint32, ret) {
	v, r := d.d.GetFanSpeed()
	return v, ret(r)
}

func (d realDevice) Clock(k clockKind) (uint32, ret) {
	switch k {
	case clockGraphics:
		v, r := d.d.GetClockInfo(nvml.CLOCK_GRAPHICS)
		return v, ret(r)
	case clockMaxGraphics:
		v, r := d.d.GetMaxClockInfo(nvml.CLOCK_GRAPHICS)
		return v, ret(r)
	case clockMem:
		v, r := d.d.GetClockInfo(nvml.CLOCK_MEM)
		return v, ret(r)
	case clockMaxMem:
		v, r := d.d.GetMaxClockInfo(nvml.CLOCK_MEM)
		return v, ret(r)
	}
	return 0, ret(nvml.ERROR_INVALID_ARGUMENT)
}

func (d realDevice) PCIe() (curGen, curWidth, maxGen, maxWidth int, r ret) {
	cg, rr := d.d.GetCurrPcieLinkGeneration()
	if ret(rr) != retOK {
		return 0, 0, 0, 0, ret(rr)
	}
	cw, rr := d.d.GetCurrPcieLinkWidth()
	if ret(rr) != retOK {
		return 0, 0, 0, 0, ret(rr)
	}
	mg, rr := d.d.GetMaxPcieLinkGeneration()
	if ret(rr) != retOK {
		return 0, 0, 0, 0, ret(rr)
	}
	mw, rr := d.d.GetMaxPcieLinkWidth()
	if ret(rr) != retOK {
		return 0, 0, 0, 0, ret(rr)
	}
	return int(cg), int(cw), int(mg), int(mw), retOK
}

func (d realDevice) PCIeThroughput() (rx, tx uint32, r ret) {
	rx, rr := d.d.GetPcieThroughput(nvml.PCIE_UTIL_RX_BYTES)
	if ret(rr) != retOK {
		return 0, 0, ret(rr)
	}
	tx, rr = d.d.GetPcieThroughput(nvml.PCIE_UTIL_TX_BYTES)
	return rx, tx, ret(rr)
}

func (d realDevice) MigEnabled() (bool, ret) {
	mode, _, r := d.d.GetMigMode()
	if ret(r) != retOK {
		return false, ret(r)
	}
	return mode == nvml.DEVICE_MIG_ENABLE, retOK
}

func procs(list []nvml.ProcessInfo, r nvml.Return) ([]procInfo, ret) {
	if ret(r) != retOK {
		return nil, ret(r)
	}
	out := make([]procInfo, 0, len(list))
	for _, p := range list {
		out = append(out, procInfo{PID: p.Pid, Memory: p.UsedGpuMemory})
	}
	return out, retOK
}

func (d realDevice) GraphicsProcs() ([]procInfo, ret) {
	l, r := d.d.GetGraphicsRunningProcesses()
	return procs(l, r)
}

func (d realDevice) ComputeProcs() ([]procInfo, ret) {
	l, r := d.d.GetComputeRunningProcesses()
	return procs(l, r)
}

func (d realDevice) MPSProcs() ([]procInfo, ret) {
	l, r := d.d.GetMPSComputeRunningProcesses()
	return procs(l, r)
}

func (d realDevice) ProcUtil(lastSeen uint64) ([]utilSample, ret) {
	l, r := d.d.GetProcessUtilization(lastSeen)
	if ret(r) != retOK {
		return nil, ret(r)
	}
	out := make([]utilSample, 0, len(l))
	for _, s := range l {
		out = append(out, utilSample{
			PID: s.Pid, TimeStamp: s.TimeStamp,
			SM: s.SmUtil, Mem: s.MemUtil, Enc: s.EncUtil, Dec: s.DecUtil,
		})
	}
	return out, retOK
}
