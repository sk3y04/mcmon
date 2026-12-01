package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
)

// col describes one table column.
type col struct {
	title  string
	weight int
	right  bool
}

// colWidths distributes the terminal width over the columns.
func colWidths(cols []col, width int) []int {
	total := 0
	for _, c := range cols {
		total += c.weight
	}
	if total == 0 {
		total = 1
	}
	avail := width - (len(cols) - 1) // one space gutter between columns
	if avail < len(cols) {
		avail = len(cols)
	}
	out := make([]int, len(cols))
	used := 0
	for i, c := range cols {
		w := avail * c.weight / total
		if w < 3 {
			w = 3
		}
		out[i] = w
		used += w
	}
	// Give the rounding remainder to the first (name) column.
	if used < avail {
		out[0] += avail - used
	}
	for used > avail && len(out) > 0 {
		// Shrink the widest column when the minimum widths overflow a tiny screen.
		idx := 0
		for i := range out {
			if out[i] > out[idx] {
				idx = i
			}
		}
		if out[idx] <= 3 {
			break
		}
		out[idx]--
		used--
	}
	return out
}

// renderCell formats one cell to an exact width.
func renderCell(s string, w int, right bool) string {
	if right {
		return PadLeft(s, w)
	}
	return PadRight(s, w)
}

// cellStyle returns the style for column j of r, or the zero style.
func cellStyle(r row, j int) lipgloss.Style {
	if j < len(r.styles) {
		return r.styles[j]
	}
	return lipgloss.Style{}
}

// renderTable draws a header plus the visible slice of rows, keeping the
// selected row on screen and marking it with the selection style.
func (m Model) renderTable(cols []col, rows []row, height int) []string {
	// A two-cell gutter carries the selection marker so the highlighted row is
	// identifiable without colour.
	const gutter = 2
	bodyW := m.width - gutter
	if bodyW < len(cols) {
		bodyW = len(cols)
	}
	widths := colWidths(cols, bodyW)
	var head strings.Builder
	for i, c := range cols {
		if i > 0 {
			head.WriteByte(' ')
		}
		head.WriteString(renderCell(c.title, widths[i], c.right))
	}
	out := []string{m.pal.heading.Render("  " + PadRight(head.String(), bodyW))}
	if height <= 1 {
		return out
	}
	sel := m.selKey()
	selIdx := -1
	for i, r := range rows {
		if r.key == sel {
			selIdx = i
			break
		}
	}
	start := 0
	if selIdx >= height-1 {
		start = selIdx - (height - 1) + 1
	}
	if start > len(rows)-(height-1) && len(rows) > height-1 {
		start = len(rows) - (height - 1)
	}
	if start < 0 {
		start = 0
	}
	for i := start; i < len(rows) && len(out) < height; i++ {
		r := rows[i]
		selected := r.key == sel
		var b strings.Builder
		for j := range cols {
			if j > 0 {
				b.WriteByte(' ')
			}
			cell := ""
			if j < len(r.cells) {
				cell = r.cells[j]
			}
			rendered := renderCell(cell, widths[j], cols[j].right)
			// Colour the padded cell so alignment is unaffected; skip it on
			// the selected row, where a reset would end the reverse video
			// halfway across the line.
			if !selected {
				rendered = cellStyle(r, j).Render(rendered)
			}
			b.WriteString(rendered)
		}
		marker := "  "
		if selected {
			marker = "> "
		}
		line := marker + PadRight(b.String(), bodyW)
		if selected {
			line = m.pal.sel.Render(line)
		}
		out = append(out, line)
	}
	if len(rows) == 0 {
		out = append(out, m.pal.dim.Render("  no matching rows"))
	}
	return out
}
