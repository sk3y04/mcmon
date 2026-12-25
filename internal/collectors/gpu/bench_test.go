package gpu

import (
	"context"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/drmfd"
	"github.com/sk3y04/mcmon/internal/models"
)

// BenchmarkRegistrySampleNonDRM measures Registry.Sample when only a non-DRM
// vendor (e.g. NVIDIA/NVML) is active alongside a real /proc fdinfo sweeper.
func BenchmarkRegistrySampleNonDRM(b *testing.B) {
	proc := b.TempDir()
	sw := NewSweeper(drmfd.SweeperOptions{ProcRoot: proc, Workers: 2, RescanIdle: 1})
	r := NewRegistry(sw, &probeNV{val: 25})
	ctx := context.Background()
	r.Discover(ctx)
	t0 := time.Unix(1000, 0)
	r.Sample(ctx, t0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		snaps := r.Sample(ctx, t0.Add(time.Duration(i+1)*time.Second))
		if len(snaps) != 1 || snaps[0].Static.Vendor != models.VendorNVIDIA {
			b.Fatalf("unexpected snaps: %+v", snaps)
		}
	}
}
