package aggregator

import (
	"testing"

	"github.com/example/mcmon/internal/models"
)

func proc(gpu float64, mem uint64) models.GPUProcessUsage {
	return models.GPUProcessUsage{Valid: true, GPUPct: models.Some(gpu), MemoryBytes: models.Some(mem)}
}

func TestIntelNoDeviceCounter(t *testing.T) {
	d := models.GPUDynamic{VRAMTotal: models.Some(uint64(16 << 30))}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(30, 100), 2: proc(40, 200)})
	if d.UtilizationPct.V != 70 || d.UtilizationSrc != "process_sum" || d.VRAMUsed.V != 300 {
		t.Fatalf("%+v", d)
	}
}

func TestSumCappedAndMaxWithDevice(t *testing.T) {
	d := models.GPUDynamic{UtilizationPct: models.Some(10.0)}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(80, 0), 2: proc(80, 0)})
	if d.UtilizationPct.V != 100 || d.UtilizationSrc != "max(device,process_sum)" {
		t.Fatalf("%+v", d)
	}
	d = models.GPUDynamic{UtilizationPct: models.Some(90.0)}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(20, 0)})
	if d.UtilizationPct.V != 90 {
		t.Fatalf("%+v", d)
	}
}

func TestInvalidFirstSightIgnored(t *testing.T) {
	d := models.GPUDynamic{}
	p := proc(99, 0)
	p.Valid = false
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: p})
	if d.UtilizationPct.V != 0 {
		t.Fatalf("%+v", d)
	}
}

func TestUsedExceedingTotalLeftUnknown(t *testing.T) {
	d := models.GPUDynamic{VRAMTotal: models.Some(uint64(100))}
	FixDevice(&d, map[uint32]models.GPUProcessUsage{1: proc(1, 500)})
	if d.VRAMUsed.OK {
		t.Fatal("must stay unknown")
	}
}
