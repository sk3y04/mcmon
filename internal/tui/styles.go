package tui

import (
	"os"
	"strconv"

	"charm.land/lipgloss/v2"
)

// palette is the TUI colour scheme. Percent values are coloured by severity.
type palette struct {
	enabled bool
	title   lipgloss.Style
	tab     lipgloss.Style
	tabSel  lipgloss.Style
	sel     lipgloss.Style
	dim     lipgloss.Style
	banner  lipgloss.Style
	green   lipgloss.Style
	yellow  lipgloss.Style
	red     lipgloss.Style
	heading lipgloss.Style
}

// newPalette builds the styles, honouring NO_COLOR.
func newPalette() palette {
	noColor := os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"
	base := lipgloss.NewStyle()
	if noColor {
		// No SGR at all: not even bold or reverse. Selection is shown by the
		// "> " gutter, so the output stays byte-identical to plain text (and
		// the golden files stay readable).
		return palette{
			enabled: false, title: base, tab: base, tabSel: base, sel: base,
			dim: base, banner: base, green: base, yellow: base, red: base, heading: base,
		}
	}
	return palette{
		enabled: true,
		title:   base.Bold(true).Foreground(lipgloss.Color("252")),
		tab:     base.Foreground(lipgloss.Color("245")),
		tabSel:  base.Bold(true).Foreground(lipgloss.Color("231")).Background(lipgloss.Color("62")),
		sel:     base.Foreground(lipgloss.Color("231")).Background(lipgloss.Color("238")),
		dim:     base.Foreground(lipgloss.Color("242")),
		banner:  base.Bold(true).Foreground(lipgloss.Color("214")),
		green:   base.Foreground(lipgloss.Color("40")),
		yellow:  base.Foreground(lipgloss.Color("220")),
		red:     base.Foreground(lipgloss.Color("196")),
		heading: base.Bold(true).Foreground(lipgloss.Color("250")),
	}
}

// pctStyle colours a percentage by severity: <50 green, <80 yellow, else red.
func (p palette) pctStyle(v float64) lipgloss.Style {
	switch {
	case v < 50:
		return p.green
	case v < 80:
		return p.yellow
	default:
		return p.red
	}
}

// pctText renders a percentage with its severity colour.
func (p palette) pctText(v float64) string {
	return p.pctStyle(v).Render(FormatPct(v))
}

// ansi256 returns a 256-colour code or "" when colour is disabled.
func (p palette) ansi256(code int) string {
	if !p.enabled {
		return ""
	}
	return strconv.Itoa(code)
}
