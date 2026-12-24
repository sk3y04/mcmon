package tui

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/models"
)

// TestVisibilityFlagsTrackTabs pins the split between the process table and the
// GPU fdinfo sweep: the Performance tab shows GPU utilisation (and, on Intel
// without CAP_PERFMON, that utilisation is derived from the sweep) but does not
// need the process table at full rate. Services needs neither.
func TestVisibilityFlagsTrackTabs(t *testing.T) {
	var proc, gpu atomic.Bool
	m := New(Options{Hostname: hostname, Interval: time.Second,
		ProcVisible: &proc, GPUVisible: &gpu})
	m.width, m.height = 120, 40

	// New starts on Performance: GPU data is visible, the process table is not.
	if !gpu.Load() {
		t.Fatal("GPU visibility must be true on the initial Performance tab")
	}
	if proc.Load() {
		t.Fatal("process visibility must be false on the initial Performance tab")
	}

	m = press(t, m, "2") // Apps
	if !gpu.Load() || !proc.Load() {
		t.Fatalf("Apps visibility gpu=%v proc=%v, want both true", gpu.Load(), proc.Load())
	}

	m = press(t, m, "4") // Services
	if gpu.Load() || proc.Load() {
		t.Fatalf("Services visibility gpu=%v proc=%v, want both false", gpu.Load(), proc.Load())
	}

	m = press(t, m, "1") // back to Performance
	if !gpu.Load() || proc.Load() {
		t.Fatalf("Performance visibility gpu=%v proc=%v, want gpu=true proc=false", gpu.Load(), proc.Load())
	}
}

// TestGPUAttributionLimitedHasNoTopBanner confirms AttributionLimited stays on
// the stored GPU snapshot (for JSON / callers) without adding a persistent top
// banner row to the interactive TUI.
func TestGPUAttributionLimitedHasNoTopBanner(t *testing.T) {
	m := newTestModel(t, 120, 40)
	intel := models.GPUSnapshot{
		Static:             models.GPUStatic{ID: "0000:43:00.0", Vendor: models.VendorIntel, Name: "Arc"},
		Dynamic:            models.GPUDynamic{UtilizationPct: models.Some(5.0), UtilizationSrc: "process_sum"},
		AttributionLimited: true,
	}
	next, _ := m.Update(GPUMsg{Snap: []models.GPUSnapshot{intel}, At: time.Now()})
	m = next.(Model)
	if len(m.gpus) != 1 || !m.gpus[0].AttributionLimited {
		t.Fatalf("AttributionLimited not preserved on GPU snapshot: %+v", m.gpus)
	}
	if out := m.render(); strings.Contains(out, "GPU attribution limited") {
		t.Fatal("unexpected GPU attribution top banner in TUI frame")
	}
}
