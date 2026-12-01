package gpu

import (
	"context"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

// TestSweepEveryKeepsBaselines is the regression test for the tracker wipe:
// with SetSweepEvery(2), sweeps run on ticks 1,2,4,... Tick 3 does not sweep
// and must NOT rotate the tracker generations, or the tick-4 sweep sees every
// client as first-sight and per-process GPU% can never be computed.
func TestSweepEveryKeepsBaselines(t *testing.T) {
	sw := &fakeSweep{items: [][]FdinfoItem{
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 0, 1000)}},    // tick 1
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 500, 2000)}},  // tick 2
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 1000, 3000)}}, // tick 4 (after gap)
	}}
	r := NewRegistry(sw, fakeXe{})
	r.SetSweepEvery(2)
	r.Discover(context.Background())
	now := time.Unix(10, 0)
	r.Sample(context.Background(), now)                           // tick 1: baseline
	r.Sample(context.Background(), now.Add(time.Second))          // tick 2: 50%
	r.Sample(context.Background(), now.Add(2*time.Second))        // tick 3: no sweep
	got := r.Sample(context.Background(), now.Add(3*time.Second)) // tick 4: 50%
	u := got[0].Procs[1]
	if !u.GPUPct.OK || u.GPUPct.V != 50 {
		t.Fatalf("per-process GPU%% lost across a non-sweep tick: %+v", u)
	}
}

// probeNV is a vendor with its own fresh per-process source every tick.
type probeNV struct{ val uint64 }

func (p *probeNV) Vendor() models.Vendor { return models.VendorNVIDIA }
func (p *probeNV) Discover(context.Context) ([]models.GPUStatic, error) {
	return []models.GPUStatic{{ID: "nv0", Vendor: models.VendorNVIDIA, Driver: "nvidia"}}, nil
}
func (p *probeNV) SampleDevices(context.Context, time.Time) ([]models.GPUDynamic, error) {
	return []models.GPUDynamic{{ID: "nv0"}}, nil
}
func (p *probeNV) SampleProcesses(context.Context, time.Time) (map[string]map[uint32]models.GPUProcessUsage, error) {
	return map[string]map[uint32]models.GPUProcessUsage{
		"nv0": {9: {PID: 9, GPUPct: models.Some(float64(p.val)), Valid: true}},
	}, nil
}
func (p *probeNV) Close() error { return nil }

// TestNonSweepTickKeepsVendorDataFresh is the regression test for the stale
// map clobber: between sweeps the carried fdinfo attribution must be merged
// with the freshly sampled vendor process map, never substituted for it.
func TestNonSweepTickKeepsVendorDataFresh(t *testing.T) {
	sw := &fakeSweep{items: [][]FdinfoItem{{}}}
	nv := &probeNV{val: 10}
	r := NewRegistry(sw, nv)
	r.SetSweepEvery(3)
	r.Discover(context.Background())
	now := time.Unix(10, 0)
	r.Sample(context.Background(), now)                         // tick 1: sweep
	nv.val = 77                                                 // fresh NVML data for tick 2
	got := r.Sample(context.Background(), now.Add(time.Second)) // tick 2: no sweep
	if u := got[0].Procs[9]; u.GPUPct.Or(-1) != 77 {
		t.Fatalf("fresh vendor process data clobbered by stale carry: %+v", u)
	}
}
