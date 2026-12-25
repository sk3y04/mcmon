package tui

import (
	"fmt"
	"maps"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// OverviewColumns selects the column count of the Performance Overview grid.
type OverviewColumns int

// Overview grid column modes.
const (
	ColumnsAuto OverviewColumns = iota
	ColumnsOne
	ColumnsTwo
	ColumnsThree
)

// String returns the display label of the column mode.
func (c OverviewColumns) String() string {
	switch c {
	case ColumnsOne:
		return "1"
	case ColumnsTwo:
		return "2"
	case ColumnsThree:
		return "3"
	default:
		return "Auto"
	}
}

func (c OverviewColumns) next() OverviewColumns {
	switch c {
	case ColumnsAuto:
		return ColumnsOne
	case ColumnsOne:
		return ColumnsTwo
	case ColumnsTwo:
		return ColumnsThree
	default:
		return ColumnsAuto
	}
}

func (c OverviewColumns) prev() OverviewColumns {
	switch c {
	case ColumnsAuto:
		return ColumnsThree
	case ColumnsThree:
		return ColumnsTwo
	case ColumnsTwo:
		return ColumnsOne
	default:
		return ColumnsAuto
	}
}

// OverviewPreset identifies a built-in Overview layout preset or Custom after
// manual modifications.
type OverviewPreset int

// Built-in Overview presets.
const (
	PresetFull OverviewPreset = iota
	PresetClean
	PresetCompact
	PresetVertical
	PresetCustom
)

// String returns the display label of the preset.
func (p OverviewPreset) String() string {
	switch p {
	case PresetClean:
		return "Clean"
	case PresetCompact:
		return "Compact"
	case PresetVertical:
		return "Vertical"
	case PresetCustom:
		return "Custom"
	default:
		return "Full"
	}
}

func (p OverviewPreset) nextBuiltIn() OverviewPreset {
	switch p {
	case PresetFull:
		return PresetClean
	case PresetClean:
		return PresetCompact
	case PresetCompact:
		return PresetVertical
	default:
		return PresetFull
	}
}

// PerCoreMode controls how the CPU Overview card renders per-core utilisation.
type PerCoreMode int

// Per-core rendering modes for the CPU Overview card.
const (
	PerCoreFull PerCoreMode = iota
	PerCoreCompact
	PerCoreOff
)

// String returns the display label of the per-core mode.
func (m PerCoreMode) String() string {
	switch m {
	case PerCoreCompact:
		return "Compact"
	case PerCoreOff:
		return "Off"
	default:
		return "Full"
	}
}

func (m PerCoreMode) next() PerCoreMode {
	switch m {
	case PerCoreFull:
		return PerCoreCompact
	case PerCoreCompact:
		return PerCoreOff
	default:
		return PerCoreFull
	}
}

const (
	defaultOverviewTopProcs = 5
	emptyOverviewMessage    = "No overview cards visible — press c to customize"
)

var (
	overviewTopProcOptions  = []int{0, 3, 5, 8}
	overviewIntervalOptions = []time.Duration{
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		5 * time.Second,
	}
)

// OverviewConfig holds in-memory runtime customization state for the
// Performance Overview tab.
type OverviewConfig struct {
	Preset       OverviewPreset
	CardOrder    []string
	CardHidden   map[string]bool
	Columns      OverviewColumns
	Interval     time.Duration
	ShowSpark    bool
	TopProcs     int
	ShowMeta     bool
	PerCore      PerCoreMode
	ShowKernel   bool
	ShowMemState bool
	ShowSwapZram bool
	ShowGPUSens  bool
	ShowGPUExtra bool
}

// DefaultOverviewConfig returns the default Overview customization state (the
// Full preset) with interval as the initial polling cadence (defaulting to 1s
// if non-positive).
func DefaultOverviewConfig(interval time.Duration) OverviewConfig {
	if interval <= 0 {
		interval = time.Second
	}
	cfg := OverviewConfig{Interval: interval}
	cfg.ApplyPreset(PresetFull)
	return cfg
}

// ApplyPreset applies one of the built-in presets (Full, Clean, Compact,
// Vertical) while preserving the user's hidden cards, card order, and live
// refresh interval.
func (c *OverviewConfig) ApplyPreset(p OverviewPreset) {
	c.Columns = ColumnsAuto
	c.ShowSpark = true
	c.TopProcs = defaultOverviewTopProcs
	c.ShowMeta = true
	c.PerCore = PerCoreFull
	c.ShowKernel = true
	c.ShowMemState = true
	c.ShowSwapZram = true
	c.ShowGPUSens = true
	c.ShowGPUExtra = true

	switch p {
	case PresetClean:
		c.Preset = PresetClean
		c.TopProcs = 0
		c.ShowMeta = false
		c.ShowMemState = false
	case PresetCompact:
		c.Preset = PresetCompact
		c.PerCore = PerCoreCompact
		c.TopProcs = 0
		c.ShowMeta = false
		c.ShowGPUExtra = false
	case PresetVertical:
		c.Preset = PresetVertical
		c.Columns = ColumnsOne
		c.PerCore = PerCoreCompact
		c.TopProcs = 3
	default:
		c.Preset = PresetFull
	}
}

// hasCustomCards reports whether the user has hidden or reordered any card.
func (c OverviewConfig) hasCustomCards() bool {
	return len(c.CardHidden) > 0 || len(c.CardOrder) > 0
}

// IsCardVisible reports whether the card identified by key is shown on Overview.
func (c OverviewConfig) IsCardVisible(key string) bool {
	return !c.CardHidden[key]
}

// SetCardVisible sets visibility for the card identified by key without
// mutating any shared map held by earlier Model value copies.
func (c *OverviewConfig) SetCardVisible(key string, visible bool) {
	if visible {
		if !c.CardHidden[key] {
			return
		}
		cloned := maps.Clone(c.CardHidden)
		delete(cloned, key)
		c.CardHidden = cloned
		return
	}
	if c.CardHidden[key] {
		return
	}
	cloned := maps.Clone(c.CardHidden)
	if cloned == nil {
		cloned = map[string]bool{}
	}
	cloned[key] = true
	c.CardHidden = cloned
}

// ToggleCard flips visibility for the card identified by key.
func (c *OverviewConfig) ToggleCard(key string) {
	c.SetCardVisible(key, !c.IsCardVisible(key))
}

// NextTopProcs advances TopProcs through the supported row-count presets
// (0, 3, 5, 8).
func (c *OverviewConfig) NextTopProcs() {
	for i, v := range overviewTopProcOptions {
		if c.TopProcs == v {
			c.TopProcs = overviewTopProcOptions[(i+1)%len(overviewTopProcOptions)]
			return
		}
	}
	for _, v := range overviewTopProcOptions {
		if v > c.TopProcs {
			c.TopProcs = v
			return
		}
	}
	c.TopProcs = overviewTopProcOptions[0]
}

// NextInterval advances Interval through the supported polling presets
// (500ms, 1s, 2s, 5s).
func (c *OverviewConfig) NextInterval() {
	for i, v := range overviewIntervalOptions {
		if c.Interval == v {
			c.Interval = overviewIntervalOptions[(i+1)%len(overviewIntervalOptions)]
			return
		}
	}
	for _, v := range overviewIntervalOptions {
		if v > c.Interval {
			c.Interval = v
			return
		}
	}
	c.Interval = overviewIntervalOptions[0]
}

// ovLayoutKey is a comparable cache key capturing every OverviewConfig field
// and the resolved visible card sequence so caches invalidate reliably without
// allocating.
type ovLayoutKey struct {
	cardsHash    uint64
	cardCount    int
	columns      OverviewColumns
	showSpark    bool
	topProcs     int
	showMeta     bool
	perCore      PerCoreMode
	showKernel   bool
	showMemState bool
	showSwapZram bool
	showGPUSens  bool
	showGPUExtra bool
}

func fnvMixString(h uint64, s string) uint64 {
	const prime = 1099511628211
	for i := range len(s) {
		h ^= uint64(s[i])
		h *= prime
	}
	h ^= 0xff
	h *= prime
	return h
}

func (m Model) overviewLayoutKey(cards []ovCard) ovLayoutKey {
	var h uint64 = 14695981039346656037
	for _, c := range cards {
		h = fnvMixString(h, c.key)
	}
	return ovLayoutKey{
		cardsHash:    h,
		cardCount:    len(cards),
		columns:      m.ovCfg.Columns,
		showSpark:    m.ovCfg.ShowSpark,
		topProcs:     m.overviewTopProcsLimit(),
		showMeta:     m.ovCfg.ShowMeta,
		perCore:      m.ovCfg.PerCore,
		showKernel:   m.ovCfg.ShowKernel,
		showMemState: m.ovCfg.ShowMemState,
		showSwapZram: m.ovCfg.ShowSwapZram,
		showGPUSens:  m.ovCfg.ShowGPUSens,
		showGPUExtra: m.ovCfg.ShowGPUExtra,
	}
}

func (m Model) customizeCardsHash() uint64 {
	var h uint64 = 14695981039346656037
	for _, e := range m.allOverviewCards() {
		h = fnvMixString(h, e.card.key)
		h = fnvMixString(h, e.card.title)
		if e.visible {
			h = fnvMixString(h, "1")
		} else {
			h = fnvMixString(h, "0")
		}
	}
	return h
}

// ovCardEntry pairs a detected card with its current visibility flag.
type ovCardEntry struct {
	card    ovCard
	visible bool
}

const (
	ovSecCards = iota
	ovSecMetrics
	ovSecLayout
	ovSecCount
)

var ovSectionNames = [ovSecCount]string{"Cards", "Metrics", "Layout"}

const (
	ovMetricSpark = iota
	ovMetricTopProcs
	ovMetricMeta
	ovMetricPerCore
	ovMetricKernel
	ovMetricMemState
	ovMetricSwapZram
	ovMetricGPUSens
	ovMetricGPUExtra
	ovMetricCount
)

const (
	ovLayoutPreset = iota
	ovLayoutColumns
	ovLayoutInterval
	ovLayoutCount
)

func (m Model) customizeItemCount() int {
	switch m.ovCustSec {
	case ovSecCards:
		return len(m.allOverviewCards())
	case ovSecMetrics:
		return ovMetricCount
	default:
		return ovLayoutCount
	}
}

func (m *Model) clampCustomizeCursor() {
	if m.ovCustSec < 0 || m.ovCustSec >= ovSecCount {
		m.ovCustSec = ovSecCards
	}
	n := m.customizeItemCount()
	if n == 0 {
		m.ovCustIdx = 0
		return
	}
	if m.ovCustIdx < 0 {
		m.ovCustIdx = 0
	}
	if m.ovCustIdx >= n {
		m.ovCustIdx = n - 1
	}
}

func (m *Model) moveCustomizeCursor(delta int) {
	n := m.customizeItemCount()
	if n == 0 {
		m.ovCustIdx = 0
		return
	}
	m.ovCustIdx = min(max(m.ovCustIdx+delta, 0), n-1)
}

func (m Model) handleCustomizeKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "ctrl+c":
		return m, tea.Quit
	case "esc", "c", "q":
		m.ovCustomize = false
		return m, nil
	case "tab", "l", "right":
		m.ovCustSec = (m.ovCustSec + 1) % ovSecCount
		m.ovCustIdx = 0
		m.clampCustomizeCursor()
	case "shift+tab", "h", "left":
		m.ovCustSec = (m.ovCustSec + ovSecCount - 1) % ovSecCount
		m.ovCustIdx = 0
		m.clampCustomizeCursor()
	case "j", "down":
		m.moveCustomizeCursor(1)
	case "k", "up":
		m.moveCustomizeCursor(-1)
	case "K", "shift+up", "shift+k":
		if m.ovCustSec == ovSecCards && m.reorderCustomizeCard(-1) {
			return m.withOverviewSave()
		}
	case "J", "shift+down", "shift+j":
		if m.ovCustSec == ovSecCards && m.reorderCustomizeCard(1) {
			return m.withOverviewSave()
		}
	case "space", " ", "enter":
		if m.activateCustomizeItem() {
			return m.withOverviewSave()
		}
	case "r":
		m.resetOverviewConfig()
		return m.withOverviewSave()
	}
	return m, nil
}

func (m *Model) reorderCustomizeCard(delta int) bool {
	entries := m.allOverviewCards()
	if len(entries) < 2 {
		return false
	}
	idx := m.ovCustIdx
	target := idx + delta
	if idx < 0 || idx >= len(entries) || target < 0 || target >= len(entries) {
		return false
	}
	prevFocus := m.ovFocusKey()
	order := make([]string, len(entries))
	for i, e := range entries {
		order[i] = e.card.key
	}
	order[idx], order[target] = order[target], order[idx]
	m.ovCfg.CardOrder = order
	m.ovCfg.Preset = PresetCustom
	m.ovCustIdx = target
	m.restoreOverviewFocus(prevFocus)
	return true
}

func (m *Model) activateCustomizeItem() bool {
	switch m.ovCustSec {
	case ovSecCards:
		entries := m.allOverviewCards()
		if m.ovCustIdx < 0 || m.ovCustIdx >= len(entries) {
			return false
		}
		prevFocus := m.ovFocusKey()
		m.ovCfg.ToggleCard(entries[m.ovCustIdx].card.key)
		m.ovCfg.Preset = PresetCustom
		m.restoreOverviewFocus(prevFocus)
		return true
	case ovSecMetrics:
		switch m.ovCustIdx {
		case ovMetricSpark:
			m.ovCfg.ShowSpark = !m.ovCfg.ShowSpark
		case ovMetricTopProcs:
			m.ovCfg.NextTopProcs()
			m.syncTopProcsState()
		case ovMetricMeta:
			m.ovCfg.ShowMeta = !m.ovCfg.ShowMeta
		case ovMetricPerCore:
			m.ovCfg.PerCore = m.ovCfg.PerCore.next()
		case ovMetricKernel:
			m.ovCfg.ShowKernel = !m.ovCfg.ShowKernel
		case ovMetricMemState:
			m.ovCfg.ShowMemState = !m.ovCfg.ShowMemState
		case ovMetricSwapZram:
			m.ovCfg.ShowSwapZram = !m.ovCfg.ShowSwapZram
		case ovMetricGPUSens:
			m.ovCfg.ShowGPUSens = !m.ovCfg.ShowGPUSens
		case ovMetricGPUExtra:
			m.ovCfg.ShowGPUExtra = !m.ovCfg.ShowGPUExtra
		default:
			return false
		}
		m.ovCfg.Preset = PresetCustom
		m.clampOverviewFocus()
		m.revealOverviewFocus()
		return true
	case ovSecLayout:
		switch m.ovCustIdx {
		case ovLayoutPreset:
			m.cycleOverviewPreset()
		case ovLayoutColumns:
			prevFocus := m.ovFocusKey()
			m.ovCfg.Columns = m.ovCfg.Columns.next()
			m.ovCfg.Preset = PresetCustom
			m.restoreOverviewFocus(prevFocus)
		case ovLayoutInterval:
			m.ovCfg.NextInterval()
			m.applyInterval()
		default:
			return false
		}
		return true
	}
	return false
}

func (m *Model) applyOverviewPreset(p OverviewPreset) {
	prevFocus := m.ovFocusKey()
	m.ovCfg.ApplyPreset(p)
	m.ovLastPreset = m.ovCfg.Preset
	m.syncTopProcsState()
	m.restoreOverviewFocus(prevFocus)
	m.setStatus("preset: " + m.ovCfg.Preset.String())
}

func (m *Model) cycleOverviewPreset() {
	base := m.ovCfg.Preset
	if base == PresetCustom {
		base = m.ovLastPreset
	}
	m.applyOverviewPreset(base.nextBuiltIn())
}

// overviewPresetBadge returns the header preset label when the Overview differs
// from the unmodified default Full layout, or "" when completely default.
func (m Model) overviewPresetBadge() string {
	if !m.overviewOn() {
		return ""
	}
	if m.ovCfg.Preset == PresetFull && !m.ovCfg.hasCustomCards() {
		return ""
	}
	return m.ovCfg.Preset.String()
}

// handleOverviewEditKey handles keystrokes while in-place Overview Edit Mode
// is active. Switching tabs automatically exits edit mode.
func (m Model) handleOverviewEditKey(key string) (tea.Model, tea.Cmd) {
	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "?":
		m.showHelp = true
	case "esc", "e":
		m.ovEditMode = false
	case "1", "2", "3", "4":
		m.ovEditMode = false
		m.setTab(int(key[0] - '1'))
		m.clampSelection()
	case "tab":
		m.ovEditMode = false
		m.setTab((m.tab + 1) % tabCount)
		m.clampSelection()
	case "shift+tab":
		m.ovEditMode = false
		m.setTab((m.tab + tabCount - 1) % tabCount)
		m.clampSelection()
	case "h", "left":
		m.overviewMove(0, -1)
	case "l", "right":
		m.overviewMove(0, 1)
	case "k", "up":
		m.overviewMove(-1, 0)
	case "j", "down":
		m.overviewMove(1, 0)
	case "H", "shift+left", "shift+h":
		if m.editSwapCard(0, -1) {
			return m.withOverviewSave()
		}
	case "L", "shift+right", "shift+l":
		if m.editSwapCard(0, 1) {
			return m.withOverviewSave()
		}
	case "K", "shift+up", "shift+k":
		if m.editSwapCard(-1, 0) {
			return m.withOverviewSave()
		}
	case "J", "shift+down", "shift+j":
		if m.editSwapCard(1, 0) {
			return m.withOverviewSave()
		}
	case "g":
		m.ovFocus = 0
		m.revealOverviewFocus()
	case "G":
		m.ovFocus = len(m.overviewCards()) - 1
		m.clampOverviewFocus()
		m.revealOverviewFocus()
	case "pgup":
		m.scrollOverview(-m.overviewHeight())
	case "pgdown":
		m.scrollOverview(m.overviewHeight())
	case "x":
		if m.editHideFocusedCard() {
			return m.withOverviewSave()
		}
	case "p":
		m.ovCfg.NextTopProcs()
		m.ovCfg.Preset = PresetCustom
		m.syncTopProcsState()
		m.clampOverviewFocus()
		m.revealOverviewFocus()
		return m.withOverviewSave()
	case "[":
		prevFocus := m.ovFocusKey()
		m.ovCfg.Columns = m.ovCfg.Columns.prev()
		m.ovCfg.Preset = PresetCustom
		m.restoreOverviewFocus(prevFocus)
		return m.withOverviewSave()
	case "]":
		prevFocus := m.ovFocusKey()
		m.ovCfg.Columns = m.ovCfg.Columns.next()
		m.ovCfg.Preset = PresetCustom
		m.restoreOverviewFocus(prevFocus)
		return m.withOverviewSave()
	case "v":
		m.cycleOverviewPreset()
		return m.withOverviewSave()
	case "c":
		m.ovCustomize = true
		m.ovCustSec = ovSecCards
		m.ovCustIdx = 0
		m.clampCustomizeCursor()
	case "r":
		m.resetOverviewConfig()
		return m.withOverviewSave()
	}
	return m, nil
}

// editSwapCard swaps the focused visible card with its neighbour at
// (row+dRow, col+dCol) in the current Overview grid, preserving hidden cards
// and following focus onto the moved card.
func (m *Model) editSwapCard(dRow, dCol int) bool {
	vis := m.overviewCards()
	if len(vis) < 2 || m.ovFocus < 0 || m.ovFocus >= len(vis) {
		return false
	}
	rows := m.overviewRows(len(vis))
	r, c := 0, 0
	for ri, row := range rows {
		for ci, idx := range row {
			if idx == m.ovFocus {
				r, c = ri, ci
			}
		}
	}
	nr, nc := r+dRow, c+dCol
	if dRow != 0 {
		if nr < 0 || nr >= len(rows) {
			return false
		}
		nc = min(c, len(rows[nr])-1)
	}
	if dCol != 0 {
		if nc < 0 || nc >= len(rows[r]) {
			return false
		}
	}
	target := rows[nr][nc]
	if target == m.ovFocus {
		return false
	}
	keyA := vis[m.ovFocus].key
	keyB := vis[target].key
	entries := m.allOverviewCards()
	order := make([]string, len(entries))
	posA, posB := -1, -1
	for i, e := range entries {
		order[i] = e.card.key
		switch e.card.key {
		case keyA:
			posA = i
		case keyB:
			posB = i
		}
	}
	if posA < 0 || posB < 0 {
		return false
	}
	order[posA], order[posB] = order[posB], order[posA]
	m.ovCfg.CardOrder = order
	m.ovCfg.Preset = PresetCustom
	m.restoreOverviewFocus(keyA)
	return true
}

func (m *Model) editHideFocusedCard() bool {
	vis := m.overviewCards()
	if len(vis) == 0 || m.ovFocus < 0 || m.ovFocus >= len(vis) {
		return false
	}
	m.ovCfg.SetCardVisible(vis[m.ovFocus].key, false)
	m.ovCfg.Preset = PresetCustom
	m.clampOverviewFocus()
	m.revealOverviewFocus()
	return true
}

func (m *Model) syncTopProcsState() {
	if m.ovCfg.TopProcs <= 0 {
		m.ovCfg.TopProcs = 0
		m.hideTopProcs = true
	} else {
		m.hideTopProcs = false
		m.ovPrevTopProcs = m.ovCfg.TopProcs
	}
	m.syncVisibility()
}

func (m *Model) resetOverviewConfig() {
	prevFocus := m.ovFocusKey()
	m.ovCfg = DefaultOverviewConfig(m.baseInterval())
	m.ovLastPreset = PresetFull
	m.hideTopProcs = false
	m.ovPrevTopProcs = defaultOverviewTopProcs
	m.applyInterval()
	m.syncVisibility()
	m.restoreOverviewFocus(prevFocus)
	m.clampCustomizeCursor()
	m.setStatus("overview customizations reset")
}

func (m Model) baseInterval() time.Duration {
	if m.opts.Interval > 0 {
		return m.opts.Interval
	}
	return time.Second
}

func (m Model) currentInterval() time.Duration {
	if m.ovCfg.Interval > 0 {
		return m.ovCfg.Interval
	}
	return m.baseInterval()
}

func (m Model) applyInterval() {
	if m.opts.SetInterval != nil {
		m.opts.SetInterval(m.currentInterval())
	}
}

// renderCustomizeOverlay composites the live-preview Customize modal over the
// rendered Overview body so changes apply visibly behind and beside the panel.
func (m Model) renderCustomizeOverlay(overviewBody string) string {
	h := m.bodyHeight()
	bg := strings.Split(overviewBody, "\n")
	for len(bg) < h {
		bg = append(bg, spaces(m.width))
	}
	if len(bg) > h {
		bg = bg[:h]
	}

	panelW := min(max(m.width-4, 54), 60, m.width)
	innerW := max(panelW-2, 10)

	items := m.customizeSectionRows(innerW)
	hint := "tab/h/l section · space/enter change · r reset"
	if m.ovCustSec == ovSecCards {
		hint = "tab/h/l section · space toggle · K/J move · r reset"
	}

	// Build tab strip matching mcmon's main header tab styling.
	var tabs []string
	for i, name := range ovSectionNames {
		if i == m.ovCustSec {
			tabs = append(tabs, m.pal.tabSel.Render("["+name+"]"))
		} else {
			tabs = append(tabs, m.pal.tab.Render(name))
		}
	}
	tabLine := " " + strings.Join(tabs, "  ")

	// Ideal content: tabLine + blank + items + blank + hint.
	idealInnerH := len(items) + 4
	maxPanelH := max(h-2, 3)
	if h < 16 {
		maxPanelH = h
	}
	panelH := min(idealInnerH+2, maxPanelH)
	innerH := max(panelH-2, 1)

	var content []string
	content = append(content, tabLine)
	withSpacer := innerH >= 6
	fixed := 2 // tabLine + hint
	if withSpacer {
		content = append(content, "")
		fixed += 2
	}
	listH := min(max(innerH-fixed, 1), len(items))

	// Window the item list around the active cursor when the terminal is short.
	sel := min(max(m.ovCustIdx, 0), max(len(items)-1, 0))
	start := 0
	if sel >= listH {
		start = sel - listH + 1
	}
	if start+listH > len(items) {
		start = max(len(items)-listH, 0)
	}
	for i := start; i < start+listH && i < len(items); i++ {
		content = append(content, items[i])
	}
	if withSpacer && len(content) < innerH-1 {
		content = append(content, "")
	}
	if len(content) < innerH {
		content = append(content, " "+m.pal.dim.Render(Truncate(hint, innerW-1)))
	}

	panel := m.pane("Customize Overview · esc/c/q close", content, panelW, panelH, true)
	padLeft := max((m.width-panelW)/2, 0)
	padTop := max((h-panelH)/2, 0)
	return compositeOverlay(bg, panel, m.width, h, padLeft, padTop)
}

func (m Model) customizeSectionRows(innerW int) []string {
	switch m.ovCustSec {
	case ovSecCards:
		entries := m.allOverviewCards()
		if len(entries) == 0 {
			return []string{"  " + m.pal.dim.Render("(no detected cards)")}
		}
		rows := make([]string, 0, len(entries))
		for i, e := range entries {
			selected := i == m.ovCustIdx
			check := "[ ]"
			checkStyle := m.pal.dim
			if e.visible {
				check = "[x]"
				checkStyle = m.pal.green
			}
			labelW := max(innerW-7, 4)
			name := Truncate(e.card.title, labelW)
			if selected {
				line := fmt.Sprintf("> %s %s", check, name)
				rows = append(rows, m.pal.sel.Render(PadRight(line, innerW)))
				continue
			}
			nameText := name
			if !e.visible {
				nameText = m.pal.dim.Render(name)
			}
			rows = append(rows, "  "+checkStyle.Render(check)+" "+nameText)
		}
		return rows

	case ovSecMetrics:
		type metricRow struct {
			label string
			val   string
			on    bool
			enum  bool
		}
		topLabel := fmt.Sprintf("%d", m.overviewTopProcsLimit())
		if m.overviewTopProcsLimit() == 0 {
			topLabel = "0 (Off)"
		}
		defs := []metricRow{
			{"Sparklines (spark, vram hist)", onOff(m.ovCfg.ShowSpark), m.ovCfg.ShowSpark, false},
			{"Top processes rows", topLabel, m.overviewTopProcsLimit() > 0, true},
			{"Static metadata (caches, tuning, sys)", onOff(m.ovCfg.ShowMeta), m.ovCfg.ShowMeta, false},
			{"CPU per-core", m.ovCfg.PerCore.String(), m.ovCfg.PerCore != PerCoreOff, true},
			{"CPU kernel %", onOff(m.ovCfg.ShowKernel), m.ovCfg.ShowKernel, false},
			{"Memory page states (mod/stby/dirty)", onOff(m.ovCfg.ShowMemState), m.ovCfg.ShowMemState, false},
			{"Memory swap / zram", onOff(m.ovCfg.ShowSwapZram), m.ovCfg.ShowSwapZram, false},
			{"GPU sensors", onOff(m.ovCfg.ShowGPUSens), m.ovCfg.ShowGPUSens, false},
			{"GPU extra (enc/dec, mem clk, gtt)", onOff(m.ovCfg.ShowGPUExtra), m.ovCfg.ShowGPUExtra, false},
		}
		rows := make([]string, 0, len(defs))
		for i, d := range defs {
			rows = append(rows, m.formatCustomizeKVRow(d.label, d.val, d.on, d.enum, i == m.ovCustIdx, innerW))
		}
		return rows

	default:
		colVal := m.ovCfg.Columns.String()
		if m.ovCfg.Columns == ColumnsAuto {
			colVal = fmt.Sprintf("Auto (%d)", m.overviewColumns())
		}
		defs := []struct {
			label string
			val   string
		}{
			{"Layout preset", m.ovCfg.Preset.String()},
			{"Grid columns", colVal},
			{"Refresh interval", m.currentInterval().String()},
		}
		rows := make([]string, 0, len(defs))
		for i, d := range defs {
			rows = append(rows, m.formatCustomizeKVRow(d.label, d.val, true, true, i == m.ovCustIdx, innerW))
		}
		return rows
	}
}

func (m Model) formatCustomizeKVRow(label, val string, on, enum, selected bool, innerW int) string {
	badge := "[" + val + "]"
	badgeW := displayWidth(badge)
	labelW := max(innerW-badgeW-4, 4)
	trimmed := Truncate(label, labelW)
	gap := max(innerW-2-displayWidth(trimmed)-badgeW-1, 1)
	if selected {
		line := "> " + trimmed + spaces(gap) + badge + " "
		return m.pal.sel.Render(PadRight(line, innerW))
	}
	valStyle := m.pal.dim
	if on {
		if enum {
			valStyle = m.pal.cyan
		} else {
			valStyle = m.pal.green
		}
	}
	return "  " + trimmed + spaces(gap) + valStyle.Render(badge) + " "
}

func onOff(b bool) string {
	if b {
		return "On"
	}
	return "Off"
}

// compositeOverlay stamps panel onto bg at (padLeft, padTop), preserving exact
// terminal cell width and ANSI state on both sides of the overlay.
func compositeOverlay(bg, panel []string, width, height, padLeft, padTop int) string {
	out := make([]string, height)
	panelW := 0
	if len(panel) > 0 {
		panelW = displayWidth(panel[0])
	}
	rightStart := padLeft + panelW
	wantRight := max(width-rightStart, 0)

	for y := range height {
		bgLine := ""
		if y < len(bg) {
			bgLine = bg[y]
		}
		if y < padTop || y >= padTop+len(panel) {
			out[y] = padANSI(bgLine, width)
			continue
		}
		left := ""
		if padLeft > 0 {
			left = ansi.Cut(bgLine, 0, padLeft)
			if lw := displayWidth(left); lw < padLeft {
				left += spaces(padLeft - lw)
			}
		}
		right := ""
		if wantRight > 0 {
			right = ansi.Cut(bgLine, rightStart, width)
			if rw := displayWidth(right); rw < wantRight {
				right += spaces(wantRight - rw)
			}
		}
		out[y] = left + panel[y-padTop] + right
	}
	return strings.Join(out, "\n")
}
