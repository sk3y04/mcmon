package models

import "time"

// Dump is the exact document printed by `--dump-json`.
// Field order and names are a stable contract used by the acceptance tests.
type Dump struct {
	SchemaVersion int                 `json:"schema_version"` // 1
	At            time.Time           `json:"at"`
	Hostname      string              `json:"hostname"`
	Kernel        string              `json:"kernel"`
	CPU           *CPUSnapshot        `json:"cpu,omitempty"`
	Memory        *MemorySnapshot     `json:"memory,omitempty"`
	Disks         []DiskSnapshot      `json:"disks,omitempty"`
	Networks      []NetSnapshot       `json:"networks,omitempty"`
	GPUs          []GPUSnapshot       `json:"gpus,omitempty"`
	Processes     *ProcessTable       `json:"processes,omitempty"`
	Services      []Service           `json:"services,omitempty"`
	Warnings      map[string][]string `json:"warnings,omitempty"` // domain -> messages
	Bindings      map[string][]string `json:"bindings,omitempty"` // device ID -> sysfs/hwmon files actually bound
}
