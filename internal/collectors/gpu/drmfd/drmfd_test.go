package drmfd

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/models"
)

func load(t *testing.T, name string) Record {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "fdinfo", name))
	if err != nil {
		t.Fatal(err)
	}
	r, ok := Parse(b)
	if !ok {
		t.Fatalf("%s: not a DRM fdinfo", name)
	}
	return r
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-6 }

func TestParseUnits(t *testing.T) {
	r := load(t, "amdgpu_t0.txt")
	if r.Driver != "amdgpu" || r.PDev != "0000:0a:00.0" || r.ClientID != 12 {
		t.Fatalf("bad header: %+v", r)
	}
	if r.Mem["drm-memory-vram"] != 123456*1024 {
		t.Fatalf("vram bytes = %d", r.Mem["drm-memory-vram"])
	}
	if r.EngineNS["gfx"] != 2000000000 {
		t.Fatal("gfx ns")
	}
	x := load(t, "xe_t0.txt")
	if x.Cycles["vcs"] != 2000 || x.TotalCycles["vcs"] != 10000 || x.EngineCap["vcs"] != 2 {
		t.Fatalf("xe cycles: %+v", x)
	}
	if _, ok := x.EngineNS["capacity-vcs"]; ok {
		t.Fatal("capacity key leaked into EngineNS")
	}
}

func TestI915Nanoseconds(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "i915_t0.txt"), load(t, "i915_t1.txt")
	if res := tr.Observe(t0, 10, r0); res.Valid || res.Skip {
		t.Fatalf("first sight must be Valid=false: %+v", res)
	}
	tr.EndCycle()
	res := tr.Observe(t0.Add(time.Second), 10, r1)
	if !res.Valid {
		t.Fatal("second sample must be valid")
	}
	// render: 0.5e9 ns over 1e9 ns = 50 %; video: 1.0e9 ns / (1e9 * capacity 2) = 50 %
	if !near(res.Pct["render"], 50) || !near(res.Pct["video"], 50) {
		t.Fatalf("pct=%v", res.Pct)
	}
	u := MapI915(r1, res, false)
	if !near(u.GPUPct.V, 50) || !near(u.EncodePct.V, 50) || !near(u.DecodePct.V, 50) {
		t.Fatalf("usage=%+v", u)
	}
	if u.Kind != models.KindGraphical {
		t.Fatalf("kind=%v", u.Kind)
	}
	if u.MemoryBytes.V != 2048*1024 {
		t.Fatalf("mem=%d", u.MemoryBytes.V)
	}
}

func TestXeCycles(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "xe_t0.txt"), load(t, "xe_t1.txt")
	tr.Observe(t0, 11, r0)
	tr.EndCycle()
	// Wall-clock delta is deliberately absurd (60 s): xe MUST ignore it.
	res := tr.Observe(t0.Add(60*time.Second), 11, r1)
	// rcs: (3000-1000)/(20000-10000) = 20 %; vcs: (6000-2000)/(10000*2) = 20 %
	if !near(res.Pct["rcs"], 20) || !near(res.Pct["vcs"], 20) || !near(res.Pct["ccs"], 0) {
		t.Fatalf("pct=%v", res.Pct)
	}
	u := MapXe(r1, res, false)
	if !near(u.GPUPct.V, 20) || !near(u.DecodePct.V, 20) || u.Kind != models.KindGraphical {
		t.Fatalf("usage=%+v", u)
	}
	if u.MemoryBytes.V != 23992*1024 {
		t.Fatalf("mem=%d", u.MemoryBytes.V)
	}
}

func TestAMDAbsentEngineIsZeroAndIGPUMemory(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "amdgpu_t0.txt"), load(t, "amdgpu_t1.txt")
	tr.Observe(t0, 5, r0)
	tr.EndCycle()
	res := tr.Observe(t0.Add(time.Second), 5, r1)
	if !near(res.Pct["gfx"], 60) || !near(res.Pct["dec"], 20) {
		t.Fatalf("pct=%v", res.Pct)
	}
	d := MapAMD(r1, res, false)
	i := MapAMD(r1, res, true)
	if d.MemoryBytes.V != 123456*1024 || i.MemoryBytes.V != (123456+1234)*1024 {
		t.Fatalf("dgpu=%d igpu=%d", d.MemoryBytes.V, i.MemoryBytes.V)
	}
}

func TestDuplicateClientAcrossFDs(t *testing.T) {
	tr := NewTracker()
	r := load(t, "i915_t0.txt")
	now := time.Unix(1, 0)
	if res := tr.Observe(now, 10, r); res.Skip {
		t.Fatal("first fd must not be skipped")
	}
	if res := tr.Observe(now, 10, r); !res.Skip || !res.Dup {
		t.Fatal("dup()'d fd with same client id must be skipped")
	}
	// Same client id seen from ANOTHER pid is legitimate (fork-inherited fd).
	if res := tr.Observe(now, 11, r); res.Skip {
		t.Fatal("other pid must not be skipped")
	}
}

func TestSameClientIDDifferentDevices(t *testing.T) {
	tr := NewTracker()
	a, b := load(t, "i915_t0.txt"), load(t, "i915_t0.txt")
	b.PDev = "0000:04:00.0"
	now := time.Unix(1, 0)
	tr.Observe(now, 10, a)
	if res := tr.Observe(now, 10, b); res.Skip {
		t.Fatal("same client id on a different pdev is a different client")
	}
}

func TestMissingClientIDSkipped(t *testing.T) {
	r := load(t, "i915_t0.txt")
	r.HasClientID = false
	if res := NewTracker().Observe(time.Now(), 1, r); !res.Skip {
		t.Fatal("must skip")
	}
}

func TestClientJoinsMidInterval(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	old0, old1 := load(t, "i915_t0.txt"), load(t, "i915_t1.txt")
	tr.Observe(t0, 10, old0)
	tr.EndCycle()
	tr.Observe(t0.Add(time.Second), 10, old1)
	newcomer := old1
	newcomer.ClientID = 99
	res := tr.Observe(t0.Add(time.Second), 20, newcomer)
	if res.Valid || len(res.Pct) != 0 {
		t.Fatalf("newcomer must contribute nothing: %+v", res)
	}
}

// TestXeFrozenTotalCyclesReportsZero is the regression test for stale cycle
// percentages: when the GPU timestamp does not advance (idle GPU) the cycle
// formula is 0, and the previous value must not be carried forward.
func TestXeFrozenTotalCyclesReportsZero(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	rec := func(cycles, total uint64) Record {
		return Record{Driver: "xe", PDev: "0000:03:00.0", ClientID: 1, HasClientID: true,
			Cycles: map[string]uint64{"rcs": cycles}, TotalCycles: map[string]uint64{"rcs": total}}
	}
	tr.Observe(t0, 1, rec(0, 1000))
	tr.EndCycle()
	if res := tr.Observe(t0.Add(time.Second), 1, rec(500, 2000)); !near(res.Pct["rcs"], 50) {
		t.Fatalf("first interval = %v, want 50", res.Pct["rcs"])
	}
	tr.EndCycle()
	// ΔT == 0 but the client's cycle counter moved: the ratio is undefined and
	// the spec says busy% = 0. The old code reused the previous 50%.
	res := tr.Observe(t0.Add(2*time.Second), 1, rec(1500, 2000))
	if !res.Valid {
		t.Fatal("frozen total must still produce a valid sample")
	}
	if !near(res.Pct["rcs"], 0) {
		t.Fatalf("frozen total reported stale pct = %v, want 0", res.Pct["rcs"])
	}
}

func TestCounterRegressionRebases(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	r0, r1 := load(t, "i915_t0.txt"), load(t, "i915_t1.txt")
	tr.Observe(t0, 10, r0)
	tr.EndCycle()
	tr.Observe(t0.Add(time.Second), 10, r1) // 50 %
	tr.EndCycle()
	back := r1
	back.EngineNS = map[string]uint64{"render": 1_000_000_000, "video": 1_500_000_000}
	res := tr.Observe(t0.Add(2*time.Second), 10, back) // render went backwards
	if !res.Valid || !near(res.Pct["render"], 50) {
		t.Fatalf("regression must carry previous pct for one interval: %+v", res)
	}
	tr.EndCycle()
	ok := r1
	ok.EngineNS = map[string]uint64{"render": 2_000_000_000, "video": 2_500_000_000}
	res = tr.Observe(t0.Add(3*time.Second), 10, ok)
	// The baseline was rebased at t0+2s (render 1.0e9), so this interval is
	// (2.0e9-1.0e9)/1e9 s = 100 %, not a multi-second average.
	if !near(res.Pct["render"], 100) {
		t.Fatalf("pct after rebase = %v, want 100", res.Pct)
	}
}

// TestXeResetRebasesInsteadOfSticking pins the fix for a GPU reset: the 64-bit
// cycle/total counters drop to zero while the device is immediately busy again.
// The tracker must carry the pre-reset value for at most one interval and then
// report the new rate, not wait until the counter climbs past the old baseline.
func TestXeResetRebasesInsteadOfSticking(t *testing.T) {
	tr := NewTracker()
	t0 := time.Unix(100, 0)
	const oldTotal = uint64(5_000_000_000_000) // a long-uptime GPU timestamp
	rec := func(cycles, total uint64) Record {
		return Record{Driver: "xe", PDev: "0000:43:00.0", ClientID: 9, HasClientID: true,
			Cycles: map[string]uint64{"rcs": cycles}, TotalCycles: map[string]uint64{"rcs": total}}
	}
	tr.Observe(t0, 1, rec(0, oldTotal))
	tr.EndCycle()
	if res := tr.Observe(t0.Add(time.Second), 1, rec(500_000_000, oldTotal+1_000_000_000)); !near(res.Pct["rcs"], 50) {
		t.Fatalf("pre-reset pct = %v, want 50", res.Pct["rcs"])
	}
	tr.EndCycle()
	// Device reset: counters restart at zero.
	res := tr.Observe(t0.Add(2*time.Second), 1, rec(0, 0))
	if !res.Valid || !near(res.Pct["rcs"], 50) {
		t.Fatalf("reset interval should carry the last pct once: %+v", res)
	}
	tr.EndCycle()
	// One second later the GPU is 100 % busy again, measured from zero.
	res = tr.Observe(t0.Add(3*time.Second), 1, rec(1_000_000_000, 1_000_000_000))
	if !res.Valid || !near(res.Pct["rcs"], 100) {
		t.Fatalf("post-reset pct = %v, want 100 (baseline not rebased)", res.Pct["rcs"])
	}
}

func TestPIDGoneThenReused(t *testing.T) {
	tr := NewTracker()
	r := load(t, "i915_t0.txt")
	t0 := time.Unix(1, 0)
	tr.Observe(t0, 10, r)
	tr.EndCycle()
	// A new process reusing the PID number opens a NEW DRM client: the
	// fresh client id keys a fresh baseline (first sight, no delta).
	reused := r
	reused.ClientID = r.ClientID + 1
	if res := tr.Observe(t0.Add(time.Second), 10, reused); res.Valid {
		t.Fatal("reused PID must restart as first sight")
	}
}
