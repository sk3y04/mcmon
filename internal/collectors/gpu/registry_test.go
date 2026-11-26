package gpu

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/models"
)

// fakeXe is an Intel/xe-like DRM backend with no device-level utilisation.
type fakeXe struct{}

func (fakeXe) Vendor() models.Vendor { return models.VendorIntel }
func (fakeXe) Discover(context.Context) ([]models.GPUStatic, error) {
	return []models.GPUStatic{{ID: "0000:03:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc B60"},
		{ID: "0000:04:00.0", Vendor: models.VendorIntel, Driver: "xe", Name: "Arc B60"}}, nil
}
func (fakeXe) SampleDevices(_ context.Context, now time.Time) ([]models.GPUDynamic, error) {
	return []models.GPUDynamic{{ID: "0000:03:00.0"}, {ID: "0000:04:00.0"}}, nil
}
func (fakeXe) Close() error      { return nil }
func (fakeXe) Drivers() []string { return []string{"xe"} }
func (fakeXe) DeviceByPDev(p string) (string, bool, bool) {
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

func xeRec(pdev string, client, cyc, tot uint64) drmfd.Record {
	return drmfd.Record{Driver: "xe", PDev: pdev, ClientID: client, HasClientID: true,
		Cycles: map[string]uint64{"rcs": cyc}, TotalCycles: map[string]uint64{"rcs": tot}}
}

func TestMixedVendorsAbsentNVIDIAAndTwoArc(t *testing.T) {
	sw := &fakeSweep{items: [][]FdinfoItem{
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 0, 0)}, {PID: 2, Rec: xeRec("0000:04:00.0", 1, 0, 0)}},
		{{PID: 1, Rec: xeRec("0000:03:00.0", 1, 500, 1000)},
			{PID: 1, Rec: xeRec("0000:03:00.0", 1, 500, 1000)}, // dup fd of same client
			{PID: 2, Rec: xeRec("0000:04:00.0", 1, 100, 1000)}},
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

var _ = errors.Is
