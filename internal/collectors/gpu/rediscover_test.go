package gpu_test

import (
	"context"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/models"
)

// fakeGpu is a vendor collector whose device set can change between Discover
// calls, which is how a hot-plug looks to the registry.
type fakeGpu struct {
	vendor models.Vendor
	devs   []models.GPUStatic
}

func (f *fakeGpu) Vendor() models.Vendor { return f.vendor }
func (f *fakeGpu) Discover(context.Context) ([]models.GPUStatic, error) {
	return append([]models.GPUStatic(nil), f.devs...), nil
}
func (f *fakeGpu) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	out := make([]models.GPUDynamic, 0, len(f.devs))
	for _, d := range f.devs {
		out = append(out, models.GPUDynamic{ID: d.ID, UtilizationPct: models.Some(1.0)})
	}
	return out, nil
}
func (f *fakeGpu) Close() error { return nil }

func dev(id string) models.GPUStatic {
	return models.GPUStatic{ID: id, Vendor: models.VendorIntel, Driver: "xe", Name: "fake " + id}
}

func ids(snaps []models.GPUSnapshot) []string {
	out := make([]string, 0, len(snaps))
	for _, s := range snaps {
		out = append(out, s.Static.ID)
	}
	return out
}

// TestRediscoverReplacesDeviceSet is the regression test for Discover being
// append-only: re-running it must drop vanished devices and add new ones.
func TestRediscoverReplacesDeviceSet(t *testing.T) {
	f := &fakeGpu{vendor: models.VendorIntel, devs: []models.GPUStatic{dev("A")}}
	r := gpu.NewRegistry(nil, f)
	ctx := context.Background()
	r.Discover(ctx)
	if got := ids(r.Sample(ctx, time.Unix(1, 0))); len(got) != 1 || got[0] != "A" {
		t.Fatalf("after first discover: %v", got)
	}

	f.devs = []models.GPUStatic{dev("B")}
	r.Discover(ctx)
	if got := ids(r.Sample(ctx, time.Unix(2, 0))); len(got) != 1 || got[0] != "B" {
		t.Fatalf("after re-discover: %v, want [B] (A must be gone)", got)
	}

	f.devs = []models.GPUStatic{dev("B"), dev("C")}
	r.Discover(ctx)
	if got := ids(r.Sample(ctx, time.Unix(3, 0))); len(got) != 2 || got[0] != "B" || got[1] != "C" {
		t.Fatalf("after hot-plug: %v, want [B C]", got)
	}
}

// TestFeedRediscoversOnUnknownDevice checks the fast path: a device that shows
// up in a vendor sample forces a re-discovery on the next tick.
func TestFeedRediscoversOnUnknownDevice(t *testing.T) {
	f := &fakeGpu{vendor: models.VendorIntel, devs: []models.GPUStatic{dev("A")}}
	r := gpu.NewRegistry(nil, f)
	feed := gpu.NewCollector(r)
	ctx := context.Background()
	t0 := time.Unix(1000, 0)

	if got := ids(mustCollect(t, feed, ctx, t0)); len(got) != 1 {
		t.Fatalf("first sample: %v", got)
	}
	// Hot-plug between ticks: the sample still lists A only, but the vendor now
	// reports B as well, which sets needsRediscover.
	f.devs = []models.GPUStatic{dev("A"), dev("B")}
	if got := ids(mustCollect(t, feed, ctx, t0.Add(time.Second))); len(got) != 1 {
		t.Fatalf("sample before re-discovery: %v, want [A]", got)
	}
	if !r.NeedsRediscover() {
		t.Fatal("unknown device did not flag a re-discovery")
	}
	if got := ids(mustCollect(t, feed, ctx, t0.Add(2*time.Second))); len(got) != 2 {
		t.Fatalf("sample after re-discovery: %v, want [A B]", got)
	}
}

// TestFeedRediscoveryInterval checks the slow path: a periodic re-enumeration
// catches a device that no vendor sample mentioned yet.
func TestFeedRediscoveryInterval(t *testing.T) {
	f := &fakeGpu{vendor: models.VendorIntel, devs: []models.GPUStatic{dev("A")}}
	r := gpu.NewRegistry(nil, f)
	feed := gpu.NewCollector(r)
	ctx := context.Background()
	t0 := time.Unix(2000, 0)

	mustCollect(t, feed, ctx, t0)
	f.devs = []models.GPUStatic{dev("A"), dev("B")}
	// Still one device: no sample has mentioned B, so only the timer can save us.
	if got := ids(mustCollect(t, feed, ctx, t0.Add(5*time.Second))); len(got) != 1 {
		t.Fatalf("before the interval: %v, want [A]", got)
	}
	f.devs = []models.GPUStatic{dev("A"), dev("B")}
	if got := ids(mustCollect(t, feed, ctx, t0.Add(31*time.Second))); len(got) != 2 {
		t.Fatalf("after the interval: %v, want [A B]", got)
	}
}

func mustCollect(t *testing.T, f *gpu.Feed, ctx context.Context, now time.Time) []models.GPUSnapshot {
	t.Helper()
	snaps, err := f.Collect(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	return snaps
}
