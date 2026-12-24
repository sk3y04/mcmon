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

// TestGPULimitedBanner checks that the GPU snapshot's attribution flag reaches
// the persistent banner, and that Services (which shows no GPU data) hides it.
func TestGPULimitedBanner(t *testing.T) {
	m := newTestModel(t, 120, 40)
	next, _ := m.Update(GPUMsg{Snap: []models.GPUSnapshot{{AttributionLimited: true}}, At: time.Now()})
	m = next.(Model)
	if !m.gpuLimited {
		t.Fatal("AttributionLimited did not reach the model")
	}
	if out := m.render(); !strings.Contains(out, "GPU attribution limited") {
		t.Fatal("banner missing from the frame")
	}
	m.tab = tabServices
	if out := m.render(); strings.Contains(out, "GPU attribution limited") {
		t.Fatal("banner must be hidden on Services")
	}
}

// TestGPUBannerCapHintOnlyWhenNeeded pins the Intel hint: with a working device
// counter (CAP_PERFMON) the banner must not tell the user to grant it, even
// when hidden clients limit per-process attribution.
func TestGPUBannerCapHintOnlyWhenNeeded(t *testing.T) {
	m := newTestModel(t, 120, 40)
	intel := models.GPUSnapshot{Static: models.GPUStatic{Vendor: models.VendorIntel}, AttributionLimited: true}

	intel.Dynamic.UtilizationSrc = "device"
	next, _ := m.Update(GPUMsg{Snap: []models.GPUSnapshot{intel}, At: time.Now()})
	m = next.(Model)
	out := m.render()
	if !strings.Contains(out, "GPU attribution limited") {
		t.Fatal("banner missing")
	}
	if strings.Contains(out, "grant CAP_PERFMON") {
		t.Fatal("capability hint shown although the device counter is in use")
	}

	intel.Dynamic.UtilizationSrc = "process_sum"
	next, _ = m.Update(GPUMsg{Snap: []models.GPUSnapshot{intel}, At: time.Now()})
	m = next.(Model)
	if out := m.render(); !strings.Contains(out, "grant CAP_PERFMON") {
		t.Fatal("capability hint missing when utilisation is process-derived")
	}
}
