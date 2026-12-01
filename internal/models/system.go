package models

import "time"

// CPUSnapshot mirrors magpie.cpu (types/src/cpu.proto) plus Go extras.
type CPUSnapshot struct {
	At              time.Time `json:"at"`
	Name            string    `json:"name"`
	Sockets         int       `json:"sockets"`
	LogicalCPUs     int       `json:"logical_cpus"`
	UtilizationPct  float64   `json:"utilization_pct"`       // 0..100
	KernelPct       float64   `json:"kernel_pct"`            // 0..100
	PerThreadPct    []float64 `json:"per_thread_pct"`        // len == LogicalCPUs
	PerThreadKernel []float64 `json:"per_thread_kernel_pct"` // len == LogicalCPUs
	// PerThreadTempC is the per-logical-CPU temperature when the platform
	// exposes per-core sensors (Intel coretemp). It stays nil on drivers that
	// only report a package/CCD temperature (AMD k10temp), so the UI can tell
	// a real per-core reading from the package fallback.
	PerThreadTempC []Opt[float64]  `json:"per_thread_temp_c,omitempty"`
	FreqMHz        Opt[float64]    `json:"freq_mhz"`
	FreqSource     string          `json:"freq_source"` // "cpufreq" | "cpuinfo" | "bogomips"
	BaseFreqMHz    Opt[float64]    `json:"base_freq_mhz"`
	Governor       Opt[string]     `json:"governor"`
	ScalingDriver  Opt[string]     `json:"scaling_driver"`
	EPP            Opt[string]     `json:"epp"`
	TempC          Opt[float64]    `json:"temp_c"`
	PowerW         Opt[float64]    `json:"power_w"`
	Virtualization Opt[string]     `json:"virtualization"`
	IsVM           bool            `json:"is_vm"`
	L1Bytes        Opt[uint64]     `json:"l1_bytes"`
	L2Bytes        Opt[uint64]     `json:"l2_bytes"`
	L3Bytes        Opt[uint64]     `json:"l3_bytes"`
	L4Bytes        Opt[uint64]     `json:"l4_bytes"`
	Processes      int             `json:"processes"`
	Threads        int             `json:"threads"`
	Handles        Opt[uint64]     `json:"handles"`
	UptimeSeconds  uint64          `json:"uptime_s"`
	LoadAvg        [3]Opt[float64] `json:"load_avg"` // 1, 5, 15 min; spec extension (not in Magpie)
}

// MemorySnapshot mirrors magpie.memory plus the client composition formulas.
type MemorySnapshot struct {
	At             time.Time   `json:"at"`
	Total          uint64      `json:"total"`
	Available      uint64      `json:"available"`
	Free           uint64      `json:"free"`
	Used           uint64      `json:"used"`     // Total - Available (see spec 1.2)
	Modified       uint64      `json:"modified"` // min(Dirty, Total-Used)
	Standby        uint64      `json:"standby"`  // saturating(Total-Free-Used-Modified)
	Buffers        uint64      `json:"buffers"`
	Cached         uint64      `json:"cached"`
	Dirty          uint64      `json:"dirty"`
	SwapTotal      uint64      `json:"swap_total"`
	SwapUsed       uint64      `json:"swap_used"`
	ZramOrig       uint64      `json:"zram_orig"`
	ZramCompr      uint64      `json:"zram_compr"`
	Zswap          uint64      `json:"zswap"`
	Zswapped       uint64      `json:"zswapped"`
	ARCUsed        Opt[uint64] `json:"arc_used"`
	HugePagesTotal uint64      `json:"hugepages_total"`
	HugePagesFree  uint64      `json:"hugepages_free"`
}

// DiskSnapshot is one block device.
type DiskSnapshot struct {
	ID            string      `json:"id"` // "nvme0n1"
	Model         Opt[string] `json:"model"`
	Kind          string      `json:"kind"` // nvme|ssd|hdd|mmc|floppy|optical|unknown
	CapacityBytes Opt[uint64] `json:"capacity_bytes"`
	BusyPct       float64     `json:"busy_pct"`
	ReadBps       float64     `json:"read_bps"`
	WriteBps      float64     `json:"write_bps"`
	ReadTotal     uint64      `json:"read_total"`
	WriteTotal    uint64      `json:"write_total"`
	ResponseMs    float64     `json:"response_ms"`
	Mounts        []string    `json:"mounts,omitempty"`
}

// NetSnapshot is one network interface.
type NetSnapshot struct {
	Name         string      `json:"name"`
	Kind         string      `json:"kind"`
	RxBps        float64     `json:"rx_bps"`
	TxBps        float64     `json:"tx_bps"`
	RxTotal      uint64      `json:"rx_total"`
	TxTotal      uint64      `json:"tx_total"`
	LinkSpeedBps Opt[uint64] `json:"link_speed_bps"` // Mbit/s*1e6/8
	Addrs        []string    `json:"addrs,omitempty"`
}
