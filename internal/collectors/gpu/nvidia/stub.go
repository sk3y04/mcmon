//go:build !cgo || !nvml || nonvml

package nvidia

import "os"

// New builds the no-NVML collector. Discover always reports the vendor as
// absent, which the registry treats as "no NVIDIA hardware here".
func New() *Collector { return NewWithOptions(Options{}) }

// NewWithOptions builds the no-NVML collector with custom roots.
func NewWithOptions(o Options) *Collector {
	c := newWith(nil, o)
	// Warn only when there is something to warn about: an NVIDIA kernel driver
	// is loaded but this binary cannot query it (spec 2.4 degradation matrix).
	if _, err := os.Stat("/sys/bus/pci/drivers/nvidia"); err == nil {
		c.absentReason = "nvidia support not compiled in (rebuild with -tags nvml)"
	}
	return c
}
