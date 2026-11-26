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
func Build(procs map[uint32]*models.Process, gpus []models.GPUSnapshot, apps *appmatch.Matcher, now time.Time) (table models.ProcessTable, dedupe bool) {
	// 1. GPU merge: a straight sum across all vendors and devices, no clamp
	// (spec 1.10). Encode/decode stay in the per-GPU process list only.
	for _, p := range procs {
		if p == nil {
			continue
		}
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

	// 3. Per-app primary PIDs and merged usage.
	for i := range matched {
		a := &matched[i]
		a.Primary, a.Usage = AppStats(procs, a.PIDs)
		if dedupeTotalChanged(procs, a.PIDs) {
			dedupe = true
		}
	}
	table.Apps = matched
	return table, dedupe
}

// dedupeTotalChanged compares the naively summed usage (a fresh visited set per
// primary) with the de-duplicated result.
func dedupeTotalChanged(procs map[uint32]*models.Process, pids []uint32) bool {
	primary := PrimaryPIDs(procs, uniqSortedCopy(pids))
	var naive models.UsageStats
	for _, p := range primary {
		naive.Merge(MergedUsage(procs, p, map[uint32]bool{}))
	}
	_, dedup := AppStats(procs, pids)
	if naive.MemoryBytes != dedup.MemoryBytes || naive.GPUMemBytes != dedup.GPUMemBytes ||
		math.Abs(naive.CPUPct-dedup.CPUPct) > 1e-9 || math.Abs(naive.GPUPct-dedup.GPUPct) > 1e-9 {
		return true
	}
	return false
}

func uniqSortedCopy(in []uint32) []uint32 {
	out := append([]uint32(nil), in...)
	return uniqSorted(out)
}
