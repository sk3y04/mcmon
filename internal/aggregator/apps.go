package aggregator

import (
	"sort"

	"github.com/example/mcmon/internal/models"
)

// MergedUsage returns p.Usage plus the usage of its whole descendant subtree.
// visited guards against double counting and cycles; pass the same map for all
// primaries of one app so each PID contributes at most once.
func MergedUsage(procs map[uint32]*models.Process, pid uint32, visited map[uint32]bool) models.UsageStats {
	var out models.UsageStats
	p, ok := procs[pid]
	if !ok || visited[pid] {
		return out
	}
	visited[pid] = true
	out = p.Usage
	for _, c := range p.Children {
		out.Merge(MergedUsage(procs, c, visited))
	}
	return out
}

// PrimaryPIDs implements the primary-process rule of Mission Center's
// update_app(): pids minus every pid that is a direct child of another pid in
// the set. If that leaves nothing, pick the first pid that has children or is
// the last one. pids MUST be sorted ascending and unique.
func PrimaryPIDs(procs map[uint32]*models.Process, pids []uint32) []uint32 {
	in := make(map[uint32]bool, len(pids))
	for _, p := range pids {
		in[p] = true
	}
	secondary := map[uint32]bool{}
	for _, p := range pids {
		if pr, ok := procs[p]; ok {
			for _, c := range pr.Children {
				if in[c] {
					secondary[c] = true
				}
			}
		}
	}
	var primary []uint32
	for _, p := range pids {
		if !secondary[p] {
			primary = append(primary, p)
		}
	}
	if len(primary) == 0 {
		for i, p := range pids {
			if pr, ok := procs[p]; (ok && len(pr.Children) > 0) || i == len(pids)-1 {
				return []uint32{p}
			}
		}
	}
	return primary
}

// AppStats computes primary PIDs and the de-duplicated merged usage of an app.
func AppStats(procs map[uint32]*models.Process, pids []uint32) (primary []uint32, usage models.UsageStats) {
	primary, usage, _ = AppStatsWithNaive(procs, pids)
	return primary, usage
}

// AppStatsWithNaive additionally returns the usage a naive implementation (a
// fresh visited set per primary) would produce, so callers can report whether
// de-duplication changed a total. The common case (no subtree shared between
// primaries) costs ONE walk: the shared-visited pass detects overlap, and only
// when overlap exists is the exact naive total recomputed with fresh sets.
func AppStatsWithNaive(procs map[uint32]*models.Process, pids []uint32) (primary []uint32, usage, naive models.UsageStats) {
	pids = uniqSorted(pids)
	primary = PrimaryPIDs(procs, pids)
	visited := map[uint32]int{}
	overlap := false
	for i, p := range primary {
		usage.Merge(mergedUsageTrack(procs, p, visited, i, &overlap))
	}
	if !overlap {
		return primary, usage, usage
	}
	for _, p := range primary {
		naive.Merge(MergedUsage(procs, p, map[uint32]bool{}))
	}
	return primary, usage, naive
}

// mergedUsageTrack is MergedUsage with the owning primary recorded per PID, so
// a PID reached from a SECOND primary (the only case where de-duplication
// changes a total) sets overlap. Cycles within one primary's subtree are
// skipped exactly as the fresh-set naive walk would skip them.
func mergedUsageTrack(procs map[uint32]*models.Process, pid uint32, visited map[uint32]int, primary int, overlap *bool) models.UsageStats {
	var out models.UsageStats
	p, ok := procs[pid]
	if !ok {
		return out
	}
	if owner, seen := visited[pid]; seen {
		if owner != primary {
			*overlap = true
		}
		return out
	}
	visited[pid] = primary
	out = p.Usage
	for _, c := range p.Children {
		out.Merge(mergedUsageTrack(procs, c, visited, primary, overlap))
	}
	return out
}

func uniqSorted(in []uint32) []uint32 {
	out := append([]uint32(nil), in...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	w := 0
	for i, v := range out {
		if i == 0 || v != out[w-1] {
			out[w] = v
			w++
		}
	}
	return out[:w]
}
