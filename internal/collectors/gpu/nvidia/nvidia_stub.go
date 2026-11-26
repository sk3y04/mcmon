//go:build !cgo || nonvml

package nvidia

import (
	"context"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/models"
)

// Collector is the no-op NVIDIA backend used when built without CGO or with
// -tags nonvml. Discover always reports the vendor as absent.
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

var _ gpu.GPUCollector = (*Collector)(nil)
