package models

import "time"

// Vendor identifies the backend that owns a device.
type Vendor string

// Supported GPU vendors.
const (
	VendorNVIDIA Vendor = "nvidia"
	VendorAMD    Vendor = "amd"
	VendorIntel  Vendor = "intel"
)

// GPUKind is the per-process engine class (magpie.gpus.GpuProcess.kind).
type GPUKind uint8

// GPUKind bitflags describing which engine classes a process uses.
const (
	KindNone             GPUKind = 0
	KindGraphical        GPUKind = 1
	KindCompute          GPUKind = 2
	KindGraphicalCompute GPUKind = KindGraphical | KindCompute
)

// GPUStatic is discovered once.
type GPUStatic struct {
	ID                 string      `json:"id"` // lower-case PCI address "0000:03:00.0"
	Vendor             Vendor      `json:"vendor"`
	Driver             string      `json:"driver"` // nvidia|amdgpu|xe|i915
	Name               string      `json:"name"`
	VendorID           uint16      `json:"vendor_id"`
	DeviceID           uint16      `json:"device_id"`
	Integrated         bool        `json:"integrated"`
	CardPath           Opt[string] `json:"card_path"` // /sys/class/drm/cardN/device
	RenderNode         Opt[string] `json:"render_node"`
	EncodeDecodeShared bool        `json:"encode_decode_shared"`
	MaxPCIeGen         Opt[int]    `json:"max_pcie_gen"`
	MaxPCIeLanes       Opt[int]    `json:"max_pcie_lanes"`
}

// GPUDynamic is the device-level sample (magpie.gpus.Gpu dynamic fields).
type GPUDynamic struct {
	ID             string       `json:"id"`
	At             time.Time    `json:"at"`
	UtilizationPct Opt[float64] `json:"utilization_pct"`
	EncoderPct     Opt[float64] `json:"encoder_pct"`
	DecoderPct     Opt[float64] `json:"decoder_pct"`
	ClockMHz       Opt[float64] `json:"clock_mhz"`
	MaxClockMHz    Opt[float64] `json:"max_clock_mhz"`
	MemClockMHz    Opt[float64] `json:"mem_clock_mhz"`
	MaxMemClockMHz Opt[float64] `json:"max_mem_clock_mhz"`
	TempC          Opt[float64] `json:"temp_c"`
	PowerW         Opt[float64] `json:"power_w"`
	MaxPowerW      Opt[float64] `json:"max_power_w"`
	FanPct         Opt[float64] `json:"fan_pct"`
	FanRPM         Opt[float64] `json:"fan_rpm"`
	VRAMTotal      Opt[uint64]  `json:"vram_total"`
	VRAMUsed       Opt[uint64]  `json:"vram_used"`
	GTTTotal       Opt[uint64]  `json:"gtt_total"`
	GTTUsed        Opt[uint64]  `json:"gtt_used"`
	PCIeGen        Opt[int]     `json:"pcie_gen"`
	PCIeLanes      Opt[int]     `json:"pcie_lanes"`
	PCIeRxKiBs     Opt[float64] `json:"pcie_rx_kibs"`
	PCIeTxKiBs     Opt[float64] `json:"pcie_tx_kibs"`
	UtilizationSrc string       `json:"utilization_src"` // "device"|"process_sum"|"max(device,process_sum)"
}

// GPUProcessUsage is one PID on one device (magpie.gpus.GpuProcess).
type GPUProcessUsage struct {
	PID         uint32       `json:"pid"`
	Kind        GPUKind      `json:"kind"`
	MemoryBytes Opt[uint64]  `json:"memory_bytes"`
	GPUPct      Opt[float64] `json:"gpu_pct"`
	EncodePct   Opt[float64] `json:"encode_pct"`
	DecodePct   Opt[float64] `json:"decode_pct"`
	Valid       bool         `json:"valid"` // false on first sight of a client (no delta yet)
}

// GPUSnapshot is the unified multi-vendor view handed to the TUI.
type GPUSnapshot struct {
	Static  GPUStatic                  `json:"static"`
	Dynamic GPUDynamic                 `json:"dynamic"`
	Procs   map[uint32]GPUProcessUsage `json:"procs"`
	// AttributionLimited is true when at least one DRM client could not be
	// read (EACCES on /proc/<pid>/fd) during the last fdinfo sweep. Per-process
	// data, and any utilisation derived from it, is then a lower bound: work
	// done by other users is invisible.
	AttributionLimited bool `json:"attribution_limited,omitempty"`
}
