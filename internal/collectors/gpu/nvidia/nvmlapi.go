// Package nvidia implements the NVIDIA collector on top of NVML.
//
// The NVML surface is behind the unexported nvmlAPI/device interfaces so the
// collector logic (fallbacks, MIG handling, sample validation, PID attribution)
// is testable with a fake; real.go binds the interfaces to go-nvml.
package nvidia

// ret is an NVML return code. 0 is SUCCESS.
type ret int

const retOK ret = 0

// clockKind selects one of the four clock counters the collector reads.
type clockKind int

const (
	clockGraphics clockKind = iota
	clockMaxGraphics
	clockMem
	clockMaxMem
)

// deviceInfo is the static identity of one GPU.
type deviceInfo struct {
	BusID    string // as reported by NVML, e.g. "00000000:03:00.0"
	DeviceID uint32
	Name     string
}

// procInfo is one entry of a running-process list.
type procInfo struct {
	PID    uint32
	Memory uint64 // ^uint64(0) means NVML_VALUE_NOT_AVAILABLE
}

// utilSample is one NVML process-utilization sample.
type utilSample struct {
	PID       uint32
	TimeStamp uint64
	SM        uint32
	Mem       uint32
	Enc       uint32
	Dec       uint32
}

// device is the per-GPU NVML surface the collector uses.
type device interface {
	Info() (deviceInfo, ret)
	Utilization() (gpu, mem uint32, r ret)
	Memory() (total, used, free uint64, r ret)
	EncoderDecoder() (enc, dec uint32, r ret)
	Temperature() (celsius uint32, r ret)
	Power() (drawMW, limitMW uint32, r ret)
	Fan() (pct uint32, r ret)
	Clock(k clockKind) (mhz uint32, r ret)
	PCIe() (curGen, curWidth, maxGen, maxWidth int, r ret)
	PCIeThroughput() (rxKB, txKB uint32, r ret)
	MigEnabled() (bool, ret)
	GraphicsProcs() ([]procInfo, ret)
	ComputeProcs() ([]procInfo, ret)
	MPSProcs() ([]procInfo, ret)
	ProcUtil(lastSeen uint64) ([]utilSample, ret)
}

// nvmlAPI is the library-level surface.
type nvmlAPI interface {
	Init() ret
	Shutdown() ret
	DeviceCount() (int, ret)
	Device(index int) (device, ret)
}

// unavailable is NVML_VALUE_NOT_AVAILABLE, the sentinel usedGpuMemory carries
// when the driver hides the value.
const unavailable = ^uint64(0)
