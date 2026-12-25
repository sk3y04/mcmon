package gpu

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/drmfd"
	"github.com/sk3y04/mcmon/internal/models"
)

// fakeXe is an Intel/xe-like DRM backend with no device-level utilisation.
type fakeXe struct{}

func (fakeXe) Vendor() models.Vendor { return models.VendorIntel }
func (fakeXe) Discover(context.Context) ([]models.GPUStatic, error) {
	return []models.GPUStatic{{ID: "0000:03:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc B60"},
		{ID: "0000:04:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc B60"}}, nil
}
func (fakeXe) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return []models.GPUDynamic{{ID: "0000:03:00.0"}, {ID: "0000:04:00.0"}}, nil
}
func (fakeXe) Close() error      { return nil }
func (fakeXe) Drivers() []string { return []string{"xe"} }
func (fakeXe) DeviceByPDev(p string) (id string, integrated, ok bool) {
	return p, false, p == "0000:03:00.0" || p == "0000:04:00.0"
}
func (fakeXe) Map(r drmfd.Record, res drmfd.Result, i bool) models.GPUProcessUsage {
	return drmfd.MapXe(r, res, i)
}

type absentNV struct{}

func (absentNV) Vendor() models.Vendor { return models.VendorNVIDIA }
func (absentNV) Discover(context.Context) ([]models.GPUStatic, error) {
	return nil, ErrVendorAbsent
}
func (absentNV) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return nil, nil
}
func (absentNV) Close() error { return nil }

type fakeSweep struct {
	items [][]FdinfoItem
	n     int
}

func (f *fakeSweep) Sweep(context.Context, time.Time) ([]FdinfoItem, error) {
	i := f.n
	f.n++
	return f.items[i], nil
}

// limitedSweep reports unreadable PIDs, as the real sweeper does when another
// user owns a DRM client.
type limitedSweep struct{ fakeSweep }

func (limitedSweep) EACCESCount() int { return 2 }

// TestAttributionLimitedOnlyForDRMVendors pins the banner source: a vendor
// that does not use the shared fdinfo sweep (NVIDIA) must not inherit an
// EACCES verdict from unrelated processes.
func TestAttributionLimitedOnlyForDRMVendors(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1, 0)

	drm := NewRegistry(&limitedSweep{fakeSweep{items: [][]FdinfoItem{{}}}}, fakeXe{})
	drm.Discover(ctx)
	for _, g := range drm.Sample(ctx, now) {
		if !g.AttributionLimited {
			t.Fatalf("%s: DRM device not marked limited", g.Static.ID)
		}
	}

	nv := NewRegistry(&limitedSweep{fakeSweep{items: [][]FdinfoItem{{}}}}, &probeNV{})
	nv.Discover(ctx)
	for _, g := range nv.Sample(ctx, now) {
		if g.AttributionLimited {
			t.Fatalf("%s: non-DRM vendor wrongly marked limited", g.Static.ID)
		}
	}

	mixed := NewRegistry(&limitedSweep{fakeSweep{items: [][]FdinfoItem{{}}}}, fakeXe{}, &probeNV{})
	mixed.Discover(ctx)
	for _, g := range mixed.Sample(ctx, now) {
		want := g.Static.Vendor != models.VendorNVIDIA
		if g.AttributionLimited != want {
			t.Fatalf("%s (%s): limited=%v, want %v", g.Static.ID, g.Static.Vendor,
				g.AttributionLimited, want)
		}
	}
}

// fakeXeCounter is a DRM backend that reports a device-level utilisation, as
// Intel's PMU does with CAP_PERFMON.
type fakeXeCounter struct{ fakeXe }

func (fakeXeCounter) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return []models.GPUDynamic{
		{ID: "0000:03:00.0", UtilizationPct: models.Some(float64(40))},
		{ID: "0000:04:00.0", UtilizationPct: models.Some(float64(40))},
	}, nil
}

func TestAttributionLimitedUsesDeviceCounter(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1, 0)

	// A device counter that agrees with the readable process sum must not light
	// the banner just because unrelated root PIDs are unreadable (EACCES).
	sw := &fakeSweep{items: [][]FdinfoItem{
		{},
		{{PID: 7, Rec: xeRec("0000:03:00.0", 0, 0)}},
		{{PID: 7, Rec: xeRec("0000:03:00.0", 400, 1000)}},
	}}
	r := NewRegistry(&limitedSweep{fakeSweep: *sw}, fakeXeCounter{})
	r.Discover(ctx)
	r.Sample(ctx, now)
	r.Sample(ctx, now.Add(time.Second))
	for _, g := range r.Sample(ctx, now.Add(2*time.Second)) {
		if g.Static.ID != "0000:03:00.0" {
			continue
		}
		if g.AttributionLimited {
			t.Fatalf("window matches process sum: banner must stay off (%+v)", g.Dynamic)
		}
	}
}

func xeRec(pdev string, cyc, tot uint64) drmfd.Record {
	return drmfd.Record{Driver: "xe", PDev: pdev, ClientID: 1, HasClientID: true,
		Cycles: map[string]uint64{"rcs": cyc}, TotalCycles: map[string]uint64{"rcs": tot}}
}

func TestMixedVendorsAbsentNVIDIAAndTwoArc(t *testing.T) {
	sw := &fakeSweep{items: [][]FdinfoItem{
		{{PID: 1, Rec: xeRec("0000:03:00.0", 0, 0)}, {PID: 2, Rec: xeRec("0000:04:00.0", 0, 0)}},
		{{PID: 1, Rec: xeRec("0000:03:00.0", 500, 1000)},
			{PID: 1, Rec: xeRec("0000:03:00.0", 500, 1000)}, // dup fd of same client
			{PID: 2, Rec: xeRec("0000:04:00.0", 100, 1000)}},
	}}
	r := NewRegistry(sw, fakeXe{}, absentNV{})
	r.Discover(context.Background())
	if len(r.Warnings) != 0 {
		t.Fatalf("absent vendor must not warn: %v", r.Warnings)
	}
	now := time.Unix(10, 0)
	r.Sample(context.Background(), now)
	got := r.Sample(context.Background(), now.Add(time.Second))
	if len(got) != 2 {
		t.Fatalf("devices=%d", len(got))
	}
	if got[0].Dynamic.UtilizationPct.V != 50 || got[1].Dynamic.UtilizationPct.V != 10 {
		t.Fatalf("util: %v %v", got[0].Dynamic.UtilizationPct, got[1].Dynamic.UtilizationPct)
	}
	// PID 1 on device 0: duplicate fd must NOT double the usage (would be 100).
	if got[0].Procs[1].GPUPct.V != 50 {
		t.Fatalf("pid1=%+v", got[0].Procs[1])
	}
}

func TestRegistrySkipsFdinfoWithoutDRMBackend(t *testing.T) {
	sw := &fakeSweep{items: [][]FdinfoItem{{}, {}}}
	r := NewRegistry(sw, &probeNV{val: 33})
	ctx := context.Background()
	r.Discover(ctx)
	now := time.Unix(100, 0)
	r.Sample(ctx, now)
	r.Sample(ctx, now.Add(time.Second))
	if sw.n != 0 {
		t.Fatalf("fdinfo sweeper ran %d times without any active DRM backend, want 0", sw.n)
	}
}

func TestRegistrySkipsFdinfoWhenProcsNotNeededAndDeviceUtilPresent(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(100, 0)

	// With a working device counter, SetProcsNeeded(false) stops sweeping after tick 1 confirms it.
	swCounter := &fakeSweep{items: [][]FdinfoItem{{}, {}, {}}}
	rCounter := NewRegistry(swCounter, fakeXeCounter{})
	rCounter.Discover(ctx)
	rCounter.SetProcsNeeded(false)
	rCounter.Sample(ctx, now)
	rCounter.Sample(ctx, now.Add(time.Second))
	rCounter.Sample(ctx, now.Add(2*time.Second))
	if swCounter.n != 1 {
		t.Fatalf("sweeps with device util and procs unneeded = %d, want 1", swCounter.n)
	}

	// Without a device counter (e.g. Intel without CAP_PERFMON), fdinfo must keep running.
	swFallback := &fakeSweep{items: [][]FdinfoItem{{}, {}, {}}}
	rFallback := NewRegistry(swFallback, fakeXe{})
	rFallback.Discover(ctx)
	rFallback.SetProcsNeeded(false)
	rFallback.Sample(ctx, now)
	rFallback.Sample(ctx, now.Add(time.Second))
	rFallback.Sample(ctx, now.Add(2*time.Second))
	if swFallback.n != 3 {
		t.Fatalf("sweeps without device util = %d, want 3 (headline util relies on fdinfo)", swFallback.n)
	}
}

var _ = errors.Is
