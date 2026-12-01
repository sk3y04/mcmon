// Package tui is the Bubble Tea v2 front-end. It never reads /proc or /sys:
// every value arrives as a collectors.Update on a channel created by main().
package tui

import (
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/example/mcmon/internal/aggregator"
	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
)

// Msg types: one per domain. They wrap collectors.Update so the TUI can show
// warnings next to the data.
type (
	CPUMsg  collectors.Update[models.CPUSnapshot]
	MemMsg  collectors.Update[models.MemorySnapshot]
	DiskMsg collectors.Update[[]models.DiskSnapshot]
	NetMsg  collectors.Update[[]models.NetSnapshot]
	GPUMsg  collectors.Update[[]models.GPUSnapshot]
	ProcMsg collectors.Update[models.ProcessTable]
	SvcMsg  collectors.Update[[]models.Service]
	ZFSMsg  collectors.Update[[]models.ZFSPool]
)

// LogsMsg carries the journal tail of a service (fetched in a Cmd).
type LogsMsg struct {
	Name  string
	Lines []string
	Err   error
}

// ActionMsg reports the result of a signal or unit action.
type ActionMsg struct {
	Verb string
	Name string
	Err  error
}

// Feeds groups the channels created in main().
type Feeds struct {
	CPU  chan collectors.Update[models.CPUSnapshot]
	Mem  chan collectors.Update[models.MemorySnapshot]
	Disk chan collectors.Update[[]models.DiskSnapshot]
	Net  chan collectors.Update[[]models.NetSnapshot]
	GPU  chan collectors.Update[[]models.GPUSnapshot]
	Proc chan collectors.Update[models.ProcessTable]
	Svc  chan collectors.Update[[]models.Service]
	ZFS  chan collectors.Update[[]models.ZFSPool]
}

// Actions are the side effects the TUI may request. They run inside Cmds, never
// in Update/View. Kill receives the starttime captured when the user confirmed
// the action and MUST re-verify it against the live process before signalling
// (PID-reuse guard).
type Actions struct {
	Kill    func(pid uint32, signal string, startTicks uint64) error
	Service func(svc models.Service, action string) error
	Logs    func(svc models.Service) ([]string, error)
}

// Options configures the root model.
type Options struct {
	Feeds    Feeds
	Actions  Actions
	Hostname string
	Interval time.Duration
	// ProcVisible is set to true while the Apps or Processes tab is on screen.
	// The process table is the most expensive domain to sample, so main() uses
	// this to slow it down when nobody is looking at it (Mission Center does the
	// same: the process list refreshes only while its page is visible).
	ProcVisible *atomic.Bool
}

// Tab indexes.
const (
	tabPerformance = iota
	tabApps
	tabProcesses
	tabServices
	tabCount
)

var tabNames = [tabCount]string{"Performance", "Apps", "Processes", "Services"}

// tabState is the per-tab selection/sort state.
type tabState struct {
	selKey   string
	sortCol  int
	reverse  bool
	expanded map[string]bool
	flat     bool // Processes: flat instead of tree
	merged   bool // Processes: merged subtree stats
}

// confirmation is a pending y/n question. ticks records the starttime of every
// PID the action targets, captured at confirmation time: a PID that exited or
// was reused before the user answers must not be signalled.
type confirmation struct {
	question string
	action   string
	name     string
	pid      uint32
	svc      models.Service
	ticks    map[uint32]uint64
}

// Model is the root model.
type Model struct {
	opts   Options
	width  int
	height int
	tab    int
	pal    palette

	cpu    models.CPUSnapshot
	mem    models.MemorySnapshot
	disks  []models.DiskSnapshot
	nets   []models.NetSnapshot
	gpus   []models.GPUSnapshot
	table  models.ProcessTable
	svcs   []models.Service
	zpools []models.ZFSPool
	warns  []warnEntry
	uptime uint64

	// dataGen advances on every data message and layout toggle that changes
	// derived state; devCache/ovFrame* are rebuilt only when it moves, so a
	// keypress or wheel event does not re-derive the whole device list/frame.
	dataGen       uint64
	devGen        uint64
	devCache      []perfDevice
	ovFrameGen    uint64
	ovFrameW      int
	ovFrameH      int
	ovFrameFocus  int
	ovFrameLines  []string
	ovFrameBounds [][2]int

	// Row lists are cached per tab: clampSelection and the render pass need
	// the SAME list within one message, and rebuilding a 1000-row table twice
	// per message is pure waste. The key captures every input besides the
	// data generation (filter, sort, view toggles, expansion state).
	// procGen/svcGen advance ONLY on their own domain's message, so a CPU
	// sample does not invalidate the process rows; the cache is populated by
	// the pointer-receiver Update path and survives into the value-receiver
	// View path as a read-only hit. Tests that inject data directly must bump
	// the matching generation (and expandedVer when they toggle expansion).
	expandedVer   uint64
	procGen       uint64
	svcGen        uint64
	procRowsCache rowsCacheEntry
	appRowsCache  rowsCacheEntry
	svcRowsCache  rowsCacheEntry

	devSel int
	rings  map[string]*Ring

	apps  tabState
	procs tabState
	svc   tabState

	filtering bool
	filter    string
	showHelp  bool
	confirm   *confirmation
	drawer    *drawerState
	status    string

	// Performance list state: collapse virtual/container interfaces and/or
	// hide idle disks and NICs.
	showVirtual bool
	hideIdle    bool
	// expandZFS lists a ZFS pool's member disks beneath its pool row; when
	// false (default) the members collapse into the single selectable pool row.
	expandZFS bool
	// Overview mode shows CPU, memory and every GPU as live cards instead of
	// the device list. ovFocus is the focused card index, ovScroll the
	// viewport offset of the (scrollable) card frame.
	overview bool
	ovFocus  int
	ovScroll int
}

type drawerState struct {
	name  string
	lines []string
	err   error
}

// New builds the root model.
func New(o Options) Model {
	return Model{
		opts:  o,
		pal:   newPalette(),
		rings: map[string]*Ring{},
		apps:  tabState{expanded: map[string]bool{}},
		procs: tabState{expanded: map[string]bool{}},
		svc:   tabState{expanded: map[string]bool{}},
	}
}

// setTab changes the active tab and publishes whether the process table is on
// screen, so main() can slow that collector down while nobody looks at it.
func (m *Model) setTab(tab int) {
	m.tab = tab
	if m.opts.ProcVisible != nil {
		m.opts.ProcVisible.Store(tab == tabApps || tab == tabProcesses)
	}
}

// Init arms one waiter per feed.
func (m Model) Init() tea.Cmd {
	var cmds []tea.Cmd
	if c := m.rearmCPU(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmMem(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmDisk(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmNet(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmGPU(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmProc(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmSvc(); c != nil {
		cmds = append(cmds, c)
	}
	if c := m.rearmZFS(); c != nil {
		cmds = append(cmds, c)
	}
	return tea.Batch(cmds...)
}

// wait returns a Cmd that blocks (in Bubble Tea's own goroutine) until the next
// update arrives, converts it to a tea.Msg, and is re-armed by Update.
func wait[T any, M tea.Msg](ch <-chan collectors.Update[T], conv func(collectors.Update[T]) M) tea.Cmd {
	return func() tea.Msg { return conv(<-ch) }
}

func (m Model) rearmCPU() tea.Cmd {
	if m.opts.Feeds.CPU == nil {
		return nil
	}
	return wait(m.opts.Feeds.CPU, func(u collectors.Update[models.CPUSnapshot]) tea.Msg { return CPUMsg(u) })
}
func (m Model) rearmMem() tea.Cmd {
	if m.opts.Feeds.Mem == nil {
		return nil
	}
	return wait(m.opts.Feeds.Mem, func(u collectors.Update[models.MemorySnapshot]) tea.Msg { return MemMsg(u) })
}
func (m Model) rearmDisk() tea.Cmd {
	if m.opts.Feeds.Disk == nil {
		return nil
	}
	return wait(m.opts.Feeds.Disk, func(u collectors.Update[[]models.DiskSnapshot]) tea.Msg { return DiskMsg(u) })
}
func (m Model) rearmNet() tea.Cmd {
	if m.opts.Feeds.Net == nil {
		return nil
	}
	return wait(m.opts.Feeds.Net, func(u collectors.Update[[]models.NetSnapshot]) tea.Msg { return NetMsg(u) })
}
func (m Model) rearmGPU() tea.Cmd {
	if m.opts.Feeds.GPU == nil {
		return nil
	}
	return wait(m.opts.Feeds.GPU, func(u collectors.Update[[]models.GPUSnapshot]) tea.Msg { return GPUMsg(u) })
}
func (m Model) rearmProc() tea.Cmd {
	if m.opts.Feeds.Proc == nil {
		return nil
	}
	return wait(m.opts.Feeds.Proc, func(u collectors.Update[models.ProcessTable]) tea.Msg { return ProcMsg(u) })
}
func (m Model) rearmSvc() tea.Cmd {
	if m.opts.Feeds.Svc == nil {
		return nil
	}
	return wait(m.opts.Feeds.Svc, func(u collectors.Update[[]models.Service]) tea.Msg { return SvcMsg(u) })
}
func (m Model) rearmZFS() tea.Cmd {
	if m.opts.Feeds.ZFS == nil {
		return nil
	}
	return wait(m.opts.Feeds.ZFS, func(u collectors.Update[[]models.ZFSPool]) tea.Msg { return ZFSMsg(u) })
}

// rowsKey captures every non-data input of a tab's row list.
type rowsKey struct {
	filter      string
	sortCol     int
	reverse     bool
	flat        bool
	merged      bool
	expandedVer uint64
}

// rowsCacheEntry is one tab's cached row list at a data generation and key.
type rowsCacheEntry struct {
	gen  uint64
	key  rowsKey
	rows []row
}

// warnEntry is one collector warning with the sample time it arrived at, so
// the footer can expire it instead of showing stale issues forever.
type warnEntry struct {
	msg string
	at  time.Time
}

// warnTTL is how long a warning stays in the footer.
const warnTTL = 15 * time.Second

func (m *Model) addWarnings(domain string, w []string, at time.Time) {
	for _, s := range w {
		m.warns = append(m.warns, warnEntry{domain + ": " + s, at})
	}
	if len(m.warns) > 6 {
		m.warns = m.warns[len(m.warns)-6:]
	}
}

// noteErr surfaces a hard collector error (including a contained panic) as a
// warning; a monitor must never fail silently.
func (m *Model) noteErr(domain string, err error, at time.Time) {
	if err != nil {
		m.addWarnings(domain, []string{err.Error()}, at)
	}
}

// latestWarn returns the newest unexpired warning for the footer.
func (m Model) latestWarn() string {
	now := time.Now()
	for i := len(m.warns) - 1; i >= 0; i-- {
		if now.Sub(m.warns[i].at) <= warnTTL {
			return m.warns[i].msg
		}
	}
	return ""
}

// Update handles input and data.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		if n := len(m.devices()); m.devSel >= n {
			m.devSel = n - 1
		}
		if m.devSel < 0 {
			m.devSel = 0
		}
		if m.overview {
			// Re-derive the grid for the new orientation: the card rows and
			// widths change with it, so re-anchor the viewport on the focus.
			m.clampOverviewFocus()
			m.revealOverviewFocus()
		}
		return m, nil
	case tea.MouseMsg:
		// The wheel scrolls the Overview cards; the rest of the UI does not
		// take mouse input, and View only asks for mouse reports in Overview.
		if m.overviewOn() {
			switch msg.Mouse().Button {
			case tea.MouseWheelUp:
				m.scrollOverview(-3)
			case tea.MouseWheelDown:
				m.scrollOverview(3)
			}
		}
		return m, nil
	case tea.KeyPressMsg:
		return m.handleKey(msg)
	case CPUMsg:
		m.cpu = msg.Snap
		m.uptime = msg.Snap.UptimeSeconds
		m.dataGen++
		m.addWarnings("cpu", msg.Warnings, msg.At)
		m.noteErr("cpu", msg.Err, msg.At)
		m.pushRings("cpu")
		return m, m.rearmCPU()
	case MemMsg:
		m.mem = msg.Snap
		m.dataGen++
		m.addWarnings("memory", msg.Warnings, msg.At)
		m.noteErr("memory", msg.Err, msg.At)
		m.pushRings("mem")
		return m, m.rearmMem()
	case DiskMsg:
		m.disks = msg.Snap
		m.dataGen++
		m.pushRings("disk", "zfs")
		m.addWarnings("disk", msg.Warnings, msg.At)
		m.noteErr("disk", msg.Err, msg.At)
		return m, m.rearmDisk()
	case NetMsg:
		m.nets = msg.Snap
		m.dataGen++
		m.addWarnings("network", msg.Warnings, msg.At)
		m.noteErr("network", msg.Err, msg.At)
		m.pushRings("net")
		return m, m.rearmNet()
	case GPUMsg:
		m.gpus = msg.Snap
		m.dataGen++
		m.addWarnings("gpu", msg.Warnings, msg.At)
		m.noteErr("gpu", msg.Err, msg.At)
		m.pushRings("gpu")
		m.clampOverviewFocus()
		return m, m.rearmGPU()
	case ProcMsg:
		m.table = msg.Snap
		m.dataGen++
		m.procGen++
		m.addWarnings("process", msg.Warnings, msg.At)
		m.noteErr("process", msg.Err, msg.At)
		m.clampSelection()
		return m, m.rearmProc()
	case SvcMsg:
		m.svcs = msg.Snap
		m.dataGen++
		m.svcGen++
		m.addWarnings("service", msg.Warnings, msg.At)
		m.noteErr("service", msg.Err, msg.At)
		m.clampSelection()
		return m, m.rearmSvc()
	case ZFSMsg:
		m.zpools = msg.Snap
		m.dataGen++
		m.addWarnings("zfs", msg.Warnings, msg.At)
		m.noteErr("zfs", msg.Err, msg.At)
		// Topology changes can add/remove pool rows; keep the cursor in range
		// and on a navigable row.
		if n := len(m.devices()); m.devSel >= n {
			m.devSel = n - 1
		}
		if m.devSel < 0 {
			m.devSel = 0
		}
		m.ensureDevVisible()
		return m, m.rearmZFS()
	case LogsMsg:
		if m.drawer != nil && m.drawer.name == msg.Name {
			m.drawer.lines, m.drawer.err = msg.Lines, msg.Err
		}
		return m, nil
	case ActionMsg:
		if msg.Err != nil {
			m.status = fmt.Sprintf("%s %s: %v", msg.Verb, msg.Name, msg.Err)
		} else {
			m.status = fmt.Sprintf("%s %s: ok", msg.Verb, msg.Name)
		}
		return m, nil
	}
	return m, nil
}

// pushRings records one sample for the devices of the given kinds. Each device
// is pushed only when its own domain publishes an update, so a 120-sample ring
// spans 120 intervals instead of 120/5 of one.
func (m *Model) pushRings(kinds ...string) {
	want := map[string]bool{}
	for _, k := range kinds {
		want[k] = true
	}
	for _, d := range m.devices() {
		if len(want) > 0 && !want[d.kind] {
			continue
		}
		m.pushRing(d.key, d.raw)
		switch d.kind {
		case "disk":
			for _, disk := range m.disks {
				if disk.ID != d.id {
					continue
				}
				m.pushRing(d.key+":read", disk.ReadBps)
				m.pushRing(d.key+":write", disk.WriteBps)
			}
		case "zfs":
			readBps, writeBps, _, _, _ := m.poolStats(d.id)
			m.pushRing(d.key+":read", readBps)
			m.pushRing(d.key+":write", writeBps)
		case "net":
			for _, n := range m.nets {
				if n.Name != d.id {
					continue
				}
				m.pushRing(d.key+":rx", n.RxBps)
				m.pushRing(d.key+":tx", n.TxBps)
			}
		case "gpu":
			for _, g := range m.gpus {
				if g.Static.ID != d.id {
					continue
				}
				if g.Dynamic.VRAMUsed.OK && g.Dynamic.VRAMTotal.OK && g.Dynamic.VRAMTotal.V > 0 {
					m.pushRing(d.key+":vram", float64(g.Dynamic.VRAMUsed.V)/float64(g.Dynamic.VRAMTotal.V)*100)
				}
				if g.Dynamic.GTTUsed.OK && g.Dynamic.GTTTotal.OK && g.Dynamic.GTTTotal.V > 0 {
					m.pushRing(d.key+":gtt", float64(g.Dynamic.GTTUsed.V)/float64(g.Dynamic.GTTTotal.V)*100)
				}
			}
		}
	}
}

func (m *Model) pushRing(key string, v float64) {
	ring := m.rings[key]
	if ring == nil {
		ring = NewRing(120)
		m.rings[key] = ring
	}
	ring.Push(v)
}

func (m *Model) clampSelection() {
	rows := m.currentRows()
	if len(rows) == 0 {
		m.setSelKey("")
		return
	}
	key := m.selKey()
	for _, r := range rows {
		if r.key == key {
			return
		}
	}
	m.setSelKey(rows[0].key)
}

// View renders. In Bubble Tea v2 View returns tea.View and screen options are
// declared on it.
func (m Model) View() tea.View {
	v := tea.NewView(m.safeRender())
	v.AltScreen = true
	// Mouse reports are only needed to wheel-scroll the Performance Overview;
	// leaving them off elsewhere keeps text selection working in the terminal.
	if m.overviewOn() {
		v.MouseMode = tea.MouseModeCellMotion
	}
	return v
}

// safeRender contains a render panic: one bad snapshot must degrade to an
// error frame, never take the monitor down.
func (m Model) safeRender() (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprintf("mcmon: render error: %v\npress q to quit", r)
		}
	}()
	return m.render()
}

func (m Model) render() string {
	if m.width < 60 || m.height < 15 {
		w := m.width
		if w < 10 {
			w = 10
		}
		return clampLines([]string{
			"mcmon",
			"",
			"terminal too small",
			fmt.Sprintf("%dx%d (need 60x15)", m.width, m.height),
		}, w, m.height)
	}
	header := m.renderHeader()
	body := m.renderBody()
	footer := m.renderFooter()

	bodyHeight := m.height - lipgloss.Height(header) - lipgloss.Height(footer)
	if bodyHeight < 1 {
		bodyHeight = 1
	}
	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > bodyHeight {
		bodyLines = bodyLines[:bodyHeight]
	}
	for len(bodyLines) < bodyHeight {
		bodyLines = append(bodyLines, fit("", m.width))
	}
	return header + "\n" + strings.Join(bodyLines, "\n") + "\n" + footer
}

func (m Model) renderHeader() string {
	var tabs []string
	for i, name := range tabNames {
		label := fmt.Sprintf(" %d %s ", i+1, name)
		// Surface the Performance tab's mode: the Overview replaces the whole
		// body, so the tab label has to say which view is on screen.
		if i == tabPerformance && m.overview {
			label = fmt.Sprintf(" %d %s: Overview ", i+1, name)
		}
		if i == m.tab {
			tabs = append(tabs, m.pal.tabSel.Render(label))
		} else {
			tabs = append(tabs, m.pal.tab.Render(label))
		}
	}
	left := strings.Join(tabs, "")
	right := fmt.Sprintf("%s  up %s  %s ", m.opts.Hostname, formatUptime(m.uptime), m.opts.Interval)
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 {
		return fit(left, m.width)
	}
	return fit(left+strings.Repeat(" ", gap)+right, m.width)
}

func (m Model) renderFooter() string {
	if m.confirm != nil {
		return fit(m.pal.banner.Render(m.confirm.question+" [y/n]"), m.width)
	}
	line := m.helpLine()
	if w := m.latestWarn(); w != "" {
		line = "warning: " + w
	}
	if m.status != "" {
		line = m.status
	}
	if m.filtering || m.filter != "" {
		line = "/" + m.filter + "  (esc clears, enter accepts)"
	}
	return fit(line, m.width)
}

func formatUptime(sec uint64) string {
	d := sec / 86400
	h := (sec % 86400) / 3600
	mnt := (sec % 3600) / 60
	if d > 0 {
		return fmt.Sprintf("%dd %dh %dm", d, h, mnt)
	}
	return fmt.Sprintf("%dh %dm", h, mnt)
}

func (m Model) renderBody() string {
	switch m.tab {
	case tabPerformance:
		return m.renderPerformance()
	case tabApps:
		return m.renderApps()
	case tabProcesses:
		return m.renderProcesses()
	default:
		return m.renderServices()
	}
}

// row is one selectable line with stable identity. styles is optional and
// parallel to cells: renderTable applies it to the padded cell, never to the
// selected row (a nested SGR reset would break the reverse-video span).
type row struct {
	key    string
	cells  []string
	styles []lipgloss.Style
}

// currentRows is the visible, sorted row list of the active tab.
func (m *Model) currentRows() []row {
	switch m.tab {
	case tabPerformance:
		var rows []row
		for _, d := range m.devices() {
			rows = append(rows, row{key: d.key, cells: []string{d.label, d.value}})
		}
		return rows
	case tabApps:
		return m.appRows()
	case tabProcesses:
		return m.procRows()
	default:
		return m.serviceRows()
	}
}

func (m *Model) selKey() string {
	switch m.tab {
	case tabPerformance:
		rows := m.devices()
		if m.devSel >= 0 && m.devSel < len(rows) {
			return rows[m.devSel].key
		}
		return ""
	case tabApps:
		return m.apps.selKey
	case tabProcesses:
		return m.procs.selKey
	default:
		return m.svc.selKey
	}
}

func (m *Model) setSelKey(key string) {
	switch m.tab {
	case tabPerformance:
		for i, d := range m.devices() {
			if d.key == key {
				m.devSel = i
				return
			}
		}
	case tabApps:
		m.apps.selKey = key
	case tabProcesses:
		m.procs.selKey = key
	default:
		m.svc.selKey = key
	}
}

// selectedRow returns the row under the cursor.
func (m *Model) selectedRow() (row, bool) {
	rows := m.currentRows()
	key := m.selKey()
	for _, r := range rows {
		if r.key == key {
			return r, true
		}
	}
	if len(rows) > 0 {
		return rows[0], true
	}
	return row{}, false
}

// moveSelection moves the cursor by delta rows, clamped.
func (m *Model) moveSelection(delta int) {
	if m.tab == tabPerformance {
		m.moveDevSelection(delta)
		return
	}
	rows := m.currentRows()
	if len(rows) == 0 {
		return
	}
	idx := 0
	key := m.selKey()
	for i, r := range rows {
		if r.key == key {
			idx = i
			break
		}
	}
	idx += delta
	if idx < 0 {
		idx = 0
	}
	if idx >= len(rows) {
		idx = len(rows) - 1
	}
	m.setSelKey(rows[idx].key)
}

func (m Model) pageSize() int {
	n := m.height - 7
	if n < 1 {
		n = 1
	}
	return n
}

// state returns the tabState of the active tab.
func (m *Model) state() *tabState {
	switch m.tab {
	case tabApps:
		return &m.apps
	case tabProcesses:
		return &m.procs
	default:
		return &m.svc
	}
}

// nextSort cycles the sort column of the active tab.
func (m *Model) nextSort() {
	st := m.state()
	st.sortCol = (st.sortCol + 1) % 4
}

// filtered reports whether a name matches the active filter.
func (m Model) filtered(name string) bool {
	if m.filter == "" {
		return true
	}
	return strings.Contains(strings.ToLower(name), strings.ToLower(m.filter))
}

// sortedProcessIDs returns the process IDs in ascending order.
func (m Model) sortedProcessIDs() []uint32 {
	ids := make([]uint32, 0, len(m.table.Procs))
	for pid := range m.table.Procs {
		ids = append(ids, pid)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// UsageFor returns the stats a process row shows (own or merged subtree).
func (m Model) UsageFor(p *models.Process) models.UsageStats {
	if p == nil {
		return models.UsageStats{}
	}
	if !m.procs.merged {
		return p.Usage
	}
	return aggregator.MergedUsage(m.table.Procs, p.PID, map[uint32]bool{})
}

// restricted reports whether the model runs with a restricted domain set
// (some feeds wired, others not via --only). With no feeds at all (tests)
// nothing counts as disabled.
func (m Model) restricted() bool {
	f := m.opts.Feeds
	return f.CPU != nil || f.Mem != nil || f.Disk != nil || f.Net != nil ||
		f.GPU != nil || f.Proc != nil || f.Svc != nil || f.ZFS != nil
}
