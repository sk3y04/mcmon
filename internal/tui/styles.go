package tui

import (
	"os"
	"strings"

	"charm.land/lipgloss/v2"
)

// palette is the TUI colour scheme. Structural chrome (labels, borders, dim
// values) uses the terminal's ANSI grey so it follows the user's theme;
// severity accents live in the xterm 256-colour space because many themes map
// ANSI 0-15 to greys (foot's "dark monochrome", for one), which would erase
// every semantic colour. Bubble Tea converts 256-colour codes down to the
// terminal's detected profile, so 16-colour terminals still get usable
// colours. MCMON_COLOR=theme keeps the accents on ANSI 0-15 instead.
// NO_COLOR disables every attribute.
type palette struct {
	value   lipgloss.Style // default foreground, no attributes
	title   lipgloss.Style
	tab     lipgloss.Style
	tabSel  lipgloss.Style
	sel     lipgloss.Style
	dim     lipgloss.Style
	label   lipgloss.Style
	banner  lipgloss.Style
	green   lipgloss.Style
	yellow  lipgloss.Style
	red     lipgloss.Style
	blue    lipgloss.Style
	magenta lipgloss.Style
	cyan    lipgloss.Style
	border  lipgloss.Style
	heading lipgloss.Style
}

// accentColors returns the six severity accents. The default palette uses
// muted xterm 256-colour indexes so a monochrome ANSI palette cannot wash the
// semantics out without turning the UI into neon; MCMON_COLOR=theme|ansi|16
// restores theme-adaptive ANSI 0-15 accents.
func accentColors() (red, green, yellow, blue, magenta, cyan string) {
	switch strings.ToLower(os.Getenv("MCMON_COLOR")) {
	case "theme", "ansi", "16":
		return "1", "2", "3", "4", "5", "6"
	default:
		return "167", "71", "179", "67", "132", "72"
	}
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
			value: base, title: base, tab: base, tabSel: base,
			sel: base, dim: base, label: base, banner: base, green: base,
			yellow: base, red: base, blue: base, magenta: base, cyan: base,
			border: base, heading: base,
		}
	}
	red, green, yellow, blue, magenta, cyan := accentColors()
	return palette{
		value: base,
		// Headings and the active pane title use the default foreground so they
		// stay legible on light and dark themes alike.
		title:   base.Bold(true),
		tab:     base.Foreground(lipgloss.Color("8")),
		tabSel:  base.Bold(true).Reverse(true),
		sel:     base.Reverse(true),
		dim:     base.Foreground(lipgloss.Color("8")),
		label:   base.Foreground(lipgloss.Color("8")),
		banner:  base.Bold(true).Foreground(lipgloss.Color(yellow)),
		green:   base.Foreground(lipgloss.Color(green)),
		yellow:  base.Foreground(lipgloss.Color(yellow)),
		red:     base.Foreground(lipgloss.Color(red)),
		blue:    base.Foreground(lipgloss.Color(blue)),
		magenta: base.Foreground(lipgloss.Color(magenta)),
		cyan:    base.Foreground(lipgloss.Color(cyan)),
		border:  base.Foreground(lipgloss.Color("8")),
		heading: base.Bold(true),
	}
}

// Load severity classes. Thresholds are shared by every percentage in the UI:
// idle, low (1-50), busy (50-80), hot (>80). Temperatures are classified
// separately in tempStyle.
const (
	loadIdle = "idle"
	loadLow  = "low"
	loadBusy = "busy"
	loadHot  = "hot"
)

// loadClass maps a utilisation percentage to its severity class.
func (p palette) loadClass(v float64) string {
	switch {
	case v <= 0:
		return loadIdle
	case v < 50:
		return loadLow
	case v <= 80:
		return loadBusy
	default:
		return loadHot
	}
}

// loadStyle colours a utilisation value: gray idle, green low, yellow busy,
// red hot.
func (p palette) loadStyle(v float64) lipgloss.Style {
	switch p.loadClass(v) {
	case loadIdle:
		return p.dim
	case loadLow:
		return p.green
	case loadBusy:
		return p.yellow
	default:
		return p.red
	}
}

// pctStyle is kept as the name used by the rest of the UI.
func (p palette) pctStyle(v float64) lipgloss.Style { return p.loadStyle(v) }

// pctText renders a percentage with its severity colour.
func (p palette) pctText(v float64) string {
	return p.pctStyle(v).Render(FormatPct(v))
}

// tempStyle colours a temperature: warm (>=60 C) yellow, hot (>75 C) red.
func (p palette) tempStyle(c float64) lipgloss.Style {
	switch {
	case c > 75:
		return p.red
	case c >= 60:
		return p.yellow
	default:
		return p.value
	}
}

// stateStyle colours a process state or a service state: running green,
// failed/zombie/dead red, stopped yellow, sleeping/disabled muted.
func (p palette) stateStyle(state string) lipgloss.Style {
	switch state {
	case "running":
		return p.green
	case "failed", "zombie", "dead":
		return p.red
	case "stopped":
		return p.yellow
	case "disabled", "sleeping", "sleeping_uninterruptible", "idle", "parked", "tracing":
		return p.dim
	}
	return p.value
}

// rateStyle colours a transfer rate: muted when idle, cyan when moving.
func (p palette) rateStyle(bps float64) lipgloss.Style {
	if bps <= 0 {
		return p.dim
	}
	return p.cyan
}

// categoryStyle is the sparkline accent for a device kind.
func (p palette) categoryStyle(kind string) lipgloss.Style {
	switch kind {
	case "cpu":
		return p.blue
	case "mem":
		return p.magenta
	case "gpu":
		return p.green
	case "disk":
		return p.yellow
	case "net":
		return p.cyan
	default:
		return p.dim
	}
}

// spark renders a sparkline tinted by category, falling back to muted gray
// when the series is empty or completely flat.
func (p palette) spark(vals []float64, width int, max float64, kind string) string {
	if width <= 0 {
		return ""
	}
	flat := true
	for _, v := range vals {
		if v > 0 {
			flat = false
			break
		}
	}
	style := p.categoryStyle(kind)
	if flat {
		style = p.dim
	}
	return style.Render(Spark(vals, width, max))
}

// kv renders a grey label and a default-foreground value.
func (p palette) kv(k, v string) string {
	return p.label.Render(PadRight(k, 14)) + v
}

// kvStyle is kv with the value in an explicit style (severity colour).
func (p palette) kvStyle(k, v string, style lipgloss.Style) string {
	return p.label.Render(PadRight(k, 14)) + style.Render(v)
}
