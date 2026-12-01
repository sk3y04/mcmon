package drmfd

import (
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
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

func TestCounterRegressionKeepsBaseline(t *testing.T) {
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
		t.Fatalf("regression must carry previous pct: %+v", res)
	}
	tr.EndCycle()
	ok := r1
	ok.EngineNS = map[string]uint64{"render": 2_000_000_000, "video": 2_500_000_000}
	res = tr.Observe(t0.Add(3*time.Second), 10, ok)
	// baseline stayed at t0+1s (render 1.5e9): (2.0e9-1.5e9)/2e9 s = 25 %
	if !near(res.Pct["render"], 25) {
		t.Fatalf("pct after recovery = %v", res.Pct)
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
