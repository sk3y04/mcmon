package intel

import (
	"path/filepath"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

// i915Clocks reads the GT frequencies. gt_cur_freq_mhz and gt_max_freq_mhz sit
// next to device/ (on the card node), not inside it.
func i915Clocks(cardPath string) (cur, maxClock, mem models.Opt[float64]) {
	if cardPath == "" {
		return cur, maxClock, mem
	}
	if v, ok := sysfsutil.ReadUint(filepath.Join(cardPath, "gt_cur_freq_mhz")); ok && v > 0 {
		cur = models.Some(float64(v))
	}
	if v, ok := sysfsutil.ReadUint(filepath.Join(cardPath, "gt_max_freq_mhz")); ok && v > 0 {
		maxClock = models.Some(float64(v))
	}
	if v, ok := sysfsutil.ReadUint(filepath.Join(cardPath, "gt", "gt0", "mem_RP0_freq_mhz")); ok && v > 0 {
		mem = models.Some(float64(v))
	}
	return cur, maxClock, mem
}
