package models

import "time"

// ProcState is the /proc/<pid>/stat state letter, decoded.
type ProcState string

// Decoded Linux /proc/<pid>/stat process states.
const (
	StateRunning   ProcState = "running"
	StateSleeping  ProcState = "sleeping"
	StateDiskSleep ProcState = "sleeping_uninterruptible"
	StateZombie    ProcState = "zombie"
	StateStopped   ProcState = "stopped"
	StateTracing   ProcState = "tracing"
	StateDead      ProcState = "dead"
	StateWakeKill  ProcState = "wakekill"
	StateWaking    ProcState = "waking"
	StateParked    ProcState = "parked"
	StateUnknown   ProcState = "unknown"
)

// UsageStats mirrors magpie.processes.ProcessUsageStats. CPU is already
// normalised per --cpu-scale (machine: 0..100 total; core: 0..100*ncpu).
type UsageStats struct {
	CPUPct      float64 `json:"cpu_pct"`
	MemoryBytes uint64  `json:"memory_bytes"`
	SwapBytes   uint64  `json:"swap_bytes"`
	DiskBps     float64 `json:"disk_bps"`
	GPUPct      float64 `json:"gpu_pct"`       // sum across ALL GPUs and vendors
	GPUMemBytes uint64  `json:"gpu_mem_bytes"` // sum across ALL GPUs and vendors
}

// Merge adds o into s (types/src/processes.rs ProcessUsageStats::merge).
func (s *UsageStats) Merge(o UsageStats) {
	s.CPUPct += o.CPUPct
	s.MemoryBytes += o.MemoryBytes
	s.SwapBytes += o.SwapBytes
	s.DiskBps += o.DiskBps
	s.GPUPct += o.GPUPct
	s.GPUMemBytes += o.GPUMemBytes
}

// Process mirrors magpie.processes.Process.
type Process struct {
	PID        uint32     `json:"pid"`
	Parent     uint32     `json:"parent"`
	Name       string     `json:"name"`
	Cmd        []string   `json:"cmd"`
	Exe        string     `json:"exe"`
	State      ProcState  `json:"state"`
	StartTicks uint64     `json:"start_ticks"` // stat field 22; PID-reuse guard
	TaskCount  uint32     `json:"task_count"`
	Children   []uint32   `json:"children"`
	Usage      UsageStats `json:"usage"`
	Valid      bool       `json:"valid"` // false on first sight: CPU/disk deltas not yet known
}

// App mirrors magpie.apps.App plus the aggregated stats.
type App struct {
	ID      string     `json:"id"` // desktop id without ".desktop"
	Name    string     `json:"name"`
	Command string     `json:"command"` // canonical Exec path or ""
	PIDs    []uint32   `json:"pids"`    // sorted ascending
	Primary []uint32   `json:"primary"`
	Source  string     `json:"source"` // "cgroup" | "exe"
	Usage   UsageStats `json:"usage"`
}

// ProcessTable is one consistent process snapshot. The GPU fields of every
// Process.Usage are owned by aggregator.Build (see the package doc): Build
// mutates them in place and is idempotent; all other fields are read-only
// after publication.
type ProcessTable struct {
	At    time.Time           `json:"at"`
	Procs map[uint32]*Process `json:"procs"`
	Apps  []App               `json:"apps"`
}
