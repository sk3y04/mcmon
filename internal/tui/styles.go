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
//
// The *StylesCache maps intern per-row style slices by severity-class
// combination: a 1000-row table has only a handful of distinct combinations,
// and allocating + copying eight lipgloss.Style structs per row per frame was
// the dominant TUI cost. The maps are created in newPalette and shared by
// palette copies; only the single TUI goroutine (Update/View) touches them.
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
	badge   lipgloss.Style

	procStylesCache map[procStylesKey][]lipgloss.Style
	appStylesCache  map[appStylesKey][]lipgloss.Style
	svcStylesCache  map[svcStylesKey][]lipgloss.Style
}

type accentSet struct {
	red, green, yellow, blue, magenta, cyan string
}

// accentColors returns the six severity accents. The default palette uses
// muted xterm 256-colour indexes so a monochrome ANSI palette cannot wash the
// semantics out without turning the UI into neon; MCMON_COLOR=theme|ansi|16
// restores theme-adaptive ANSI 0-15 accents.
func accentColors() accentSet {
	switch strings.ToLower(os.Getenv("MCMON_COLOR")) {
	case "theme", "ansi", "16":
		return accentSet{red: "1", green: "2", yellow: "3", blue: "4", magenta: "5", cyan: "6"}
	default:
		return accentSet{red: "167", green: "71", yellow: "179", blue: "67", magenta: "132", cyan: "72"}
	}
}

// newPalette builds the styles, honouring NO_COLOR.
func newPalette() palette {
	noColor := os.Getenv("NO_COLOR") != "" || os.Getenv("TERM") == "dumb"
	base := lipgloss.NewStyle()
	caches := palette{
		procStylesCache: map[procStylesKey][]lipgloss.Style{},
		appStylesCache:  map[appStylesKey][]lipgloss.Style{},
		svcStylesCache:  map[svcStylesKey][]lipgloss.Style{},
	}
	if noColor {
		// No SGR at all: not even bold or reverse. Selection is shown by the
		// "> " gutter, so the output stays byte-identical to plain text (and
		// the golden files stay readable).
		caches.value, caches.title, caches.tab, caches.tabSel = base, base, base, base
		caches.sel, caches.dim, caches.label, caches.banner = base, base, base, base
		caches.green, caches.yellow, caches.red, caches.blue = base, base, base, base
		caches.magenta, caches.cyan, caches.border, caches.heading = base, base, base, base
		caches.badge = base
		return caches
	}
	acc := accentColors()
	caches.value = base
	// Headings and the active pane title use the default foreground so they
	// stay legible on light and dark themes alike.
	caches.title = base.Bold(true)
	caches.tab = base.Foreground(lipgloss.Color("8"))
	caches.tabSel = base.Bold(true).Reverse(true)
	caches.sel = base.Reverse(true)
	caches.dim = base.Foreground(lipgloss.Color("8"))
	caches.label = base.Foreground(lipgloss.Color("8"))
	caches.banner = base.Bold(true).Foreground(lipgloss.Color(acc.yellow))
	caches.green = base.Foreground(lipgloss.Color(acc.green))
	caches.yellow = base.Foreground(lipgloss.Color(acc.yellow))
	caches.red = base.Foreground(lipgloss.Color(acc.red))
	caches.blue = base.Foreground(lipgloss.Color(acc.blue))
	caches.magenta = base.Foreground(lipgloss.Color(acc.magenta))
	caches.cyan = base.Foreground(lipgloss.Color(acc.cyan))
	caches.border = base.Foreground(lipgloss.Color("8"))
	caches.heading = base.Bold(true)
	caches.badge = base.Bold(true).Foreground(lipgloss.Color(acc.yellow))
	return caches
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
	switch loadClassID(v) {
	case 0:
		return loadIdle
	case 1:
		return loadLow
	case 2:
		return loadBusy
	default:
		return loadHot
	}
}

// loadClassID is loadClass as a compact ordinal for the style-interning keys.
func loadClassID(v float64) uint8 {
	switch {
	case v <= 0:
		return 0
	case v < 50:
		return 1
	case v <= 80:
		return 2
	default:
		return 3
	}
}

// loadStyle colours a utilisation value: gray idle, green low, yellow busy,
// red hot.
func (p palette) loadStyle(v float64) lipgloss.Style {
	switch loadClassID(v) {
	case 0:
		return p.dim
	case 1:
		return p.green
	case 2:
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

// stateClass maps a process/service state to its severity ordinal; stateStyle
// and the style-interning keys share it so they can never drift apart.
func stateClass(state string) uint8 {
	switch state {
	case "running":
		return 0
	case "failed", "zombie", "dead":
		return 1
	case "stopped":
		return 2
	case "disabled", "sleeping", "sleeping_uninterruptible", "idle", "parked", "tracing":
		return 3
	}
	return 4
}

// stateStyle colours a process state or a service state: running green,
// failed/zombie/dead red, stopped yellow, sleeping/disabled muted.
func (p palette) stateStyle(state string) lipgloss.Style {
	switch stateClass(state) {
	case 0:
		return p.green
	case 1:
		return p.red
	case 2:
		return p.yellow
	case 3:
		return p.dim
	}
	return p.value
}

// rateClassID is the rate severity ordinal: muted when idle, cyan when moving.
func rateClassID(bps float64) uint8 {
	if bps <= 0 {
		return 0
	}
	return 1
}

// rateStyle colours a transfer rate: muted when idle, cyan when moving.
func (p palette) rateStyle(bps float64) lipgloss.Style {
	if rateClassID(bps) == 0 {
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
func (p palette) spark(vals []float64, width int, ceilVal float64, kind string) string {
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
	return style.Render(Spark(vals, width, ceilVal))
}

// sparkLeft renders a category-tinted sparkline left-aligned against its label
// so inspector graphs start immediately after the label column instead of
// leaving a wide blank gap on startup.
func (p palette) sparkLeft(vals []float64, width int, ceilVal float64, kind string) string {
	if width <= 0 || len(vals) == 0 {
		return ""
	}
	return p.spark(vals, min(len(vals), width), ceilVal, kind)
}

// kv renders a grey label and a default-foreground value.
func (p palette) kv(k, v string) string {
	return p.label.Render(PadRight(k, 14)) + v
}

// kvStyle is kv with the value in an explicit style (severity colour).
func (p palette) kvStyle(k, v string, style lipgloss.Style) string {
	return p.label.Render(PadRight(k, 14)) + style.Render(v)
}

// Interned per-row style slices. A table row's styles are fully determined by
// a few severity classes, and a 1000-row table contains only a handful of
// distinct combinations; interning replaces a per-row slice allocation and
// eight lipgloss.Style copies with one map lookup. The returned slices are
// shared and MUST be treated as read-only (renderTable only reads them).

type procStylesKey struct {
	state, cpu, disk, gpu uint8
	gpuMemZero            bool
}

// procStyles returns the process-row cell styles: name, pid, state, CPU%,
// memory, disk, GPU%, GPU mem.
func (p palette) procStyles(state string, cpu, disk, gpu float64, gpuMemZero bool) []lipgloss.Style {
	k := procStylesKey{stateClass(state), loadClassID(cpu), rateClassID(disk), loadClassID(gpu), gpuMemZero}
	if s := p.procStylesCache[k]; s != nil {
		return s
	}
	gpuMem := p.value
	if gpuMemZero {
		gpuMem = p.dim
	}
	s := []lipgloss.Style{
		p.value, // name
		p.dim,   // pid
		p.stateStyle(state),
		p.loadStyle(cpu),
		p.value, // memory (absolute usage, no severity scale)
		p.rateStyle(disk),
		p.loadStyle(gpu),
		gpuMem,
	}
	p.procStylesCache[k] = s
	return s
}

type appStylesKey struct {
	cpu, disk, gpu uint8
	gpuMemZero     bool
	child          bool // expanded primary-process row (dim name/pid)
}

// appStyles returns the app-row (or expanded child-row) cell styles: name,
// PID count, CPU%, memory, disk, GPU%, GPU mem.
func (p palette) appStyles(cpu, disk, gpu float64, gpuMemZero, child bool) []lipgloss.Style {
	k := appStylesKey{loadClassID(cpu), rateClassID(disk), loadClassID(gpu), gpuMemZero, child}
	if s := p.appStylesCache[k]; s != nil {
		return s
	}
	gpuMem := p.value
	if gpuMemZero {
		gpuMem = p.dim
	}
	name, pid := p.value, p.dim
	if child {
		name = p.dim
	}
	s := []lipgloss.Style{
		name,
		pid,
		p.loadStyle(cpu),
		p.value, // memory
		p.rateStyle(disk),
		p.loadStyle(gpu),
		gpuMem,
	}
	p.appStylesCache[k] = s
	return s
}

type svcStylesKey struct {
	state, cpu uint8
	enabled    bool
}

// svcStyles returns the service-row cell styles: name, state, PID, user,
// enabled, CPU%, memory, description.
func (p palette) svcStyles(state string, enabled bool, cpu float64) []lipgloss.Style {
	k := svcStylesKey{stateClass(state), loadClassID(cpu), enabled}
	if s := p.svcStylesCache[k]; s != nil {
		return s
	}
	enabledStyle := p.dim
	if enabled {
		enabledStyle = p.green
	}
	s := []lipgloss.Style{
		p.value, // name
		p.stateStyle(state),
		p.dim, // pid
		p.dim, // user
		enabledStyle,
		p.loadStyle(cpu),
		p.value, // memory
		p.dim,   // description
	}
	p.svcStylesCache[k] = s
	return s
}
