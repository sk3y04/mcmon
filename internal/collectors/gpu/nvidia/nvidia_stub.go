//go:build !cgo || !nvml || nonvml

package nvidia

import (
	"context"
	"os"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/models"
)

// Collector is the no-op NVIDIA backend used when the build does not include
// NVML (default, CGO_ENABLED=0, or -tags nonvml). Discover always reports the
// vendor as absent.
type Collector struct{}

func New() *Collector { return &Collector{} }

func (*Collector) Vendor() models.Vendor { return models.VendorNVIDIA }
func (*Collector) Discover(context.Context) ([]models.GPUStatic, error) {
	return nil, gpu.ErrVendorAbsent
}
func (*Collector) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return nil, nil
}
func (*Collector) SampleProcesses(context.Context, time.Time) (map[string]map[uint32]models.GPUProcessUsage, error) {
	return nil, nil
}
func (*Collector) Close() error { return nil }

// AbsentReason reports a warning when an NVIDIA kernel driver is present but
// this binary cannot query it (spec 2.4 degradation matrix).
func (*Collector) AbsentReason() string {
	if _, err := os.Stat("/sys/bus/pci/drivers/nvidia"); err == nil {
		return "nvidia support not compiled in (rebuild with -tags nvml)"
	}
	return ""
}

var _ gpu.GPUCollector = (*Collector)(nil)
