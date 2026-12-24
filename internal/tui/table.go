package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// col describes one table column.
type col struct {
	title   string
	weight  int
	right   bool
	sortID  int  // >=0 when this column is sortable; matches tabState.sortCol
	numeric bool // true when default sort direction (!reverse) is descending
}

// tableView configures renderTable for one tab.
type tableView struct {
	cols     []col
	rows     []row
	height   int
	sortCol  int
	reverse  bool
	meta     string // left side of the context bar (title, counts, modes)
	emptyMsg string
}

func colWidths(cols []col, width int) []int {
	total := 0
	for _, c := range cols {
		total += c.weight
	}
	if total == 0 {
		total = 1
	}
	avail := max(width-(len(cols)-1), len(cols))
	out := make([]int, len(cols))
	used := 0
	for i, c := range cols {
		w := max(avail*c.weight/total, 3)
		out[i] = w
		used += w
	}
	if used < avail {
		out[0] += avail - used
	}
	for used > avail && len(out) > 0 {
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

func renderCell(s string, w int, right bool) string {
	if right {
		return PadLeft(s, w)
	}
	return PadRight(s, w)
}

func cellStyle(r row, j int) lipgloss.Style {
	if j < len(r.styles) {
		return r.styles[j]
	}
	return lipgloss.Style{}
}

func sortArrow(numeric, reverse bool) string {
	if numeric {
		if reverse {
			return "▲"
		}
		return "▼"
	}
	if reverse {
		return "▼"
	}
	return "▲"
}

// renderTable draws a context bar, sortable column headers with an active-sort
// arrow, a subtle divider, and the visible slice of rows with the selection
// pinned on screen.
func (m Model) renderTable(tv tableView) []string {
	const gutter = 2
	bodyW := max(m.width-gutter, len(tv.cols))
	widths := colWidths(tv.cols, bodyW)

	// Reserve 3 chrome rows: context bar, column header, horizontal rule.
	viewH := max(tv.height-3, 0)
	sel := m.selKey()
	selIdx := -1
	for i, r := range tv.rows {
		if r.key == sel {
			selIdx = i
			break
		}
	}
	start := 0
	if viewH > 0 && selIdx >= viewH {
		start = selIdx - viewH + 1
	}
	if viewH > 0 && len(tv.rows) > viewH && start > len(tv.rows)-viewH {
		start = len(tv.rows) - viewH
	}
	if start < 0 {
		start = 0
	}
	end := min(start+viewH, len(tv.rows))

	var out []string
	if tv.height >= 1 {
		out = append(out, m.renderTableMeta(tv, start, end))
	}
	if tv.height <= 1 {
		return out
	}

	var head strings.Builder
	for i, c := range tv.cols {
		if i > 0 {
			head.WriteByte(' ')
		}
		title := c.title
		if c.sortID >= 0 && c.sortID == tv.sortCol {
			title += " " + sortArrow(c.numeric, tv.reverse)
		}
		head.WriteString(renderCell(title, widths[i], c.right))
	}
	out = append(out, m.pal.heading.Render("  "+PadRight(head.String(), bodyW)))
	if tv.height <= 2 {
		return out
	}
	out = append(out, m.pal.border.Render(strings.Repeat("─", m.width)))

	for i := start; i < end && len(out) < tv.height; i++ {
		r := tv.rows[i]
		selected := r.key == sel
		var b strings.Builder
		for j := range tv.cols {
			if j > 0 {
				b.WriteByte(' ')
			}
			cell := ""
			if j < len(r.cells) {
				cell = r.cells[j]
			}
			rendered := renderCell(cell, widths[j], tv.cols[j].right)
			// Colour the padded cell so alignment is unaffected; skip it on
			// the selected row, where a nested SGR reset breaks reverse video.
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
	if len(tv.rows) == 0 && len(out) < tv.height {
		msg := tv.emptyMsg
		if msg == "" {
			msg = "no matching rows"
		}
		out = append(out, m.pal.dim.Render("  "+msg))
	}
	return out
}

func (m Model) renderTableMeta(tv tableView, start, end int) string {
	left := "  " + tv.meta
	if m.filter != "" {
		left += " · filter: " + m.filter
	}
	right := ""
	if len(tv.rows) > 0 && end > start {
		right = fmt.Sprintf("%d–%d/%d ", start+1, end, len(tv.rows))
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return m.pal.dim.Render(fit(left, m.width))
	}
	return m.pal.dim.Render(left + strings.Repeat(" ", gap) + right)
}
