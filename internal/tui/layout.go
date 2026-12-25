package tui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// truncateWidth shortens an ANSI-styled string to at most width display cells
// without corrupting its escape sequences.
func truncateWidth(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if displayWidth(s) <= width {
		return s
	}
	return ansi.Truncate(s, width, "…")
}

// pane draws content inside a rounded, single-cell border of exactly width by
// height cells. The title sits in the top edge; the active pane's border and
// title are highlighted.
func (m Model) pane(title string, content []string, width, height int, active bool) []string {
	if width < 4 {
		width = 4
	}
	if height < 3 {
		height = 3
	}
	innerW, innerH := width-2, height-2
	b := lipgloss.RoundedBorder()
	border := m.pal.border
	titleStyle := m.pal.dim
	if active {
		// The frame stays muted grey; only the focused pane's title is lifted.
		titleStyle = m.pal.title
	}

	// ╭─ Title ───────────╮
	t := Truncate(title, innerW-4)
	label := " " + t + " "
	fill := innerW - 1 - displayWidth(label)
	if fill < 0 {
		label = PadRight(t, innerW-2)
		fill = 0
	}
	top := border.Render(b.TopLeft+b.Top) + titleStyle.Render(label) +
		border.Render(strings.Repeat(b.Top, fill)+b.TopRight)
	bottom := border.Render(b.BottomLeft + strings.Repeat(b.Bottom, innerW) + b.BottomRight)
	left, right := border.Render(b.Left), border.Render(b.Right)
	emptyRow := left + spaces(innerW) + right

	out := make([]string, 0, height)
	out = append(out, top)
	for i := range innerH {
		if i < len(content) && content[i] != "" {
			out = append(out, left+padANSI(content[i], innerW)+right)
			continue
		}
		out = append(out, emptyRow)
	}
	return append(out, bottom)
}

// kvCell is one labelled metric inside the inspector grid. The value may
// already carry its own styling (sparklines); style is applied on top and is
// usually the zero style.
type kvCell struct {
	label string
	value string
	style lipgloss.Style
}

// gridParts lays two metric columns side by side when the pane is wide enough,
// returning nil when the caller should fall back to a single column. The
// inspector uses it so full-width (stacked) panes do not waste half their width
// on trailing blanks.
func (m Model) gridParts(left, right []kvCell, width int) []string {
	const labelW = 12
	colW := (width - 1) / 2
	if colW < 32 {
		return nil
	}
	cell := func(c kvCell) string {
		if c.label == "" {
			return spaces(colW)
		}
		style := c.style
		if style.GetForeground() == (lipgloss.NoColor{}) {
			style = m.pal.value
		}
		v := truncateWidth(c.value, colW-labelW)
		line := m.pal.label.Render(PadRight(Truncate(c.label, labelW), labelW)) + style.Render(v)
		return padANSI(line, colW)
	}
	n := max(len(right), len(left))
	out := make([]string, 0, n)
	for i := range n {
		var l, r kvCell
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		out = append(out, cell(l)+" "+cell(r))
	}
	return out
}
