package intel

import (
	"path/filepath"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// xeClocks reads the per-tile GT frequency counters. Unlike i915 these live
// under device/tile0/gt0/freq0 and are already in MHz.
func xeClocks(devDir string) (cur, maxClock models.Opt[float64]) {
	base := filepath.Join(devDir, "tile0", "gt0", "freq0")
	if v, ok := sysfsutil.ReadUint(filepath.Join(base, "cur_freq")); ok && v > 0 {
		cur = models.Some(float64(v))
	}
	if v, ok := sysfsutil.ReadUint(filepath.Join(base, "max_freq")); ok && v > 0 {
		maxClock = models.Some(float64(v))
	}
	return cur, maxClock
}
