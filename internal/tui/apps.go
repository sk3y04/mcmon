package tui

import (
	"fmt"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/example/mcmon/internal/models"
)

// appRows returns the App rows, expanding an app into its primary processes
// when the user pressed enter on it.
func (m *Model) appRows() []row {
	apps := append([]models.App(nil), m.table.Apps...)
	col := m.apps.sortCol
	rev := m.apps.reverse
	sort.SliceStable(apps, func(i, j int) bool {
		a, b := apps[i], apps[j]
		switch col {
		case 1: // PIDs
			return numLess(float64(len(a.PIDs)), float64(len(b.PIDs)), rev)
		case 2: // CPU
			return numLess(a.Usage.CPUPct, b.Usage.CPUPct, rev)
		case 3: // memory
			return numLess(float64(a.Usage.MemoryBytes), float64(b.Usage.MemoryBytes), rev)
		default:
			if rev {
				return a.ID > b.ID
			}
			return a.ID < b.ID
		}
	})
	var rows []row
	for _, a := range apps {
		if !m.appMatches(a) {
			continue
		}
		gpuMem := m.pal.value
		if a.Usage.GPUMemBytes == 0 {
			gpuMem = m.pal.dim
		}
		rows = append(rows, row{key: a.ID, cells: []string{
			Truncate(a.Name, 40),
			fmt.Sprintf("%d", len(a.PIDs)),
			FormatPct(a.Usage.CPUPct),
			FormatBytes(a.Usage.MemoryBytes),
			FormatRate(a.Usage.DiskBps),
			FormatPct(a.Usage.GPUPct),
			FormatBytes(a.Usage.GPUMemBytes),
		}, styles: []lipgloss.Style{
			m.pal.value, // name
			m.pal.dim,   // pid count
			m.pal.loadStyle(a.Usage.CPUPct),
			m.pal.value, // memory
			m.pal.rateStyle(a.Usage.DiskBps),
			m.pal.loadStyle(a.Usage.GPUPct),
			gpuMem,
		}})
		if !m.apps.expanded[a.ID] {
			continue
		}
		for _, pid := range a.Primary {
			p := m.table.Procs[pid]
			if p == nil {
				continue
			}
			u := p.Usage
			childGPU := m.pal.value
			if u.GPUMemBytes == 0 {
				childGPU = m.pal.dim
			}
			rows = append(rows, row{key: fmt.Sprintf("app:%s:%d", a.ID, pid), cells: []string{
				"  └─ " + Truncate(DisplayName(p), 36),
				fmt.Sprintf("%d", pid),
				FormatPct(u.CPUPct),
				FormatBytes(u.MemoryBytes),
				FormatRate(u.DiskBps),
				FormatPct(u.GPUPct),
				FormatBytes(u.GPUMemBytes),
			}, styles: []lipgloss.Style{
				m.pal.dim,
				m.pal.dim,
				m.pal.loadStyle(u.CPUPct),
				m.pal.value,
				m.pal.rateStyle(u.DiskBps),
				m.pal.loadStyle(u.GPUPct),
				childGPU,
			}})
		}
	}
	return rows
}

// appMatches applies the filter to the app name and to each of its PIDs, the
// same rule the Processes tab uses.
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
		{title: "Name", weight: 34},
		{title: "PIDs", weight: 7, right: true},
		{title: "CPU %", weight: 9, right: true},
		{title: "Memory", weight: 12, right: true},
		{title: "Disk", weight: 11, right: true},
		{title: "GPU %", weight: 9, right: true},
		{title: "GPU Mem", weight: 12, right: true},
	}
	rows := m.appRows()
	height := m.height - 3
	if m.showHelp {
		height--
	}
	return stringList(m.renderTable(cols, rows, height))
}

func stringList(lines []string) string {
	return strings.Join(lines, "\n")
}
