package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/example/mcmon/internal/models"
)

// serviceState renders the icon-level state of a unit.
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

// serviceRows builds the Services table rows. Cached per (data generation,
// view key).
func (m *Model) serviceRows() []row {
	key := rowsKey{filter: m.filter, sortCol: m.svc.sortCol, reverse: m.svc.reverse}
	if m.svcRowsCache.rows != nil && m.svcRowsCache.gen == m.svcGen && m.svcRowsCache.key == key {
		return m.svcRowsCache.rows
	}
	rows := m.buildServiceRows()
	m.svcRowsCache = rowsCacheEntry{m.svcGen, key, rows}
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
		rows = append(rows, row{key: fmt.Sprintf("%d", s.ID), cells: []string{
			Truncate(s.Name, 34),
			state,
			pid,
			OptString(s.User),
			enabled,
			FormatPct(u.CPUPct),
			FormatBytes(u.MemoryBytes),
			Truncate(OptString(s.Description), 40),
		}, styles: m.pal.svcStyles(state, s.Enabled, u.CPUPct)})
	}
	return rows
}

func (m Model) renderServices() string {
	if m.restricted() && m.opts.Feeds.Svc == nil {
		return m.pal.dim.Render("services domain disabled (--only)")
	}
	cols := []col{
		{title: "Name", weight: 24},
		{title: "State", weight: 10},
		{title: "PID", weight: 6, right: true},
		{title: "User", weight: 8},
		{title: "Enabled", weight: 8},
		{title: "CPU %", weight: 7, right: true},
		{title: "Memory", weight: 9, right: true},
		{title: "Description", weight: 18},
	}
	height := m.height - 3
	lines := m.renderTable(cols, m.serviceRows(), height)
	if m.drawer != nil {
		lines = m.appendDrawer(lines, height)
	}
	return stringList(lines)
}

// serviceMatches applies the filter to the unit name, its description and its
// main PID.
func (m Model) serviceMatches(s models.Service) bool {
	if m.filter == "" || m.filtered(s.Name) || m.filtered(OptString(s.Description)) {
		return true
	}
	return s.PID.OK && m.filtered(fmt.Sprintf("%d", s.PID.V))
}

// appendDrawer adds the log drawer under the table, keeping the total height.
func (m Model) appendDrawer(lines []string, height int) []string {
	title := fmt.Sprintf("── %s logs (5) ─ %s", m.drawer.name, "esc closes")
	drawer := []string{m.pal.heading.Render(fit(title, m.width))}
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
	keep := height - len(drawer)
	if keep < 2 {
		keep = 2
	}
	if len(lines) > keep {
		lines = lines[:keep]
	}
	return append(lines, drawer...)
}
