package aggregator

import (
	"math"
	"time"

	"github.com/example/mcmon/internal/aggregator/appmatch"
	"github.com/example/mcmon/internal/models"
)

// Build produces the ProcessTable of spec 3.4:
//  1. merge per-process GPU usage from every device,
//  2. match processes to installed apps (cgroup first, then executable),
//  3. compute primary PIDs and the de-duplicated merged usage per app.
//
// apps may be nil, in which case no app matching happens (--only=processes).
// dedupe reports whether the visited-PID guard actually changed a total.
//
// Build OWNS Usage.GPUPct/GPUMemBytes of the given process map and mutates
// them in place (recomputed from zero, so repeated calls are idempotent).
// This is the single documented exception to snapshot read-onlyness; see the
// models package doc. The caller must not share procs with another goroutine
// while Build runs.
func Build(procs map[uint32]*models.Process, gpus []models.GPUSnapshot, apps *appmatch.Matcher, now time.Time) (table models.ProcessTable, dedupe bool) {
	// 1. GPU merge: a straight sum across all vendors and devices, no clamp
	// (spec 1.10). Encode/decode stay in the per-GPU process list only.
	//
	// The GPU fields are OWNED by Build and recomputed from zero on every call:
	// without the reset, building twice from the same process map doubles them.
	for _, p := range procs {
		if p == nil {
			continue
		}
		p.Usage.GPUPct, p.Usage.GPUMemBytes = 0, 0
		for i := range gpus {
			u, ok := gpus[i].Procs[p.PID]
			if !ok {
				continue
			}
			p.Usage.GPUPct += u.GPUPct.Or(0)
			p.Usage.GPUMemBytes += u.MemoryBytes.Or(0)
		}
	}

	table = models.ProcessTable{At: now, Procs: procs}
	if apps == nil {
		return table, false
	}

	// 2. App matching.
	matched := apps.Match(procs)

	// 3. Per-app primary PIDs and merged usage. The shared-visited pass also
	// detects whether de-duplication changed a total; the exact naive total
	// is only recomputed in the rare overlap case.
	for i := range matched {
		a := &matched[i]
		var naive models.UsageStats
		a.Primary, a.Usage, naive = AppStatsWithNaive(procs, a.PIDs)
		if !sameUsage(naive, a.Usage) {
			dedupe = true
		}
	}
	table.Apps = matched
	return table, dedupe
}

// sameUsage compares the totals that matter for the dedupe flag.
func sameUsage(a, b models.UsageStats) bool {
	return a.MemoryBytes == b.MemoryBytes && a.GPUMemBytes == b.GPUMemBytes &&
		math.Abs(a.CPUPct-b.CPUPct) <= 1e-9 && math.Abs(a.GPUPct-b.GPUPct) <= 1e-9
}
