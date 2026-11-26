package gpu_test

import (
	"context"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/collectors/gpu/intel"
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

// countingSweeper records how often the fdinfo walk actually ran.
type countingSweeper struct {
	calls int
	items []gpu.FdinfoItem
}

func (c *countingSweeper) Sweep(context.Context, time.Time) ([]gpu.FdinfoItem, error) {
	c.calls++
	return c.items, nil
}

// TestSweepEveryThinsTheWalk is the regression test for --gpu-proc-every being
// parsed and then ignored: with N=3 the walk must run on the first tick and then
// every third one, carrying the previous attribution in between.
func TestSweepEveryThinsTheWalk(t *testing.T) {
	sw := &countingSweeper{items: []gpu.FdinfoItem{{PID: 10, Rec: rec("xe", "0000:03:00.0", 1)}}}
	r := gpu.NewRegistry(sw, intel.NewWithOptions(intel.Options{SysRoot: fixtureSys}))
	r.SetSweepEvery(3)
	ctx := context.Background()
	r.Discover(ctx)

	first := r.Sample(ctx, time.Unix(1000, 0)) // tick 1: forced sweep
	if sw.calls != 1 {
		t.Fatalf("first tick must sweep, calls = %d", sw.calls)
	}
	if len(first) == 0 || len(first[0].Procs) == 0 {
		t.Fatalf("first tick has no process attribution: %+v", first)
	}

	second := r.Sample(ctx, time.Unix(1001, 0)) // tick 2: skip
	if sw.calls != 1 {
		t.Fatalf("sweep calls = %d on a skip tick, want 1", sw.calls)
	}
	if len(second) == 0 || len(second[0].Procs) == 0 {
		t.Fatalf("process attribution not carried between sweeps: %+v", second)
	}

	r.Sample(ctx, time.Unix(1002, 0)) // tick 3: sweep
	if sw.calls != 2 {
		t.Fatalf("sweep calls = %d after the third tick, want 2", sw.calls)
	}

	// N < 1 means every tick.
	sw2 := &countingSweeper{}
	r2 := gpu.NewRegistry(sw2, intel.NewWithOptions(intel.Options{SysRoot: fixtureSys}))
	r2.SetSweepEvery(0)
	r2.Discover(ctx)
	r2.Sample(ctx, time.Unix(2000, 0))
	r2.Sample(ctx, time.Unix(2001, 0))
	if sw2.calls != 2 {
		t.Fatalf("every=0 must sweep every tick, got %d calls", sw2.calls)
	}
}
