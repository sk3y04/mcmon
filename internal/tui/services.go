package tui

import (
	"fmt"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

const svcSortCols = 6

func serviceState(s models.Service) string {
	switch {
	case s.Running:
		return "running"
	case s.Failed:
		return "failed"
	case s.Enabled:
		return "stopped"
	default:
		return "disabled"
	}
}

func (m *Model) serviceRows() []row {
	key := rowsKey{filter: m.filter, sortCol: m.svc.sortCol, reverse: m.svc.reverse}
	if m.cache != nil && m.cache.svcRowsCache.rows != nil && m.cache.svcRowsCache.gen == m.svcGen && m.cache.svcRowsCache.key == key {
		return m.cache.svcRowsCache.rows
	}
	rows := m.buildServiceRows()
	if m.cache != nil {
		m.cache.svcRowsCache = rowsCacheEntry{m.svcGen, key, rows}
	}
	return rows
}

func (m *Model) buildServiceRows() []row {
	svcs := append([]models.Service(nil), m.svcs...)
	col := m.svc.sortCol
	rev := m.svc.reverse
	sort.SliceStable(svcs, func(i, j int) bool {
		a, b := svcs[i], svcs[j]
		switch col {
		case 1:
			return numLess(float64(a.PID.Or(0)), float64(b.PID.Or(0)), rev)
		case 2:
			return numLess(a.Usage.Or(models.UsageStats{}).CPUPct, b.Usage.Or(models.UsageStats{}).CPUPct, rev)
		case 3:
			return numLess(float64(a.Usage.Or(models.UsageStats{}).MemoryBytes), float64(b.Usage.Or(models.UsageStats{}).MemoryBytes), rev)
		case 4:
			sa, sb := serviceState(a), serviceState(b)
			if sa == sb {
				return a.Name < b.Name
			}
			if rev {
				return sa > sb
			}
			return sa < sb
		case 5:
			if a.Enabled == b.Enabled {
				return a.Name < b.Name
			}
			if rev {
				return !a.Enabled && b.Enabled
			}
			return a.Enabled && !b.Enabled
		default:
			if rev {
				return a.Name > b.Name
			}
			return a.Name < b.Name
		}
	})
	rows := make([]row, 0, len(svcs))
	for _, s := range svcs {
		if !m.serviceMatches(s) {
			continue
		}
		u := s.Usage.Or(models.UsageStats{})
		pid := "—"
		if s.PID.OK {
			pid = fmt.Sprintf("%d", s.PID.V)
		}
		enabled := "no"
		if s.Enabled {
			enabled = "yes"
		}
		state := serviceState(s)
		rows = append(rows, row{
			key: fmt.Sprintf("%d", s.ID),
			cells: []string{
				s.Name,
				state,
				pid,
				OptString(s.User),
				enabled,
				FormatPct(u.CPUPct),
				FormatBytes(u.MemoryBytes),
				OptString(s.Description),
			},
			styles: m.pal.svcStyles(state, s.Enabled, u.CPUPct),
		})
	}
	return rows
}

func (m Model) renderServices() string {
	if m.restricted() && m.opts.Feeds.Svc == nil {
		return m.pal.dim.Render("services domain disabled (--only)")
	}
	cols := []col{
		{title: "Name", weight: 24, sortID: 0},
		{title: "State", weight: 10, sortID: 4},
		{title: "PID", weight: 6, right: true, sortID: 1, numeric: true},
		{title: "User", weight: 8, sortID: -1},
		{title: "Enabled", weight: 8, sortID: 5},
		{title: "CPU %", weight: 7, right: true, sortID: 2, numeric: true},
		{title: "Memory", weight: 9, right: true, sortID: 3, numeric: true},
		{title: "Description", weight: 18, sortID: -1},
	}
	running, failed := 0, 0
	for _, s := range m.svcs {
		if s.Running {
			running++
		} else if s.Failed {
			failed++
		}
	}
	rows := m.serviceRows()
	summary := fmt.Sprintf("Services (%d · %d running", len(m.svcs), running)
	if failed > 0 {
		summary += fmt.Sprintf(" · %d failed", failed)
	}
	summary += ")"
	if m.filter != "" {
		summary = fmt.Sprintf("Services (%d/%d · %d running)", len(rows), len(m.svcs), running)
	}
	height := m.bodyHeight()
	lines := m.renderTable(tableView{
		cols:     cols,
		rows:     rows,
		height:   height,
		sortCol:  m.svc.sortCol,
		reverse:  m.svc.reverse,
		meta:     summary,
		emptyMsg: "no matching services",
	})
	if m.drawer != nil {
		lines = m.appendDrawer(lines, height)
	}
	return stringList(lines)
}

func (m Model) serviceMatches(s models.Service) bool {
	if m.filter == "" || m.filtered(s.Name) || m.filtered(OptString(s.Description)) {
		return true
	}
	return s.PID.OK && m.filtered(fmt.Sprintf("%d", s.PID.V))
}

func (m Model) appendDrawer(lines []string, height int) []string {
	title := fmt.Sprintf("── %s logs (last 5) · enter/esc closes ", m.drawer.name)
	pad := max(m.width-lipgloss.Width(title), 0)
	drawer := []string{m.pal.heading.Render(fit(title+strings.Repeat("─", pad), m.width))}
	if m.drawer.err != nil {
		drawer = append(drawer, m.pal.dim.Render("  "+m.drawer.err.Error()))
	} else if len(m.drawer.lines) == 0 {
		drawer = append(drawer, m.pal.dim.Render("  (no log lines)"))
	}
	for _, l := range m.drawer.lines {
		text := "  " + Truncate(l, m.width-2)
		low := strings.ToLower(l)
		switch {
		case strings.Contains(low, "error"), strings.Contains(low, "fail"),
			strings.Contains(low, "crit"), strings.Contains(low, "panic"):
			text = m.pal.red.Render(text)
		case strings.Contains(low, "warn"):
			text = m.pal.yellow.Render(text)
		}
		drawer = append(drawer, text)
	}
	keep := max(height-len(drawer), 2)
	if len(lines) > keep {
		lines = lines[:keep]
	}
	return append(lines, drawer...)
}
