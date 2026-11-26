package gpu_test

import (
	"context"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu"
	"github.com/example/mcmon/internal/collectors/gpu/amd"
	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/collectors/gpu/intel"
	"github.com/example/mcmon/internal/models"
)

const fixtureSys = "../../testdata/sys"

// sweepOnce returns the same items on every call.
type sweepOnce struct{ items []gpu.FdinfoItem }

func (s sweepOnce) Sweep(context.Context, time.Time) ([]gpu.FdinfoItem, error) {
	return s.items, nil
}

func rec(driver, pdev string, client uint64) drmfd.Record {
	r := drmfd.Record{Driver: driver, PDev: pdev, ClientID: client, HasClientID: true}
	if driver == "xe" {
		r.Cycles = map[string]uint64{"rcs": 0}
		r.TotalCycles = map[string]uint64{"rcs": 1}
	} else {
		r.EngineNS = map[string]uint64{"gfx": 0}
		r.Mem = map[string]uint64{"drm-memory-vram": 1 << 20}
	}
	return r
}

func TestMixedRigThreeDevices(t *testing.T) {
	r := gpu.NewRegistry(nil,
		amd.NewWithOptions(amd.Options{SysRoot: fixtureSys}),
		intel.NewWithOptions(intel.Options{SysRoot: fixtureSys}),
	)
	r.Discover(context.Background())
	if len(r.Warnings) != 0 {
		t.Fatalf("warnings = %v", r.Warnings)
	}
	snaps := r.Sample(context.Background(), time.Unix(1000, 0))
	if len(snaps) != 3 {
		t.Fatalf("devices = %d", len(snaps))
	}
	wantIDs := []string{"0000:03:00.0", "0000:04:00.0", "0000:0a:00.0"}
	wantVendors := []models.Vendor{models.VendorIntel, models.VendorIntel, models.VendorAMD}
	wantDrivers := []string{"xe", "i915", "amdgpu"}
	for i := range snaps {
		if snaps[i].Static.ID != wantIDs[i] {
			t.Errorf("device %d id = %s, want %s", i, snaps[i].Static.ID, wantIDs[i])
		}
		if snaps[i].Static.Vendor != wantVendors[i] {
			t.Errorf("device %d vendor = %s", i, snaps[i].Static.Vendor)
		}
		if snaps[i].Static.Driver != wantDrivers[i] {
			t.Errorf("device %d driver = %s", i, snaps[i].Static.Driver)
		}
	}
	if b := r.Bindings(); len(b["0000:0a:00.0"]) == 0 || len(b["0000:03:00.0"]) == 0 {
		t.Errorf("bindings = %v", b)
	}
}

func TestFdinfoAttributionAcrossVendors(t *testing.T) {
	items := []gpu.FdinfoItem{
		{PID: 10, Rec: rec("xe", "0000:03:00.0", 1)},
		{PID: 11, Rec: rec("amdgpu", "0000:0a:00.0", 2)},
		{PID: 12, Rec: rec("i915", "0000:04:00.0", 3)},
	}
	r := gpu.NewRegistry(sweepOnce{items: items},
		amd.NewWithOptions(amd.Options{SysRoot: fixtureSys}),
		intel.NewWithOptions(intel.Options{SysRoot: fixtureSys}),
	)
	r.Discover(context.Background())
	ctx := context.Background()
	r.Sample(ctx, time.Unix(1000, 0)) // first sight: no percentages
	snaps := r.Sample(ctx, time.Unix(1001, 0))

	byID := map[string]models.GPUSnapshot{}
	for _, s := range snaps {
		byID[s.Static.ID] = s
	}
	if _, ok := byID["0000:03:00.0"].Procs[10]; !ok {
		t.Errorf("xe pid missing: %+v", byID["0000:03:00.0"].Procs)
	}
	if _, ok := byID["0000:0a:00.0"].Procs[11]; !ok {
		t.Errorf("amd pid missing: %+v", byID["0000:0a:00.0"].Procs)
	}
	if _, ok := byID["0000:04:00.0"].Procs[12]; !ok {
		t.Errorf("i915 pid missing: %+v", byID["0000:04:00.0"].Procs)
	}
}

func TestFeedRunsDiscoveryOnFirstCollect(t *testing.T) {
	r := gpu.NewRegistry(nil, intel.NewWithOptions(intel.Options{SysRoot: fixtureSys}))
	f := gpu.NewCollector(r)
	snaps, err := f.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 {
		t.Fatalf("devices = %d", len(snaps))
	}
}

func TestAbsentVendorsAreSilent(t *testing.T) {
	r := gpu.NewRegistry(nil,
		amd.NewWithOptions(amd.Options{SysRoot: t.TempDir()}),
		intel.NewWithOptions(intel.Options{SysRoot: t.TempDir()}),
	)
	r.Discover(context.Background())
	if len(r.Warnings) != 0 {
		t.Fatalf("absent vendors must not warn: %v", r.Warnings)
	}
	if got := r.Sample(context.Background(), time.Unix(0, 0)); len(got) != 0 {
		t.Fatalf("devices = %d", len(got))
	}
}
