package aggregator

import (
	"math"
	"time"

	"github.com/sk3y04/mcmon/internal/aggregator/appmatch"
	"github.com/sk3y04/mcmon/internal/models"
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
	// GPU usage is summed across all vendors and devices without clamping
	// (encode/decode remain per-GPU only). Recomputed from zero on every call so
	// repeated invocations over the same map remain idempotent.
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

	matched := apps.Match(procs)

	// The shared-visited pass detects whether de-duplication changed a total;
	// the naive total is recomputed only when overlap exists.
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
