package aggregator

import (
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

func mkProc(pid uint32, cpu float64, mem uint64, kids ...uint32) *models.Process {
	return &models.Process{PID: pid, Children: kids,
		Usage: models.UsageStats{CPUPct: cpu, MemoryBytes: mem}}
}

func TestBuildMergesGPUsAcrossVendors(t *testing.T) {
	procs := map[uint32]*models.Process{7: mkProc(7, 1, 10)}
	gpus := []models.GPUSnapshot{
		{Static: models.GPUStatic{ID: "0000:01:00.0", Vendor: models.VendorNVIDIA},
			Procs: map[uint32]models.GPUProcessUsage{
				7: {PID: 7, GPUPct: models.Some(55.0), MemoryBytes: models.Some(uint64(1) << 30)},
			}},
		{Static: models.GPUStatic{ID: "0000:43:00.0", Vendor: models.VendorIntel},
			Procs: map[uint32]models.GPUProcessUsage{
				7: {PID: 7, GPUPct: models.Some(20.0), MemoryBytes: models.Some(uint64(512) << 20)},
			}},
	}
	table, _ := Build(procs, gpus, nil, time.Unix(0, 0))
	if !table.At.Equal(time.Unix(0, 0)) {
		t.Errorf("at = %v", table.At)
	}
	u := table.Procs[7].Usage
	if u.GPUPct != 75 {
		t.Errorf("gpu%% = %v", u.GPUPct)
	}
	if u.GPUMemBytes != uint64(1)<<30+uint64(512)<<20 {
		t.Errorf("gpu mem = %d", u.GPUMemBytes)
	}
	if len(table.Apps) != 0 {
		t.Errorf("apps = %v", table.Apps)
	}
}

func TestBuildAppStatsDedupe(t *testing.T) {
	procs := map[uint32]*models.Process{
		100: mkProc(100, 1, 10, 101, 102),
		101: mkProc(101, 2, 20),
		102: mkProc(102, 3, 30, 103),
		103: mkProc(103, 4, 40),
	}
	primary, u := AppStats(procs, []uint32{100, 101, 102})
	if len(primary) != 1 || primary[0] != 100 {
		t.Fatalf("primary = %v", primary)
	}
	if u.MemoryBytes != 100 {
		t.Fatalf("usage = %+v", u)
	}
	if _, dedup, naive := AppStatsWithNaive(procs, []uint32{103, 100, 103}); sameUsage(naive, dedup) {
		t.Error("two overlapping primaries must report a changed total")
	}
	if _, dedup, naive := AppStatsWithNaive(procs, []uint32{100, 101, 102}); !sameUsage(naive, dedup) {
		t.Error("a single primary cannot double count")
	}
}

func TestBuildSumRule(t *testing.T) {
	procs := map[uint32]*models.Process{
		1:  mkProc(1, 0, 0, 10),
		10: mkProc(10, 1, 100, 11),
		11: mkProc(11, 1, 50),
	}
	table, _ := Build(procs, nil, nil, time.Unix(0, 0))
	_ = table
	// Directly assert the invariant the TUI relies on: the app total equals the
	// merged subtree of its primaries with every PID counted once.
	primary, u := AppStats(procs, []uint32{10, 11})
	if len(primary) != 1 || primary[0] != 10 {
		t.Fatalf("primary = %v", primary)
	}
	if u.MemoryBytes != 150 || u.CPUPct != 2 {
		t.Fatalf("usage = %+v", u)
	}
}

// TestBuildIsIdempotent is the regression test for Build mutating the process
// GPU fields with +=: a second Build over the same processes doubled them.
func TestBuildIsIdempotent(t *testing.T) {
	procs := map[uint32]*models.Process{
		100: mkProc(100, 1, 10),
	}
	gpus := []models.GPUSnapshot{
		{Static: models.GPUStatic{ID: "0000:01:00.0"},
			Procs: map[uint32]models.GPUProcessUsage{
				100: {PID: 100, GPUPct: models.Some(12.5), MemoryBytes: models.Some(uint64(1 << 20)), Valid: true},
			}},
	}
	first, _ := Build(procs, gpus, nil, time.Unix(0, 0))
	if got := first.Procs[100].Usage.GPUPct; got != 12.5 {
		t.Fatalf("first build GPUPct = %v, want 12.5", got)
	}
	second, _ := Build(procs, gpus, nil, time.Unix(1, 0))
	if got := second.Procs[100].Usage.GPUPct; got != 12.5 {
		t.Fatalf("second build GPUPct = %v, want 12.5 (double counting)", got)
	}
	if got := second.Procs[100].Usage.GPUMemBytes; got != 1<<20 {
		t.Fatalf("second build GPUMemBytes = %d, want %d", got, 1<<20)
	}
}
