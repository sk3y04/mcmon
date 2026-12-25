package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/sk3y04/mcmon/internal/models"
)

const appSortCols = 7

// appRows returns the App rows, expanding an app into its primary processes
// when the user pressed enter on it. Cached per (data generation, view key).
func (m *Model) appRows() []row {
	key := rowsKey{filter: m.filter, sortCol: m.apps.sortCol, reverse: m.apps.reverse, expandedVer: m.expandedVer}
	if m.cache != nil && m.cache.appRowsCache.rows != nil && m.cache.appRowsCache.gen == m.procGen && m.cache.appRowsCache.key == key {
		return m.cache.appRowsCache.rows
	}
	rows := m.buildAppRows()
	if m.cache != nil {
		m.cache.appRowsCache = rowsCacheEntry{m.procGen, key, rows}
	}
	return rows
}

func (m *Model) buildAppRows() []row {
	apps := append([]models.App(nil), m.table.Apps...)
	col := m.apps.sortCol
	rev := m.apps.reverse
	sort.SliceStable(apps, func(i, j int) bool {
		a, b := apps[i], apps[j]
		switch col {
		case 1:
			return numLess(float64(len(a.PIDs)), float64(len(b.PIDs)), rev)
		case 2:
			return numLess(a.Usage.CPUPct, b.Usage.CPUPct, rev)
		case 3:
			return numLess(float64(a.Usage.MemoryBytes), float64(b.Usage.MemoryBytes), rev)
		case 4:
			return numLess(a.Usage.DiskBps, b.Usage.DiskBps, rev)
		case 5:
			return numLess(a.Usage.GPUPct, b.Usage.GPUPct, rev)
		case 6:
			return numLess(float64(a.Usage.GPUMemBytes), float64(b.Usage.GPUMemBytes), rev)
		default:
			na, nb := strings.ToLower(a.Name), strings.ToLower(b.Name)
			if na == nb {
				na, nb = a.ID, b.ID
			}
			if rev {
				return na > nb
			}
			return na < nb
		}
	})
	var rows []row
	for _, a := range apps {
		if !m.appMatches(a) {
			continue
		}
		marker := "▸ "
		if m.apps.expanded[a.ID] {
			marker = "▾ "
		}
		rows = append(rows, row{
			key: a.ID,
			cells: []string{
				marker + a.Name,
				fmt.Sprintf("%d", len(a.PIDs)),
				FormatPct(a.Usage.CPUPct),
				FormatBytes(a.Usage.MemoryBytes),
				FormatRate(a.Usage.DiskBps),
				FormatPct(a.Usage.GPUPct),
				FormatBytes(a.Usage.GPUMemBytes),
			},
			styles: m.pal.appStyles(a.Usage.CPUPct, a.Usage.DiskBps, a.Usage.GPUPct, a.Usage.GPUMemBytes == 0, false),
		})
		if !m.apps.expanded[a.ID] {
			continue
		}
		for _, pid := range a.Primary {
			p := m.table.Procs[pid]
			if p == nil {
				continue
			}
			u := p.Usage
			rows = append(rows, row{
				key: fmt.Sprintf("app:%s:%d", a.ID, pid),
				cells: []string{
					"  └─ " + DisplayName(p),
					fmt.Sprintf("%d", pid),
					FormatPct(u.CPUPct),
					FormatBytes(u.MemoryBytes),
					FormatRate(u.DiskBps),
					FormatPct(u.GPUPct),
					FormatBytes(u.GPUMemBytes),
				},
				styles: m.pal.appStyles(u.CPUPct, u.DiskBps, u.GPUPct, u.GPUMemBytes == 0, true),
			})
		}
	}
	return rows
}

func (m Model) appMatches(a models.App) bool {
	if m.filter == "" || m.filtered(a.Name) || m.filtered(a.ID) {
		return true
	}
	for _, pid := range a.PIDs {
		if m.filtered(fmt.Sprintf("%d", pid)) {
			return true
		}
	}
	return false
}

func numLess(a, b float64, reverse bool) bool {
	if reverse {
		return a < b
	}
	return a > b
}

func (m Model) renderApps() string {
	if m.restricted() && m.opts.Feeds.Proc == nil {
		return m.pal.dim.Render("apps domain disabled (--only)")
	}
	cols := []col{
		{title: "Name", weight: 34, sortID: 0},
		{title: "PIDs", weight: 7, right: true, sortID: 1, numeric: true},
		{title: "CPU %", weight: 9, right: true, sortID: 2, numeric: true},
		{title: "Memory", weight: 12, right: true, sortID: 3, numeric: true},
		{title: "Disk", weight: 11, right: true, sortID: 4, numeric: true},
		{title: "GPU %", weight: 9, right: true, sortID: 5, numeric: true},
		{title: "GPU Mem", weight: 12, right: true, sortID: 6, numeric: true},
	}
	rows := m.appRows()
	total := len(m.table.Apps)
	matched := 0
	for _, r := range rows {
		if !strings.HasPrefix(r.key, "app:") {
			matched++
		}
	}
	meta := fmt.Sprintf("Apps (%d)", total)
	if m.filter != "" {
		meta = fmt.Sprintf("Apps (%d/%d)", matched, total)
	}
	emptyMsg := "no running applications detected"
	if m.filter != "" {
		emptyMsg = "no matching apps"
	}
	return stringList(m.renderTable(tableView{
		cols:     cols,
		rows:     rows,
		height:   m.bodyHeight(),
		sortCol:  m.apps.sortCol,
		reverse:  m.apps.reverse,
		meta:     meta,
		emptyMsg: emptyMsg,
	}))
}

func stringList(lines []string) string {
	return strings.Join(lines, "\n")
}
