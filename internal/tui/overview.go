package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

// The Performance tab has two modes: the Detail/List view (device list plus
// inspector) and the Overview, which shows every live system card at once.
// Overview reuses the same model state and rings as the detail view, so both
// modes read one collected snapshot and advance on the same tick.

// ovCard identifies one card of the Overview grid.
type ovCard struct {
	kind  string // cpu|mem|gpu
	key   string // devices() key: cpu, mem, gpu:<pci>
	id    string // GPU PCI address ("" for cpu/mem)
	title string
}

// ovProcsSet holds the pre-ranked top-process tails shared between the
// height-budget search and the single card render pass.
type ovProcsSet struct {
	cpu []ovProc
	mem []ovProc
	gpu map[string][]ovProc
}

// overviewOn reports whether the Overview replacement for the device list is
// showing. It is only meaningful on the Performance tab.
func (m Model) overviewOn() bool {
	return m.tab == tabPerformance && m.overview
}

// toggleOverview flips the Performance tab between the device list and the
// Overview, moving the card focus onto the selected device when possible.
func (m Model) toggleOverview() Model {
	m.overview = !m.overview
	if m.overview {
		cards := m.overviewCards()
		key := m.selKey()
		m.ovFocus = 0
		for i, c := range cards {
			if c.key == key {
				m.ovFocus = i
				break
			}
		}
		m.clampOverviewFocus()
		m.revealOverviewFocus()
	}
	m.syncVisibility()
	return m
}

// overviewCards lists the cards in display order: CPU, memory, then one card
// per detected GPU (mixed vendors stay separate, never merged).
func (m Model) overviewCards() []ovCard {
	cpuTitle := "CPU"
	if m.cpu.Name != "" {
		cpuTitle = "CPU  " + m.cpu.Name
	}
	out := []ovCard{{kind: "cpu", key: "cpu", title: cpuTitle}}
	if m.mem.Total > 0 {
		out = append(out, ovCard{kind: "mem", key: "mem", title: "Memory"})
	}
	for i, g := range m.gpus {
		title := fmt.Sprintf("GPU %d", i)
		if name := gpuDisplayName(g.Static); name != "" {
			title = fmt.Sprintf("GPU %d: %s", i, name)
		}
		out = append(out, ovCard{kind: "gpu", key: "gpu:" + g.Static.ID, id: g.Static.ID, title: title})
	}
	return out
}

// clampOverviewFocus keeps the card cursor inside the current card set (GPUs
// can be rediscovered at runtime).
func (m *Model) clampOverviewFocus() {
	n := len(m.overviewCards())
	if n == 0 {
		m.ovFocus = 0
		return
	}
	if m.ovFocus < 0 {
		m.ovFocus = 0
	}
	if m.ovFocus >= n {
		m.ovFocus = n - 1
	}
}

// overviewRows groups card indexes into display rows. Narrow/portrait
// terminals get one card per row (CPU → Memory → GPU 0 → …); wide landscape
// terminals pair them two per row, with an odd final card keeping a full-width
// row so the grid never leaves a ragged half cell.
func (m Model) overviewRows(n int) [][]int {
	if n <= 0 {
		return nil
	}
	if m.stackedLayout() {
		rows := make([][]int, 0, n)
		for i := range n {
			rows = append(rows, []int{i})
		}
		return rows
	}
	var rows [][]int
	for i := 0; i < n; i += 2 {
		if i+1 < n {
			rows = append(rows, []int{i, i + 1})
			continue
		}
		rows = append(rows, []int{i})
	}
	return rows
}

// overviewWidths returns the card width of each index in a row. Two-card rows
// split the terminal width (one cell of gutter between them); single-card rows
// use the whole width.
func (m Model) overviewWidths(row []int) []int {
	widths := make([]int, len(row))
	if len(row) == 1 {
		widths[0] = m.width
		return widths
	}
	left := m.width / 2
	widths[0] = left
	widths[1] = m.width - left - 1
	return widths
}

func (m Model) overviewHeight() int {
	return max(m.bodyHeight(), 3)
}

func (m Model) overviewScrollInfo() string {
	lines, _ := m.overviewFrame()
	h := m.overviewHeight()
	if len(lines) <= h {
		return ""
	}
	scroll := min(max(m.ovScroll, 0), len(lines)-h)
	end := min(scroll+h, len(lines))
	return fmt.Sprintf("lines %d–%d/%d", scroll+1, end, len(lines))
}

// overviewFrame draws every card and returns the full frame plus the
// [start,end) line range of each card. The caller scrolls this frame to the
// viewport.
//
// Cards are built from a fixed head plus optional tails, all driven by a
// per-row content budget. The binary search computes exact card heights without
// formatting strings or borders so the card grid is rendered once at the final
// budget and stretch height.
func (m *Model) overviewFrame() (lines []string, bounds [][2]int) {
	height := m.overviewHeight()
	procKey := m.procGen
	if m.hideTopProcs {
		procKey = 0
	}
	if m.cache != nil && m.cache.ovFrameLines != nil &&
		m.cache.ovFrameGen == m.dataGen &&
		m.cache.ovFrameProc == procKey &&
		m.cache.ovFrameW == m.width &&
		m.cache.ovFrameH == height &&
		m.cache.ovFrameFocus == m.ovFocus &&
		m.cache.ovFrameNoProc == m.hideTopProcs {
		return m.cache.ovFrameLines, m.cache.ovFrameBounds
	}

	cards := m.overviewCards()
	rows := m.overviewRows(len(cards))
	procs := m.prepareOverviewProcs()

	const minBudget = 6
	totalH, rowH := m.overviewFrameHeights(cards, rows, minBudget, procs)
	chosen := minBudget
	var minRow []int
	if totalH <= height {
		lo, hi := minBudget, height
		for lo < hi {
			mid := (lo + hi + 1) / 2
			th, rh := m.overviewFrameHeights(cards, rows, mid, procs)
			if th <= height {
				lo, chosen, totalH, rowH = mid, mid, th, rh
				continue
			}
			hi = mid - 1
		}
		// Stretch: distribute spare viewport rows evenly across card rows so
		// the grid ends cleanly at the footer instead of leaving blank lines.
		if slack := height - totalH; slack > 0 && len(rowH) > 0 {
			minRow = make([]int, len(rowH))
			per, rem := slack/len(rowH), slack%len(rowH)
			for i := range minRow {
				minRow[i] = rowH[i] + per
				if i < rem {
					minRow[i]++
				}
			}
		}
	}

	lines, bounds, _ = m.buildOverviewFrameWithProcs(cards, rows, chosen, minRow, procs)
	if m.cache != nil {
		m.cache.ovFrameGen = m.dataGen
		m.cache.ovFrameProc = procKey
		m.cache.ovFrameW = m.width
		m.cache.ovFrameH = height
		m.cache.ovFrameFocus = m.ovFocus
		m.cache.ovFrameNoProc = m.hideTopProcs
		m.cache.ovFrameLines = lines
		m.cache.ovFrameBounds = bounds
	}
	return lines, bounds
}

func (m Model) prepareOverviewProcs() ovProcsSet {
	if m.hideTopProcs {
		return ovProcsSet{}
	}
	p := ovProcsSet{
		cpu: m.cpuProcs(),
		mem: m.memProcs(),
	}
	if len(m.gpus) > 0 {
		p.gpu = make(map[string][]ovProc, len(m.gpus))
		for _, g := range m.gpus {
			p.gpu[g.Static.ID] = m.gpuProcs(g)
		}
	}
	return p
}

// overviewFrameHeights computes total frame height and per-row content heights
// for budget without rendering strings, sparklines, or card borders.
func (m Model) overviewFrameHeights(cards []ovCard, rows [][]int, budget int, procs ovProcsSet) (total int, rowHeights []int) {
	rowHeights = make([]int, len(rows))
	for ri, row := range rows {
		widths := m.overviewWidths(row)
		cardH := 0
		for i, ci := range row {
			if n := m.overviewContentHeight(cards[ci], widths[i]-2, budget, procs); n > cardH {
				cardH = n
			}
		}
		rowHeights[ri] = cardH
		total += cardH + 2
	}
	return total, rowHeights
}

func (m Model) overviewContentHeight(c ovCard, width, maxLines int, procs ovProcsSet) int {
	var n int
	switch c.kind {
	case "cpu":
		n = m.overviewCPUHeight(width, maxLines, len(procs.cpu))
	case "mem":
		n = m.overviewMemHeight(maxLines, len(procs.mem))
	default:
		n = m.overviewGPUHeight(c.id, maxLines, len(procs.gpu[c.id]))
	}
	if maxLines > 0 && n > maxLines {
		return maxLines
	}
	return n
}

// buildOverviewFrameWithProcs lays the cards out with a per-row content budget
// and an optional minimum content height per row (the stretch pass).
func (m Model) buildOverviewFrameWithProcs(cards []ovCard, rows [][]int, budget int, minRow []int, procs ovProcsSet) (out []string, bounds [][2]int, rowHeights []int) {
	bounds = make([][2]int, len(cards))
	rowHeights = make([]int, len(rows))

	for ri, row := range rows {
		widths := m.overviewWidths(row)
		contents := make([][]string, len(row))
		cardH := 0
		for i, ci := range row {
			contents[i] = m.overviewContentWithProcs(cards[ci], widths[i]-2, budget, procs)
			if n := len(contents[i]); n > cardH {
				cardH = n
			}
		}
		if ri < len(minRow) && minRow[ri] > cardH {
			cardH = minRow[ri]
		}
		rowHeights[ri] = cardH
		frames := make([][]string, len(row))
		for i := range row {
			content := contents[i]
			for len(content) < cardH {
				content = append(content, "")
			}
			frames[i] = m.drawCard(cards[row[i]].title, content, widths[i], row[i] == m.ovFocus)
		}
		start := len(out)
		for line := 0; line < cardH+2; line++ {
			if len(frames) == 1 {
				out = append(out, frames[0][line])
				continue
			}
			parts := make([]string, 0, len(frames))
			for i := range frames {
				parts = append(parts, frames[i][line])
			}
			out = append(out, strings.Join(parts, " "))
		}
		for _, ci := range row {
			bounds[ci] = [2]int{start, start + cardH + 2}
		}
	}
	return out, bounds, rowHeights
}

// renderOverview paints the scrollable card view. The viewport follows the
// focused card, so j/k can never leave it off screen.
func (m Model) renderOverview() string {
	lines, _ := m.overviewFrame()
	h := m.overviewHeight()
	scroll := m.ovScroll
	if maxScroll := len(lines) - h; scroll > maxScroll {
		scroll = maxScroll
	}
	if scroll < 0 {
		scroll = 0
	}
	end := min(scroll+h, len(lines))
	return clampLines(lines[scroll:end], m.width, h)
}

// scrollOverview moves the viewport by delta lines (mouse wheel), clamped to
// the frame. It does not move the card focus.
func (m *Model) scrollOverview(delta int) {
	lines, _ := m.overviewFrame()
	maxScroll := max(len(lines)-m.overviewHeight(), 0)
	m.ovScroll = min(max(m.ovScroll+delta, 0), maxScroll)
}

// revealOverviewFocus scrolls the viewport the minimum amount that puts the
// focused card fully on screen.
func (m *Model) revealOverviewFocus() {
	lines, bounds := m.overviewFrame()
	if m.ovFocus < 0 || m.ovFocus >= len(bounds) {
		m.ovScroll = 0
		return
	}
	h := m.overviewHeight()
	b := bounds[m.ovFocus]
	if b[0] < m.ovScroll {
		m.ovScroll = b[0]
	}
	if b[1] > m.ovScroll+h {
		m.ovScroll = b[1] - h
	}
	maxScroll := max(len(lines)-h, 0)
	m.ovScroll = min(max(m.ovScroll, 0), maxScroll)
}

// overviewMove walks the card grid by whole rows (dRow) and columns (dCol).
// The column step is a no-op in the one-per-row stacked layout, so h/l stay
// harmless there.
func (m *Model) overviewMove(dRow, dCol int) {
	rows := m.overviewRows(len(m.overviewCards()))
	if len(rows) == 0 {
		return
	}
	r, c := 0, 0
	for ri, row := range rows {
		for ci, idx := range row {
			if idx == m.ovFocus {
				r, c = ri, ci
			}
		}
	}
	nr := max(r+dRow, 0)
	if nr >= len(rows) {
		nr = len(rows) - 1
	}
	nc := max(c+dCol, 0)
	if nc >= len(rows[nr]) {
		nc = len(rows[nr]) - 1
	}
	m.ovFocus = rows[nr][nc]
	m.revealOverviewFocus()
}

// overviewSelectDetail leaves the Overview and points the device cursor at the
// focused card's device, so Enter on a card lands on that device's inspector.
func (m Model) overviewSelectDetail() (tea.Model, tea.Cmd) {
	cards := m.overviewCards()
	if m.ovFocus >= 0 && m.ovFocus < len(cards) {
		m.setSelKey(cards[m.ovFocus].key)
		m.ensureDevVisible()
	}
	m.overview = false
	m.syncVisibility()
	return m, nil
}

// ovLabelW is the grey label column of a compact card row. Labels longer than
// the column (none today) keep their own width instead of being truncated.
const ovLabelW = 9

// ovLine renders a grey label and an already-composed value.
func (m Model) ovLine(label, value string) string {
	if w := displayWidth(label); w < ovLabelW {
		label += spaces(ovLabelW - w)
	}
	return m.pal.label.Render(label) + " " + value
}

// ovValueWidth is the cell budget left beside the label column and its space.
func ovValueWidth(width int) int {
	return max(width-ovLabelW-1, 4)
}

// socketCount renders the CPU package count with a singular form.
func socketCount(n int) string {
	if n == 1 {
		return "1 socket"
	}
	return fmt.Sprintf("%d sockets", n)
}

// meter renders a horizontal progress bar of exactly width cells. The fill
// follows the load thresholds (green/yellow/red), the remainder stays muted;
// an idle meter is entirely grey.
func (m Model) meter(pct float64, width int) string {
	if width <= 0 {
		return ""
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	fill := min(int(pct/100*float64(width)+0.5), width)
	return m.pal.loadStyle(pct).Render(strings.Repeat("█", fill)) +
		m.pal.dim.Render(strings.Repeat("░", width-fill))
}

// ovProc is one row of a card's compact process tail.
type ovProc struct {
	pid   uint32
	value string
	name  string
}

// ovProcName resolves a PID to its display name ("" when the process table has
// no such entry).
func (m Model) ovProcName(pid uint32) string {
	if p, ok := m.table.Procs[pid]; ok {
		return DisplayName(p)
	}
	return ""
}

// ovProcCandidates is how many process rows a card may consider; the section
// itself shows as many as fit.
const ovProcCandidates = 12

// cpuProcs is the top-process tail of the CPU card, ranked by CPU share.
func (m Model) cpuProcs() []ovProc {
	if m.hideTopProcs {
		return nil
	}
	list := topUsageProcsN(m.table, true, ovProcCandidates)
	out := make([]ovProc, 0, len(list))
	for _, p := range list {
		out = append(out, ovProc{pid: p.pid, value: FormatPct(p.cpu) + "%", name: m.ovProcName(p.pid)})
	}
	return out
}

// memProcs is the top-process tail of the memory card, ranked by resident size.
func (m Model) memProcs() []ovProc {
	if m.hideTopProcs {
		return nil
	}
	list := topUsageProcsN(m.table, false, ovProcCandidates)
	out := make([]ovProc, 0, len(list))
	for _, p := range list {
		out = append(out, ovProc{pid: p.pid, value: FormatBytes(p.mem), name: m.ovProcName(p.pid)})
	}
	return out
}

// gpuProcs is the top-process tail of a GPU card, ranked by GPU share. Clients
// that merely hold a DRM fd at 0 % are left out: the compact row only carries
// the percentage, so a wall of zeros would push real work off the card.
func (m Model) gpuProcs(g models.GPUSnapshot) []ovProc {
	if m.hideTopProcs {
		return nil
	}
	list := gpuProcList(g)
	out := make([]ovProc, 0, len(list))
	for _, p := range list {
		if p.pct <= 0 {
			continue
		}
		out = append(out, ovProc{pid: p.pid, value: FormatPct(p.pct) + "%", name: m.ovProcName(p.pid)})
	}
	return out
}

func ovProcSectionLen(n, room int) int {
	if n == 0 || room < 2 {
		return 0
	}
	return 1 + min(room-1, n, 12)
}

// ovProcSection renders the compact top-process table (heading plus as many
// rows as fit). It is omitted whole when there is no room for a heading and a
// row.
func (m Model) ovProcSection(procs []ovProc, width, room int) []string {
	if len(procs) == 0 || room < 2 {
		return nil
	}
	rows := min(room-1, len(procs), 12)
	nameW := max(width-20, 4)
	out := make([]string, 0, rows+1)
	out = append(out, m.pal.heading.Render("top processes"))
	for _, p := range procs[:rows] {
		out = append(out, fmt.Sprintf("%7d  %s  %s",
			p.pid, PadLeft(p.value, 9), Truncate(p.name, nameW)))
	}
	return out
}

// overviewContent builds the inside of one card, limited to maxLines.
func (m Model) overviewContent(c ovCard, width, maxLines int) []string {
	var lines []string
	switch c.kind {
	case "cpu":
		lines = m.overviewCPUWithProcs(width, maxLines, m.cpuProcs())
	case "mem":
		lines = m.overviewMemWithProcs(width, maxLines, m.memProcs())
	default:
		lines = m.overviewGPU(c.id, width, maxLines)
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return lines
}

func (m Model) overviewContentWithProcs(c ovCard, width, maxLines int, procs ovProcsSet) []string {
	var lines []string
	switch c.kind {
	case "cpu":
		lines = m.overviewCPUWithProcs(width, maxLines, procs.cpu)
	case "mem":
		lines = m.overviewMemWithProcs(width, maxLines, procs.mem)
	default:
		lines = m.overviewGPUWithProcs(c.id, width, maxLines, procs.gpu[c.id])
	}
	if maxLines > 0 && len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	return lines
}

func (m Model) overviewCPUHeight(width, maxLines, procCount int) int {
	c := m.cpu
	used := 4
	used += ovCoreGridLen(c, width, ovRoom(maxLines, used))
	if rem := ovRoom(maxLines, used); rem > 0 {
		used += min(cpuExtrasCount(c), rem)
	}
	used += ovProcSectionLen(procCount, ovRoom(maxLines, used))
	return used
}

// overviewCPU renders the CPU card: utilisation with a live meter and
// sparkline, the frequency/load/temperature summary, then — as the row budget
// grows — the per-thread meter grid, the cache/tuning facts and a compact
// top-process list.
func (m Model) overviewCPUWithProcs(width, maxLines int, procs []ovProc) []string {
	c := m.cpu
	valueW := ovValueWidth(width)
	pct := m.pal.pctStyle(c.UtilizationPct).Render(PadLeft(FormatPct(c.UtilizationPct)+" %", 7))
	var lines []string
	if barW := valueW - 9; barW >= 4 {
		lines = append(lines, m.ovLine("util", pct+"  "+m.meter(c.UtilizationPct, barW)))
	} else {
		lines = append(lines, m.ovLine("util", pct))
	}
	lines = append(lines, m.ovLine("spark", m.pal.spark(m.ringValues("cpu"), valueW, 100, "cpu")))

	freq := OptPct(c.FreqMHz) + " MHz"
	if c.FreqMHz.OK && c.FreqSource != "" {
		freq += " (" + c.FreqSource + ")"
	}
	load := fmt.Sprintf("%s %s %s", OptPct(c.LoadAvg[0]), OptPct(c.LoadAvg[1]), OptPct(c.LoadAvg[2]))
	lines = append(lines, m.ovLine("freq", truncateWidth(freq+" · load "+load, valueW)))

	cores := fmt.Sprintf("%s · %d threads", socketCount(c.Sockets), c.LogicalCPUs)
	if c.Processes > 0 {
		cores = fmt.Sprintf("%s · %d threads · %d procs", socketCount(c.Sockets), c.LogicalCPUs, c.Processes)
	}
	if c.TempC.OK {
		temp := withUnit(c.TempC, "°C")
		rest := valueW - displayWidth(temp) - 3
		line := m.pal.tempStyle(c.TempC.V).Render(temp)
		if rest >= 8 {
			line += m.pal.dim.Render(" · ") + truncateWidth(cores, rest)
		}
		lines = append(lines, m.ovLine("temp", line))
	} else {
		lines = append(lines, m.ovLine("cores", truncateWidth(cores, valueW)))
	}

	// The per-thread grid gets the room first: every core is the primary
	// content of a CPU card, so the facts and process tails take what is left.
	lines = append(lines, m.ovCoreGrid(c, width, ovRoom(maxLines, len(lines)))...)
	if ovRoom(maxLines, len(lines)) > 0 {
		for _, e := range m.cpuExtras(c, width) {
			if ovRoom(maxLines, len(lines)) <= 0 {
				break
			}
			lines = append(lines, e)
		}
	}
	lines = append(lines, m.ovProcSection(procs, width, ovRoom(maxLines, len(lines)))...)
	return lines
}

// ovRoom is the number of content lines still available; a non-positive
// maxLines means the caller set no limit.
func ovRoom(maxLines, used int) int {
	if maxLines <= 0 {
		return 1 << 20
	}
	return maxLines - used
}

func cpuExtrasCount(c models.CPUSnapshot) int {
	n := 2 // kernel + caches
	if c.Governor.OK || c.ScalingDriver.OK || c.EPP.OK {
		n++
	}
	if c.BaseFreqMHz.OK || c.Virtualization.OK || c.UptimeSeconds > 0 {
		n++
	}
	return n
}

// cpuExtras is the CPU card's facts tail, most useful first.
func (m Model) cpuExtras(c models.CPUSnapshot, width int) []string {
	valueW := ovValueWidth(width)
	line := m.ovLine("kernel", m.pal.pctStyle(c.KernelPct).Render(FormatPct(c.KernelPct)+" %"))
	if c.PowerW.OK {
		line += m.pal.dim.Render(" · power " + withUnit(c.PowerW, "W"))
	}
	out := []string{truncateWidth(line, width)}
	out = append(out, m.ovLine("caches", truncateWidth(fmt.Sprintf("L1 %s · L2 %s · L3 %s",
		OptBytes(c.L1Bytes), OptBytes(c.L2Bytes), OptBytes(c.L3Bytes)), valueW)))
	var tuning []string
	if c.Governor.OK {
		tuning = append(tuning, "governor "+c.Governor.V)
	}
	if c.ScalingDriver.OK {
		tuning = append(tuning, "driver "+c.ScalingDriver.V)
	}
	if c.EPP.OK {
		tuning = append(tuning, "epp "+c.EPP.V)
	}
	if len(tuning) > 0 {
		out = append(out, m.ovLine("tuning", truncateWidth(strings.Join(tuning, " · "), valueW)))
	}
	var misc []string
	if c.BaseFreqMHz.OK {
		misc = append(misc, "base "+OptPct(c.BaseFreqMHz)+" MHz")
	}
	if c.Virtualization.OK {
		misc = append(misc, c.Virtualization.V)
	}
	if c.UptimeSeconds > 0 {
		misc = append(misc, "up "+formatUptime(c.UptimeSeconds))
	}
	if len(misc) > 0 {
		out = append(out, m.ovLine("system", truncateWidth(strings.Join(misc, " · "), valueW)))
	}
	return out
}

type coreGridLayout struct {
	cols      int
	cellW     int
	barW      int
	separator int
	rows      int
}

func ovCoreGridLayout(c models.CPUSnapshot, width, room int) coreGridLayout {
	const (
		nameW = 6
		pctW  = 6
		tempW = 6
		gap   = 1
	)
	if len(c.PerThreadPct) == 0 || room < 2 {
		return coreGridLayout{}
	}
	hasTemps := (len(c.PerThreadTempC) == len(c.PerThreadPct) && len(c.PerThreadTempC) > 0) || c.TempC.OK
	fixed := nameW + gap + pctW
	if hasTemps {
		fixed += gap + tempW
	}
	// Columns: one on narrow cards, three on wide ones so a 32-thread machine
	// still fits every core in a tall but short card.
	cols := 2
	switch {
	case width < 40:
		cols = 1
	case width >= 84:
		cols = 3
	}
	cellW := (width - (cols - 1)) / cols // one cell of gutter between columns
	barW := cellW - fixed
	if barW < 5 && cols == 2 {
		cols = 1
		cellW = width
		barW = cellW - fixed
	}
	if barW < 5 {
		return coreGridLayout{}
	}
	total := (len(c.PerThreadPct) + cols - 1) / cols
	separator := 1
	if room < total+2 {
		separator = 0 // drop the blank line before giving up rows
	}
	rows := min(room-separator-1, total)
	if rows < 1 {
		return coreGridLayout{}
	}
	return coreGridLayout{cols: cols, cellW: cellW, barW: barW, separator: separator, rows: rows}
}

func ovCoreGridLen(c models.CPUSnapshot, width, room int) int {
	lay := ovCoreGridLayout(c, width, room)
	if lay.rows < 1 {
		return 0
	}
	return lay.separator + 1 + lay.rows
}

// ovCoreGrid renders every logical CPU as name, meter, utilisation and — when
// the platform reports it — temperature, btop-style, in two columns (one on
// narrow cards). room is the number of content lines available including the
// heading; only when the card is too short for all cores are the rest elided,
// and the heading then says how many are shown.
func (m Model) ovCoreGrid(c models.CPUSnapshot, width, room int) []string {
	const (
		nameW = 6
		pctW  = 6
		tempW = 6
	)
	lay := ovCoreGridLayout(c, width, room)
	if lay.rows < 1 {
		return nil
	}
	temps, tempNote := m.coreTemps(c)
	heading := "per-core" + tempNote
	if shown := lay.rows * lay.cols; shown < len(c.PerThreadPct) {
		heading = fmt.Sprintf("per-core%s (first %d of %d)", tempNote, shown, len(c.PerThreadPct))
	}
	blankCell := spaces(lay.cellW)
	cell := func(i int) string {
		if i >= len(c.PerThreadPct) {
			return blankCell
		}
		value := m.pal.pctStyle(c.PerThreadPct[i]).Render(PadLeft(FormatPct(c.PerThreadPct[i])+"%", pctW))
		s := PadRight(fmt.Sprintf("cpu%d", i), nameW) + m.meter(c.PerThreadPct[i], lay.barW) + " " + value
		if temps != nil {
			temp := ""
			if i < len(temps) && temps[i].OK {
				temp = m.pal.tempStyle(temps[i].V).Render(fmt.Sprintf("%.0f°C", temps[i].V))
			}
			s += " " + PadLeft(temp, tempW)
		}
		if w := displayWidth(s); w < lay.cellW {
			s += spaces(lay.cellW - w)
		}
		return s
	}
	out := make([]string, 0, lay.separator+1+lay.rows)
	if lay.separator > 0 {
		out = append(out, "")
	}
	out = append(out, m.pal.heading.Render(heading))
	parts := make([]string, lay.cols)
	for row := range lay.rows {
		for col := range lay.cols {
			parts[col] = cell(row*lay.cols + col)
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out
}

// coreTemps returns the temperature to print on each core row plus a heading
// note naming its source. Real per-core sensors win; otherwise the package
// reading is repeated on every row and labelled, which is what monitors do on
// platforms that only expose a package sensor (AMD k10temp). A nil slice means
// no temperature is available at all.
func (m Model) coreTemps(c models.CPUSnapshot) (temps []models.Opt[float64], note string) {
	if len(c.PerThreadTempC) == len(c.PerThreadPct) && len(c.PerThreadTempC) > 0 {
		return c.PerThreadTempC, ""
	}
	if c.TempC.OK {
		out := make([]models.Opt[float64], len(c.PerThreadPct))
		for i := range out {
			out[i] = c.TempC
		}
		return out, " · package temp"
	}
	return nil, ""
}

func (m Model) overviewMemHeight(maxLines, procCount int) int {
	s := m.mem
	base := 4
	if s.SwapTotal > 0 {
		base = 5
	}
	const memProcsMin = 6
	room := ovRoom(maxLines, base)
	want := min(procCount, memProcsMin)
	procRoom := 0
	if want > 0 {
		procRoom = min(want+1, room)
	}
	extrasRoom := max(room-procRoom, 0)
	used := base + min(memExtrasCount(s), extrasRoom)
	used += ovProcSectionLen(procCount, ovRoom(maxLines, used))
	return used
}

// overviewMem renders the memory card: used/total with a meter and history,
// the cached/buffers/available breakdown and swap, then — as the row budget
// grows — the rest of the meminfo breakdown and a memory top-process list.
func (m Model) overviewMem(width, maxLines int) []string {
	return m.overviewMemWithProcs(width, maxLines, m.memProcs())
}

func (m Model) overviewMemWithProcs(width, maxLines int, procs []ovProc) []string {
	s := m.mem
	valueW := ovValueWidth(width)
	used := pctOf(s.Used, s.Total)
	value := FormatBytes(s.Used) + " / " + FormatBytes(s.Total) + "  " +
		m.pal.pctStyle(used).Render(FormatPct(used)+" %")
	lines := []string{
		m.ovLine("used", truncateWidth(value, valueW)),
		m.meter(used, width),
		m.ovLine("spark", m.pal.spark(m.ringValues("mem"), valueW, 100, "mem")),
		m.ovLine("cache", truncateWidth(fmt.Sprintf("%s · buffers %s · avail %s",
			FormatBytes(s.Cached), FormatBytes(s.Buffers), FormatBytes(s.Available)), valueW)),
	}
	if s.SwapTotal > 0 {
		swap := pctOf(s.SwapUsed, s.SwapTotal)
		value := FormatBytes(s.SwapUsed) + " / " + FormatBytes(s.SwapTotal) + "  " +
			m.pal.pctStyle(swap).Render(FormatPct(swap)+" %")
		lines = append(lines, m.ovLine("swap", truncateWidth(value, valueW)))
	}
	// The process tail comes first: the card always tries to show six rows of
	// memory consumers (heading included) and only spends what is left on the
	// meminfo breakdown. Beyond that the tail grows back to its cap.
	const memProcsMin = 6
	room := ovRoom(maxLines, len(lines))
	want := min(len(procs), memProcsMin)
	procRoom := 0
	if want > 0 {
		procRoom = min(want+1, room)
	}
	extrasRoom := max(room-procRoom, 0)
	if extrasRoom > 0 {
		for i, e := range m.memExtras(s, width) {
			if i >= extrasRoom {
				break
			}
			lines = append(lines, e)
		}
	}
	lines = append(lines, m.ovProcSection(procs, width, ovRoom(maxLines, len(lines)))...)
	return lines
}

func memExtrasCount(s models.MemorySnapshot) int {
	n := 4 // free, modified, standby, dirty
	if s.ZramOrig > 0 || s.ZramCompr > 0 {
		n++
	}
	if s.Zswap > 0 || s.Zswapped > 0 {
		n++
	}
	if s.ARCUsed.OK {
		n++
	}
	if s.HugePagesTotal > 0 {
		n++
	}
	return n
}

// memExtras is the memory card's breakdown tail: the remaining meminfo fields
// (swap/zram/ARC only when the machine actually has them).
func (m Model) memExtras(s models.MemorySnapshot, width int) []string {
	valueW := ovValueWidth(width)
	out := []string{
		m.ovLine("free", FormatBytes(s.Free)),
		m.ovLine("modified", FormatBytes(s.Modified)),
		m.ovLine("standby", FormatBytes(s.Standby)),
		m.ovLine("dirty", FormatBytes(s.Dirty)),
	}
	if s.ZramOrig > 0 || s.ZramCompr > 0 {
		out = append(out, m.ovLine("zram", truncateWidth(fmt.Sprintf("orig %s · compr %s",
			FormatBytes(s.ZramOrig), FormatBytes(s.ZramCompr)), valueW)))
	}
	if s.Zswap > 0 || s.Zswapped > 0 {
		out = append(out, m.ovLine("zswap", truncateWidth(fmt.Sprintf("%s · swapped %s",
			FormatBytes(s.Zswap), FormatBytes(s.Zswapped)), valueW)))
	}
	if s.ARCUsed.OK {
		out = append(out, m.ovLine("arc", FormatBytes(s.ARCUsed.V)))
	}
	if s.HugePagesTotal > 0 {
		out = append(out, m.ovLine("hugepages", fmt.Sprintf("%d free / %d",
			s.HugePagesFree, s.HugePagesTotal)))
	}
	return out
}

func (m Model) overviewGPUHeight(id string, maxLines, procCount int) int {
	for _, g := range m.gpus {
		if g.Static.ID != id {
			continue
		}
		d := g.Dynamic
		used := 2 // util + spark
		if d.VRAMUsed.OK && d.VRAMTotal.OK {
			used += 2
		}
		if hasGPUStats(d) {
			used++
		}
		if rem := ovRoom(maxLines, used); rem > 0 {
			used += min(m.gpuExtrasCount(g), rem)
		}
		used += ovProcSectionLen(procCount, ovRoom(maxLines, used))
		return used
	}
	return 1
}

// overviewGPU renders one GPU card: utilisation with meter and sparkline, VRAM
// used/total with its own meter, a compact inline stats row, then — as the row
// budget grows — the VRAM history, clocks, encode/decode, PCIe details, GTT and
// a GPU top-process list. Sensors the device does not expose are omitted rather
// than printed as dashes.
func (m Model) overviewGPU(id string, width, maxLines int) []string {
	for _, g := range m.gpus {
		if g.Static.ID == id {
			return m.overviewGPUWithProcs(id, width, maxLines, m.gpuProcs(g))
		}
	}
	return []string{m.pal.dim.Render("GPU " + id + " disappeared")}
}

func (m Model) overviewGPUWithProcs(id string, width, maxLines int, procs []ovProc) []string {
	for _, g := range m.gpus {
		if g.Static.ID != id {
			continue
		}
		d := g.Dynamic
		valueW := ovValueWidth(width)
		util := d.UtilizationPct.Or(0)
		pct := m.pal.pctStyle(util).Render(PadLeft(OptPct(d.UtilizationPct)+" %", 7))
		var lines []string
		if barW := valueW - 9; barW >= 4 {
			lines = append(lines, m.ovLine("util", pct+"  "+m.meter(util, barW)))
		} else {
			lines = append(lines, m.ovLine("util", pct))
		}
		lines = append(lines, m.ovLine("spark", m.pal.spark(m.ringValues("gpu:"+id), valueW, 100, "gpu")))
		if d.VRAMUsed.OK && d.VRAMTotal.OK {
			vram := pctOf(d.VRAMUsed.V, d.VRAMTotal.V)
			value := FormatBytes(d.VRAMUsed.V) + " / " + FormatBytes(d.VRAMTotal.V) + "  " +
				m.pal.pctStyle(vram).Render(FormatPct(vram)+" %")
			lines = append(lines,
				m.ovLine("vram", truncateWidth(value, valueW)),
				m.meter(vram, width),
			)
		}
		if stats := m.gpuStats(d); stats != "" {
			lines = append(lines, m.ovLine("sensors", truncateWidth(stats, valueW)))
		}
		if ovRoom(maxLines, len(lines)) > 0 {
			for _, e := range m.gpuExtras(g, width) {
				if ovRoom(maxLines, len(lines)) <= 0 {
					break
				}
				lines = append(lines, e)
			}
		}
		lines = append(lines, m.ovProcSection(procs, width, ovRoom(maxLines, len(lines)))...)
		return lines
	}
	return []string{m.pal.dim.Render("GPU " + id + " disappeared")}
}

func (m Model) gpuExtrasCount(g models.GPUSnapshot) int {
	d := g.Dynamic
	n := 0
	if d.VRAMUsed.OK && d.VRAMTotal.OK && m.ringLen("gpu:"+g.Static.ID+":vram") > 0 {
		n++
	}
	if d.MemClockMHz.OK || d.MaxMemClockMHz.OK {
		n++
	}
	if d.EncoderPct.OK || d.DecoderPct.OK {
		n++
	}
	if d.GTTUsed.OK && d.GTTTotal.OK {
		n += 2
	}
	return n
}

// gpuExtras is the GPU card's detail tail: the VRAM history, memory clock,
// encode/decode load and GTT when the driver exposes it. PCIe link/traffic and
// the driver identity stay in the Detail view — they do not change often enough
// to earn a row on the overview card.
func (m Model) gpuExtras(g models.GPUSnapshot, width int) []string {
	d := g.Dynamic
	valueW := ovValueWidth(width)
	var out []string
	if d.VRAMUsed.OK && d.VRAMTotal.OK {
		if vals := m.ringValues("gpu:" + g.Static.ID + ":vram"); len(vals) > 0 {
			out = append(out, m.ovLine("vram hist", m.pal.spark(vals, valueW, 100, "gpu")))
		}
	}
	if d.MemClockMHz.OK || d.MaxMemClockMHz.OK {
		out = append(out, m.ovLine("mem clock", fmt.Sprintf("%s / %s MHz",
			OptPct(d.MemClockMHz), OptPct(d.MaxMemClockMHz))))
	}
	if d.EncoderPct.OK || d.DecoderPct.OK {
		out = append(out, m.ovLine("enc/dec", OptPct(d.EncoderPct)+" / "+OptPct(d.DecoderPct)+" %"))
	}
	if d.GTTUsed.OK && d.GTTTotal.OK {
		gtt := pctOf(d.GTTUsed.V, d.GTTTotal.V)
		value := FormatBytes(d.GTTUsed.V) + " / " + FormatBytes(d.GTTTotal.V) + "  " +
			m.pal.pctStyle(gtt).Render(FormatPct(gtt)+" %")
		out = append(out, m.ovLine("gtt", truncateWidth(value, valueW)), m.meter(gtt, width))
	}
	return out
}

func hasGPUStats(d models.GPUDynamic) bool {
	return d.TempC.OK || d.PowerW.OK || d.ClockMHz.OK || d.FanPct.OK || d.FanRPM.OK
}

// gpuStats is the compact inline sensor row: temperature, power, clock and fan
// readings that exist on this device, joined by dots. Unsupported fields are
// skipped (an NVIDIA card without a fan or GTT never shows placeholders).
func (m Model) gpuStats(d models.GPUDynamic) string {
	var parts []string
	if d.TempC.OK {
		parts = append(parts, m.pal.tempStyle(d.TempC.V).Render(fmt.Sprintf("%.1f °C", d.TempC.V)))
	}
	if d.PowerW.OK {
		if d.MaxPowerW.OK {
			parts = append(parts, fmt.Sprintf("%.1f/%.1f W", d.PowerW.V, d.MaxPowerW.V))
		} else {
			parts = append(parts, fmt.Sprintf("%.1f W", d.PowerW.V))
		}
	}
	if d.ClockMHz.OK {
		parts = append(parts, fmt.Sprintf("%.0f MHz", d.ClockMHz.V))
	}
	if d.FanPct.OK {
		parts = append(parts, fmt.Sprintf("%.0f %%", d.FanPct.V))
	} else if d.FanRPM.OK {
		parts = append(parts, fmt.Sprintf("%.0f rpm", d.FanRPM.V))
	}
	return strings.Join(parts, " · ")
}

// drawCard frames content in a rounded border of exactly width cells. The
// focused card's border and title are lifted and its title carries a ▸ marker,
// so the focus survives on a monochrome terminal too.
func (m Model) drawCard(title string, content []string, width int, focused bool) []string {
	if width < 10 {
		width = 10
	}
	innerW := width - 2
	b := lipgloss.RoundedBorder()
	border := m.pal.border
	titleStyle := m.pal.dim
	label := ""
	if focused {
		border = m.pal.title
		titleStyle = m.pal.title
		label = "▸ "
	}
	label += title
	label = " " + truncateWidth(label, innerW-4) + " "
	fill := innerW - 1 - displayWidth(label)
	if fill < 0 {
		label = PadRight(truncateWidth(label, innerW-2), innerW-2)
		fill = 0
	}
	top := border.Render(b.TopLeft+b.Top) + titleStyle.Render(label) +
		border.Render(strings.Repeat(b.Top, fill)+b.TopRight)
	bottom := border.Render(b.BottomLeft + strings.Repeat(b.Bottom, innerW) + b.BottomRight)
	left, right := border.Render(b.Left), border.Render(b.Right)
	emptyRow := left + spaces(innerW) + right

	out := make([]string, 0, len(content)+2)
	out = append(out, top)
	for _, line := range content {
		if line == "" {
			out = append(out, emptyRow)
			continue
		}
		out = append(out, left+padANSI(line, innerW)+right)
	}
	return append(out, bottom)
}
