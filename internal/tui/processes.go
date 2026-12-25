package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sk3y04/mcmon/internal/aggregator"
	"github.com/sk3y04/mcmon/internal/models"
)

const procSortCols = 8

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

// procRows renders the tree view (default) or the flat list. Cached per
// (data generation, view key).
func (m *Model) procRows() []row {
	key := rowsKey{m.filter, m.procs.sortCol, m.procs.reverse, m.procs.flat, m.procs.merged, m.expandedVer}
	if m.cache != nil && m.cache.procRowsCache.rows != nil && m.cache.procRowsCache.gen == m.procGen && m.cache.procRowsCache.key == key {
		return m.cache.procRowsCache.rows
	}
	rows := m.buildProcRows()
	if m.cache != nil {
		m.cache.procRowsCache = rowsCacheEntry{m.procGen, key, rows}
	}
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

// procMatches reports whether a process or any descendant matches the filter.
// With no filter every live process matches without allocating a visited map.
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
		// seen guards against cycles produced by a reparenting race within one snapshot.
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

// sortPIDs orders siblings by the active sort column. In merged mode the
// subtree totals are computed once per PID rather than inside the comparator.
func (m Model) sortPIDs(ids []uint32) {
	col := m.procs.sortCol
	rev := m.procs.reverse
	var merged map[uint32]models.UsageStats
	if m.procs.merged && col >= 2 && col <= 6 {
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
		case 4:
			return numLess(usageOf(a).DiskBps, usageOf(b).DiskBps, rev)
		case 5:
			return numLess(usageOf(a).GPUPct, usageOf(b).GPUPct, rev)
		case 6:
			return numLess(float64(usageOf(a).GPUMemBytes), float64(usageOf(b).GPUMemBytes), rev)
		case 7:
			sa, sb := string(a.State), string(b.State)
			if rev {
				return sa > sb
			}
			return sa < sb
		default:
			na, nb := strings.ToLower(DisplayName(a)), strings.ToLower(DisplayName(b))
			if na == nb {
				return ids[i] < ids[j]
			}
			if rev {
				return na > nb
			}
			return na < nb
		}
	})
}

func (m *Model) procRow(pid uint32, prefix string) row {
	p := m.table.Procs[pid]
	u := m.UsageFor(p)
	// Include starttime in the row key so a reused PID never inherits selection.
	return row{
		key: fmt.Sprintf("%d:%d", pid, p.StartTicks),
		cells: []string{
			prefix + DisplayName(p),
			fmt.Sprintf("%d", pid),
			string(p.State),
			FormatPct(u.CPUPct),
			FormatBytes(u.MemoryBytes),
			FormatRate(u.DiskBps),
			FormatPct(u.GPUPct),
			FormatBytes(u.GPUMemBytes),
		},
		styles: m.pal.procStyles(string(p.State), u.CPUPct, u.DiskBps, u.GPUPct, u.GPUMemBytes == 0),
	}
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
		{title: "Name", weight: 30, sortID: 0},
		{title: "PID", weight: 8, right: true, sortID: 1, numeric: true},
		{title: "State", weight: 12, sortID: 7},
		{title: "CPU %", weight: 9, right: true, sortID: 2, numeric: true},
		{title: "Memory", weight: 12, right: true, sortID: 3, numeric: true},
		{title: "Disk", weight: 11, right: true, sortID: 4, numeric: true},
		{title: "GPU %", weight: 9, right: true, sortID: 5, numeric: true},
		{title: "GPU Mem", weight: 12, right: true, sortID: 6, numeric: true},
	}
	rows := m.procRows()
	view := "tree"
	if m.procs.flat {
		view = "flat"
	}
	stats := "own"
	if m.procs.merged {
		stats = "merged"
	}
	total := len(m.table.Procs)
	if !m.procs.flat && total > 0 {
		total-- // tree root (smallest PID) is hidden
	}
	meta := fmt.Sprintf("Processes (%d) · %s · %s", total, view, stats)
	if m.filter != "" {
		meta = fmt.Sprintf("Processes (%d/%d) · %s · %s", len(rows), total, view, stats)
	}
	return stringList(m.renderTable(tableView{
		cols:     cols,
		rows:     rows,
		height:   m.bodyHeight(),
		sortCol:  m.procs.sortCol,
		reverse:  m.procs.reverse,
		meta:     meta,
		emptyMsg: "no matching processes",
	}))
}
