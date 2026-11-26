package gpu

import (
	"context"
	"time"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
)

// Feed adapts a Registry to the collectors.Collector contract so the GPU domain
// can run on its own goroutine like every other domain.
type Feed struct {
	reg        *Registry
	discovered bool
	name       string
}

// NewCollector wraps r. Call it once in cmd/mcmon.
func NewCollector(r *Registry) *Feed { return &Feed{reg: r, name: "gpu"} }

// Name implements collectors.Collector.
func (f *Feed) Name() string { return f.name }

// Collect performs discovery on the first call (so construction never blocks on
// sysfs or NVML) and then samples every tick.
func (f *Feed) Collect(ctx context.Context, now time.Time) ([]models.GPUSnapshot, error) {
	if !f.discovered {
		f.reg.Discover(ctx)
		f.discovered = true
	}
	return f.reg.Sample(ctx, now), nil
}

// TakeWarnings implements collectors.Warner.
func (f *Feed) TakeWarnings() []string { return f.reg.TakeWarnings() }

// Bindings exposes the per-device sysfs/hwmon files that were bound.
func (f *Feed) Bindings() map[string][]string { return f.reg.Bindings() }

// Registry returns the wrapped registry (used by main for Close).
func (f *Feed) Registry() *Registry { return f.reg }

var _ collectors.Collector[[]models.GPUSnapshot] = (*Feed)(nil)
