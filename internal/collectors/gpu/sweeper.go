package gpu

import (
	"context"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
)

// drmSweeper adapts drmfd.Sweeper to the FdinfoSweeper contract. It lives here
// because drmfd must not import this package (the registry imports drmfd).
type drmSweeper struct{ s *drmfd.Sweeper }

// NewSweeper builds the shared /proc fdinfo sweeper used by every DRM backend.
func NewSweeper(o drmfd.SweeperOptions) FdinfoSweeper {
	return &drmSweeper{s: drmfd.NewSweeper(o)}
}

func (d *drmSweeper) Sweep(ctx context.Context, now time.Time) ([]FdinfoItem, error) {
	items, err := d.s.Sweep(ctx, now)
	if err != nil {
		return nil, err
	}
	out := make([]FdinfoItem, len(items))
	for i, it := range items {
		out[i] = FdinfoItem{PID: it.PID, Rec: it.Rec}
	}
	return out, nil
}

// Warnings exposes the sweeper's accumulated non-fatal issues.
func (d *drmSweeper) Warnings() []string { return d.s.Warnings() }

// EACCESCount exposes how many PIDs refused fd/ in the last sweep, for the TUI
// "GPU attribution limited to current user" banner.
func (d *drmSweeper) EACCESCount() int { return d.s.EACCESCount() }

// Binder is implemented by collectors that can report which sysfs/hwmon files
// they actually bound (surfaced as `bindings` in --dump-json).
type Binder interface {
	Bindings() map[string][]string
}

// WarnTaker is implemented by collectors that accumulate non-fatal warnings.
type WarnTaker interface {
	TakeWarnings() []string
}

// Bindings merges the binding tables of every active collector.
func (r *Registry) Bindings() map[string][]string {
	out := map[string][]string{}
	for _, c := range r.active {
		if b, ok := c.(Binder); ok {
			for dev, files := range b.Bindings() {
				out[dev] = append(out[dev], files...)
			}
		}
	}
	return out
}

// TakeWarnings drains the warning buffers of every collector and of the
// registry itself.
func (r *Registry) TakeWarnings() []string {
	var out []string
	for _, c := range r.active {
		if w, ok := c.(WarnTaker); ok {
			out = append(out, w.TakeWarnings()...)
		}
	}
	out = append(out, r.Warnings...)
	r.Warnings = nil
	return out
}
