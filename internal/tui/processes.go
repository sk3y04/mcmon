package tui

import (
	"fmt"
	"sort"

	"github.com/example/mcmon/internal/aggregator"
	"github.com/example/mcmon/internal/models"
)

// procRoot returns the smallest PID (normally 1); it is hidden from the list.
func (m Model) procRoot() uint32 {
	if len(m.table.Procs) == 0 {
		return 0
	}
	root := ^uint32(0)
	for pid := range m.table.Procs {
		if pid < root {
			root = pid
		}
	}
	return root
}

// procRows renders the tree view (default) or the flat list.
//
// The tree is rooted at the smallest PID, but every process is listed: a
// process whose parent exited between two samples has no edge in the table, and
// hiding it would be worse than showing it at depth 0.
//
// The result is cached per (data generation, view key); see Model.rowsCacheEntry.
func (m *Model) procRows() []row {
	key := rowsKey{m.filter, m.procs.sortCol, m.procs.reverse, m.procs.flat, m.procs.merged, m.expandedVer}
	if m.procRowsCache.rows != nil && m.procRowsCache.gen == m.procGen && m.procRowsCache.key == key {
		return m.procRowsCache.rows
	}
	rows := m.buildProcRows()
	m.procRowsCache = rowsCacheEntry{m.procGen, key, rows}
	return rows
}

func (m *Model) buildProcRows() []row {
	root := m.procRoot()
	if root == 0 {
		return nil
	}
	if m.procs.flat {
		ids := make([]uint32, 0, len(m.table.Procs))
		for pid := range m.table.Procs {
			if m.procMatches(pid) {
				ids = append(ids, pid)
			}
		}
		m.sortPIDs(ids)
		return m.procRowsFor(ids)
	}

	var rows []row
	seen := map[uint32]bool{root: true}
	m.walkTree(root, "", &rows, seen)

	var orphans []uint32
	for pid := range m.table.Procs {
		if !seen[pid] && m.procMatches(pid) {
			orphans = append(orphans, pid)
		}
	}
	if len(orphans) > 0 {
		m.sortPIDs(orphans)
		for _, pid := range orphans {
			rows = append(rows, m.procRow(pid, ""))
		}
	}
	return rows
}

// descendants returns every descendant of pid in ascending order. The visited
// set guards against cycles in the parent/child graph (a reparenting race can
// produce one within a single /proc snapshot).
func (m Model) descendants(pid uint32) []uint32 {
	var out []uint32
	seen := map[uint32]bool{pid: true}
	stack := append([]uint32(nil), m.table.Procs[pid].Children...)
	for len(stack) > 0 {
		cur := stack[0]
		stack = stack[1:]
		if _, ok := m.table.Procs[cur]; !ok || seen[cur] {
			continue
		}
		seen[cur] = true
		out = append(out, cur)
		stack = append(stack, m.table.Procs[cur].Children...)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// procMatches reports whether a process or any descendant matches the filter.
// With no filter every live process matches and no recursion happens, so the
// common case allocates nothing. The guarded walk (visited set against cycles
// from a reparenting race) runs only when a filter is active.
func (m Model) procMatches(pid uint32) bool {
	if m.filter == "" {
		return m.table.Procs[pid] != nil
	}
	return m.procMatchesGuarded(pid, map[uint32]bool{})
}

func (m Model) procMatchesGuarded(pid uint32, seen map[uint32]bool) bool {
	p := m.table.Procs[pid]
	if p == nil || seen[pid] {
		return false
	}
	seen[pid] = true
	if m.filtered(DisplayName(p)) || m.filtered(fmt.Sprintf("%d", pid)) {
		return true
	}
	for _, c := range p.Children {
		if m.procMatchesGuarded(c, seen) {
			return true
		}
	}
	return false
}

// walkTree appends the children of pid depth-first with box-drawing prefixes.
func (m *Model) walkTree(pid uint32, prefix string, rows *[]row, seen map[uint32]bool) {
	p := m.table.Procs[pid]
	if p == nil {
		return
	}
	kids := append([]uint32(nil), p.Children...)
	m.sortPIDs(kids)
	matches := make([]bool, len(kids))
	shown := 0
	for i, c := range kids {
		// seen guards against cycles (a reparenting race can produce one
		// within a single snapshot): an already-emitted child is not walked
		// again, or the recursion would never terminate.
		matches[i] = !seen[c] && m.procMatches(c)
		if matches[i] {
			shown++
		}
	}
	idx := 0
	for i, c := range kids {
		if !matches[i] {
			continue
		}
		idx++
		branch, next := "├─ ", prefix+"│  "
		if idx == shown {
			branch, next = "└─ ", prefix+"   "
		}
		seen[c] = true
		*rows = append(*rows, m.procRow(c, prefix+branch))
		m.walkTree(c, next, rows, seen)
	}
}

// sortPIDs orders siblings by the active sort column. In merged mode the sort
// key is a whole-subtree walk, so it is computed ONCE per PID here instead of
// inside the comparator (which would walk O(n log n) subtrees per sort).
func (m Model) sortPIDs(ids []uint32) {
	col := m.procs.sortCol
	rev := m.procs.reverse
	var merged map[uint32]models.UsageStats
	if m.procs.merged && (col == 2 || col == 3) {
		merged = make(map[uint32]models.UsageStats, len(ids))
		for _, pid := range ids {
			merged[pid] = aggregator.MergedUsage(m.table.Procs, pid, map[uint32]bool{})
		}
	}
	usageOf := func(p *models.Process) models.UsageStats {
		if merged != nil {
			return merged[p.PID]
		}
		return m.UsageFor(p)
	}
	sort.SliceStable(ids, func(i, j int) bool {
		a, b := m.table.Procs[ids[i]], m.table.Procs[ids[j]]
		if a == nil || b == nil {
			return ids[i] < ids[j]
		}
		switch col {
		case 1:
			return numLess(float64(ids[i]), float64(ids[j]), rev)
		case 2:
			return numLess(usageOf(a).CPUPct, usageOf(b).CPUPct, rev)
		case 3:
			return numLess(float64(usageOf(a).MemoryBytes), float64(usageOf(b).MemoryBytes), rev)
		default:
			if rev {
				return DisplayName(a) > DisplayName(b)
			}
			return DisplayName(a) < DisplayName(b)
		}
	})
}

func (m *Model) procRow(pid uint32, prefix string) row {
	p := m.table.Procs[pid]
	u := m.UsageFor(p)
	// The key carries the starttime so a reused PID number is a DIFFERENT
	// row: selection and expansion state cannot silently hop to a new owner.
	return row{key: fmt.Sprintf("%d:%d", pid, p.StartTicks), cells: []string{
		prefix + Truncate(DisplayName(p), 34),
		fmt.Sprintf("%d", pid),
		string(p.State),
		FormatPct(u.CPUPct),
		FormatBytes(u.MemoryBytes),
		FormatRate(u.DiskBps),
		FormatPct(u.GPUPct),
		FormatBytes(u.GPUMemBytes),
	}, styles: m.pal.procStyles(string(p.State), u.CPUPct, u.DiskBps, u.GPUPct, u.GPUMemBytes == 0)}
}

func (m *Model) procRowsFor(ids []uint32) []row {
	rows := make([]row, 0, len(ids))
	for _, pid := range ids {
		rows = append(rows, m.procRow(pid, ""))
	}
	return rows
}

func (m Model) renderProcesses() string {
	if m.restricted() && m.opts.Feeds.Proc == nil {
		return m.pal.dim.Render("processes domain disabled (--only)")
	}
	cols := []col{
		{title: "Name", weight: 30},
		{title: "PID", weight: 8, right: true},
		{title: "State", weight: 12},
		{title: "CPU %", weight: 9, right: true},
		{title: "Memory", weight: 12, right: true},
		{title: "Disk", weight: 11, right: true},
		{title: "GPU %", weight: 9, right: true},
		{title: "GPU Mem", weight: 12, right: true},
	}
	height := m.height - 3
	return stringList(m.renderTable(cols, m.procRows(), height))
}

// toggleMerged is exposed for tests.
func (m *Model) toggleMerged() { m.procs.merged = !m.procs.merged }
