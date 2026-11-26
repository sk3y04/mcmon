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
	pids = uniqSorted(pids)
	primary = PrimaryPIDs(procs, pids)
	visited := map[uint32]bool{}
	for _, p := range primary {
		usage.Merge(MergedUsage(procs, p, visited))
	}
	return primary, usage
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
