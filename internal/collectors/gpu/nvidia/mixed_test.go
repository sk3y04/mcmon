package nvidia

import (
	"context"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/models"
)

// fakeXe is a minimal Intel/xe DRM backend so the mixed-vendor registry can be
// exercised without a sysfs fixture.
type fakeXe struct{}

func (fakeXe) Vendor() models.Vendor { return models.VendorIntel }
func (fakeXe) Discover(context.Context) ([]models.GPUStatic, error) {
	return []models.GPUStatic{
		{ID: "0000:43:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc Pro B60"},
		{ID: "0000:63:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc Pro B60"},
	}, nil
}
func (fakeXe) SampleDevices(_ context.Context, now time.Time) ([]models.GPUDynamic, error) {
	return []models.GPUDynamic{{ID: "0000:43:00.0", At: now}, {ID: "0000:63:00.0", At: now}}, nil
}
func (fakeXe) Close() error      { return nil }
func (fakeXe) Drivers() []string { return []string{"xe"} }
func (fakeXe) DeviceByPDev(p string) (string, bool, bool) {
	return p, false, p == "0000:43:00.0" || p == "0000:63:00.0"
}
func (fakeXe) Map(r drmfd.Record, res drmfd.Result, i bool) models.GPUProcessUsage {
	return drmfd.MapXe(r, res, i)
}

// sweepOnce returns one fixed item list.
type sweepOnce struct{ items []gpu.FdinfoItem }

func (s sweepOnce) Sweep(context.Context, time.Time) ([]gpu.FdinfoItem, error) {
	return s.items, nil
}

func xeRec(pdev string, client, cyc, total uint64) drmfd.Record {
	return drmfd.Record{Driver: "xe", PDev: pdev, ClientID: client, HasClientID: true,
		Cycles: map[string]uint64{"rcs": cyc}, TotalCycles: map[string]uint64{"rcs": total},
		Mem: map[string]uint64{"drm-total-vram0": 8 << 20}}
}

func TestMixedRegistryNVMLAndTwoArc(t *testing.T) {
	nvDev := okDevice()
	nvDev.graphics = []procInfo{{PID: 7, Memory: 1 << 30}}
	nvDev.samples = []utilSample{{PID: 7, TimeStamp: 100, SM: 55}}

	nv := newWith(newFake(nvDev), Options{})
	items := []gpu.FdinfoItem{{PID: 7, Rec: xeRec("0000:43:00.0", 1, 0, 0)}}
	sw := &sweepOnce2{first: items, second: []gpu.FdinfoItem{
		{PID: 7, Rec: xeRec("0000:43:00.0", 1, 200, 1000)},
	}}

	r := gpu.NewRegistry(sw, nv, fakeXe{})
	r.Discover(context.Background())
	if len(r.Warnings) != 0 {
		t.Fatalf("warnings = %v", r.Warnings)
	}
	ctx := context.Background()
	r.Sample(ctx, time.Unix(1000, 0))
	nvDev.samples = []utilSample{{PID: 7, TimeStamp: 200, SM: 55}}
	snaps := r.Sample(ctx, time.Unix(1001, 0))
	if len(snaps) != 3 {
		t.Fatalf("devices = %d", len(snaps))
	}
	byID := map[string]models.GPUSnapshot{}
	for _, s := range snaps {
		byID[s.Static.ID] = s
	}
	nvSnap, ok := byID["0000:03:00.0"]
	if !ok {
		t.Fatalf("nvidia device missing: %v", byID)
	}
	if nvSnap.Static.Vendor != models.VendorNVIDIA {
		t.Errorf("vendor = %s", nvSnap.Static.Vendor)
	}
	if u := nvSnap.Procs[7]; u.GPUPct.V != 55 || u.MemoryBytes.V != 1<<30 {
		t.Errorf("nvidia pid = %+v", u)
	}
	if u := byID["0000:43:00.0"].Procs[7]; u.GPUPct.V != 20 {
		t.Errorf("arc pid = %+v (want 20%% from fdinfo)", u)
	}
	if _, ok := byID["0000:63:00.0"].Procs[7]; ok {
		t.Error("pid 7 must not be attributed to the idle Arc card")
	}
}

// sweepOnce2 returns a different list on each call.
type sweepOnce2 struct {
	first, second []gpu.FdinfoItem
	n             int
}

func (s *sweepOnce2) Sweep(context.Context, time.Time) ([]gpu.FdinfoItem, error) {
	s.n++
	if s.n == 1 {
		return s.first, nil
	}
	return s.second, nil
}
