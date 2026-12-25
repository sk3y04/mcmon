// Package tui is the Bubble Tea v2 front-end. It never reads /proc or /sys:
// every value arrives as a collectors.Update on a channel created by main().
package tui

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/aggregator"
	"github.com/sk3y04/mcmon/internal/collectors"
	"github.com/sk3y04/mcmon/internal/models"
)

// Domain update messages wrapping collectors.Update for each telemetry feed.
type (
	// CPUMsg carries a CPU snapshot update.
	CPUMsg collectors.Update[models.CPUSnapshot]
	// MemMsg carries a memory snapshot update.
	MemMsg collectors.Update[models.MemorySnapshot]
	// DiskMsg carries a disk snapshot update.
	DiskMsg collectors.Update[[]models.DiskSnapshot]
	// NetMsg carries a network snapshot update.
	NetMsg collectors.Update[[]models.NetSnapshot]
	// GPUMsg carries a GPU snapshot update.
	GPUMsg collectors.Update[[]models.GPUSnapshot]
	// ProcMsg carries an aggregated process-table update.
	ProcMsg collectors.Update[models.ProcessTable]
	// SvcMsg carries a services snapshot update.
	SvcMsg collectors.Update[[]models.Service]
	// ZFSMsg carries a ZFS pool topology update.
	ZFSMsg collectors.Update[[]models.ZFSPool]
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
	Kill         func(pid uint32, signal string, startTicks uint64) error
	Service      func(svc models.Service, action string) error
	Logs         func(svc models.Service) ([]string, error)
	SaveOverview func(seq uint64, state OverviewState) error
}

// Options configures the root model.
type Options struct {
	Feeds    Feeds
	Actions  Actions
	Hostname string
	Interval time.Duration
	// SetInterval updates the live telemetry polling cadence for collector
	// runners. It must be non-blocking (pure in-memory synchronization).
	SetInterval func(time.Duration)
	// InitialOverview restores a previously saved Overview mode and layout
	// configuration on startup.
	InitialOverview *OverviewState
	// ProcVisible is set to true while the Apps or Processes tab is on screen.
	// The process table is the most expensive domain to sample, so main() uses
	// this to slow it down when nobody is looking at it (Mission Center does the
	// same: the process list refreshes only while its page is visible).
	ProcVisible *atomic.Bool
	// GPUVisible is set to true while a tab that shows GPU utilisation is on
	// screen (Performance, Apps, Processes). main() uses it to keep the DRM
	// fdinfo sweep at the user's cadence: on Intel without CAP_PERFMON the
	// headline utilisation is derived from that sweep, so throttling it while
	// the Performance tab is visible would freeze the number for several ticks.
	GPUVisible *atomic.Bool
	// ProcNeeded is false when no active view renders process data (for example
	// Performance Overview with top processes disabled, or while paused), so
	// main() can skip /proc process scanning altogether.
	ProcNeeded *atomic.Bool
	// AppsVisible is true only while the Apps tab is active and unpaused, so
	// main() skips desktop-entry/cgroup app matching on other tabs.
	AppsVisible *atomic.Bool
	// GPUProcsNeeded is false when per-process GPU attribution is not displayed
	// (Services, paused, or Overview with top processes disabled), allowing the
	// GPU registry to skip NVML process queries and DRM fdinfo sweeps whenever
	// every active DRM GPU already has a device-level utilisation counter.
	GPUProcsNeeded *atomic.Bool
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

	// dataGen advances on Performance-domain updates and layout toggles;
	// procGen/svcGen advance only on their own domain's updates. Derived caches
	// live behind a pointer struct created in New() so entries populated during
	// Bubble Tea's value-receiver View() persist across frames.
	dataGen     uint64
	expandedVer uint64
	procGen     uint64
	svcGen      uint64
	cache       *renderCache

	devSel int
	rings  map[string]*Ring

	apps  tabState
	procs tabState
	svc   tabState

	filtering bool
	filter    string
	showHelp  bool
	paused    bool
	confirm   *confirmation
	drawer    *drawerState
	status    string
	statusAt  time.Time

	// Performance list state: collapse virtual/container interfaces and/or
	// hide idle disks and NICs.
	showVirtual bool
	hideIdle    bool
	// expandZFS lists a ZFS pool's member disks beneath its pool row; when
	// false (default) the members collapse into the single selectable pool row.
	expandZFS bool
	// Overview mode shows CPU, memory and every GPU as live cards instead of
	// the device list. ovFocus is the focused card index, ovScroll the
	// viewport offset of the (scrollable) card frame. hideTopProcs hides the
	// per-card top-process tails and allows collectors to skip process/fdinfo
	// scanning when not needed for GPU utilisation.
	overview       bool
	ovFocus        int
	ovScroll       int
	hideTopProcs   bool
	ovCfg          OverviewConfig
	ovLastPreset   OverviewPreset
	ovPrevTopProcs int
	ovSaveSeq      uint64
	ovCustomize    bool
	ovEditMode     bool
	ovCustSec      int
	ovCustIdx      int
}

// renderCache holds derived view state behind a pointer so value-receiver
// View() calls share and persist cached device lists, table rows, Overview
// layouts, and full frames on the single Bubble Tea event-loop goroutine.
type renderCache struct {
	devGen        uint64
	devExpandZFS  bool
	devCache      []perfDevice
	ovFrameGen    uint64
	ovFrameProc   uint64
	ovFrameW      int
	ovFrameH      int
	ovFrameFocus  int
	ovFrameEdit   bool
	ovFrameLayout ovLayoutKey
	ovFrameLines  []string
	ovFrameBounds [][2]int
	procRowsCache rowsCacheEntry
	appRowsCache  rowsCacheEntry
	svcRowsCache  rowsCacheEntry
	frameKey      viewCacheKey
	frameValid    bool
	frame         string
}

// viewCacheKey captures every visible input of a rendered terminal frame so
// View() can return the cached string with zero allocations when paused or
// when an off-tab telemetry domain updates.
type viewCacheKey struct {
	width, height int
	tab           int
	paused        bool
	showHelp      bool
	filtering     bool
	filter        string
	uptimeMin     uint64
	interval      time.Duration
	status        string
	warn          string
	hasConfirm    bool
	confirmQ      string
	tabDataGen    uint64
	procGen       uint64
	devSel        int
	showVirtual   bool
	hideIdle      bool
	expandZFS     bool
	overview      bool
	ovFocus       int
	ovScroll      int
	ovEditMode    bool
	ovPresetBadge string
	ovLayout      ovLayoutKey
	ovCustomize   bool
	ovCustSec     int
	ovCustIdx     int
	ovCustHash    uint64
	selKey        string
	sortCol       int
	reverse       bool
	flat          bool
	merged        bool
	expandedVer   uint64
	hasDrawer     bool
	drawerName    string
	drawerLen     int
	drawerErr     string
}

type drawerState struct {
	name  string
	lines []string
	err   error
}

// New builds the root model.
func New(o Options) Model {
	m := Model{
		opts:           o,
		pal:            newPalette(),
		rings:          map[string]*Ring{},
		cache:          &renderCache{},
		apps:           tabState{expanded: map[string]bool{}},
		procs:          tabState{expanded: map[string]bool{}},
		svc:            tabState{expanded: map[string]bool{}},
		ovCfg:          DefaultOverviewConfig(o.Interval),
		ovPrevTopProcs: defaultOverviewTopProcs,
	}
	if o.InitialOverview != nil {
		cfg := o.InitialOverview.Config
		cfg.CardOrder = slices.Clone(cfg.CardOrder)
		cfg.CardHidden = maps.Clone(cfg.CardHidden)
		if cfg.Interval <= 0 {
			cfg.Interval = m.baseInterval()
		}
		m.ovCfg = cfg
		if cfg.Preset != PresetCustom {
			m.ovLastPreset = cfg.Preset
		}
		if cfg.TopProcs <= 0 {
			m.ovCfg.TopProcs = 0
			m.hideTopProcs = true
		} else {
			m.ovPrevTopProcs = cfg.TopProcs
		}
		m.overview = o.InitialOverview.Active
	}
	m.syncVisibility()
	return m
}

// OverviewState returns a snapshot of the active Overview mode and layout
// configuration suitable for persistence.
func (m Model) OverviewState() OverviewState {
	cfg := m.ovCfg
	cfg.CardOrder = slices.Clone(cfg.CardOrder)
	cfg.CardHidden = maps.Clone(cfg.CardHidden)
	cfg.TopProcs = m.overviewTopProcsLimit()
	cfg.Interval = m.currentInterval()
	return OverviewState{
		Active: m.overview,
		Config: cfg,
	}
}

// OverviewDirty reports whether Overview mode or layout state changed during
// this session.
func (m Model) OverviewDirty() bool {
	return m.ovSaveSeq > 0
}

func (m Model) withOverviewSave() (tea.Model, tea.Cmd) {
	m.ovSaveSeq++
	save := m.opts.Actions.SaveOverview
	if save == nil {
		return m, nil
	}
	seq := m.ovSaveSeq
	state := m.OverviewState()
	return m, func() tea.Msg {
		if err := save(seq, state); err != nil {
			return ActionMsg{Verb: "save", Name: "overview config", Err: err}
		}
		return nil
	}
}

// setTab changes the active tab and publishes which derived data is on screen,
// so main() can slow the expensive collectors down while nobody looks at them.
func (m *Model) setTab(tab int) {
	m.tab = tab
	if tab != tabPerformance {
		m.ovCustomize = false
		m.ovEditMode = false
	}
	m.syncVisibility()
}

// syncVisibility publishes the current tab's visibility to the collectors.
// The process table only feeds the Apps/Processes tabs; GPU data is displayed
// on those tabs and on Performance (the device list, the inspector and the
// Overview cards), but not on Services.
func (m *Model) syncVisibility() {
	procTab := m.tab == tabApps || m.tab == tabProcesses
	if m.opts.ProcVisible != nil {
		m.opts.ProcVisible.Store(procTab)
	}
	if m.opts.GPUVisible != nil {
		m.opts.GPUVisible.Store(m.tab != tabServices)
	}
	overviewNoProcs := m.tab == tabPerformance && m.overview && m.overviewTopProcsLimit() == 0
	if m.opts.ProcNeeded != nil {
		m.opts.ProcNeeded.Store(!m.paused && !overviewNoProcs)
	}
	if m.opts.AppsVisible != nil {
		m.opts.AppsVisible.Store(!m.paused && m.tab == tabApps)
	}
	if m.opts.GPUProcsNeeded != nil {
		m.opts.GPUProcsNeeded.Store(!m.paused && m.tab != tabServices && !overviewNoProcs)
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

const (
	warnTTL   = 15 * time.Second
	statusTTL = 6 * time.Second
)

func (m *Model) setStatus(s string) {
	m.status = s
	m.statusAt = time.Now()
}

func (m Model) activeStatus() string {
	if m.status == "" {
		return ""
	}
	if !m.statusAt.IsZero() && time.Since(m.statusAt) > statusTTL {
		return ""
	}
	return m.status
}

// routineTUIWarning identifies expected unprivileged-host notices (short-lived
// PIDs, root-only /proc/<pid>/io and /proc/<pid>/fd, RAPL energy_uj, and
// optional CAP_PERFMON counters) that remain in --dump-json warnings without
// hijacking the interactive keybinding footer.
func routineTUIWarning(domain, msg string) bool {
	switch domain {
	case "process":
		return strings.Contains(msg, "pids vanished between readdir and read") ||
			strings.Contains(msg, "disk io unreadable (EACCES)")
	case "cpu":
		return strings.Contains(msg, "RAPL energy_uj unreadable")
	case "gpu":
		return strings.Contains(msg, "pids unreadable (EACCES) on fd/") ||
			strings.Contains(msg, "needs CAP_PERFMON") ||
			strings.Contains(msg, "without CAP_PERFMON")
	}
	return false
}

func (m *Model) addWarnings(domain string, w []string, at time.Time) {
	prefix := domain + ": "
	for _, s := range w {
		if routineTUIWarning(domain, s) {
			continue
		}
		msg := s
		if !strings.HasPrefix(s, prefix) {
			msg = prefix + s
		}
		m.warns = append(m.warns, warnEntry{msg, at})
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
	for _, v := range slices.Backward(m.warns) {
		if now.Sub(v.at) <= warnTTL {
			return v.msg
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
		m.addWarnings("cpu", msg.Warnings, msg.At)
		m.noteErr("cpu", msg.Err, msg.At)
		if !m.paused {
			m.cpu = msg.Snap
			m.uptime = msg.Snap.UptimeSeconds
			m.dataGen++
			m.pushRings("cpu")
		}
		return m, m.rearmCPU()
	case MemMsg:
		m.addWarnings("memory", msg.Warnings, msg.At)
		m.noteErr("memory", msg.Err, msg.At)
		if !m.paused {
			m.mem = msg.Snap
			m.dataGen++
			m.pushRings("mem")
		}
		return m, m.rearmMem()
	case DiskMsg:
		m.addWarnings("disk", msg.Warnings, msg.At)
		m.noteErr("disk", msg.Err, msg.At)
		if !m.paused {
			m.disks = msg.Snap
			m.dataGen++
			m.pushRings("disk", "zfs")
		}
		return m, m.rearmDisk()
	case NetMsg:
		m.addWarnings("network", msg.Warnings, msg.At)
		m.noteErr("network", msg.Err, msg.At)
		if !m.paused {
			m.nets = msg.Snap
			m.dataGen++
			m.pushRings("net")
		}
		return m, m.rearmNet()
	case GPUMsg:
		m.addWarnings("gpu", msg.Warnings, msg.At)
		m.noteErr("gpu", msg.Err, msg.At)
		if !m.paused {
			prevDevKey := m.devSelKey()
			prevOvKey := m.ovFocusKey()
			m.gpus = msg.Snap
			m.dataGen++
			m.pushRings("gpu")
			m.restoreDevSelection(prevDevKey)
			m.restoreOverviewFocus(prevOvKey)
			if m.ovCustomize {
				m.clampCustomizeCursor()
			}
		}
		return m, m.rearmGPU()
	case ProcMsg:
		m.addWarnings("process", msg.Warnings, msg.At)
		m.noteErr("process", msg.Err, msg.At)
		if !m.paused {
			m.table = msg.Snap
			m.procGen++
			m.clampSelection()
		}
		return m, m.rearmProc()
	case SvcMsg:
		m.addWarnings("service", msg.Warnings, msg.At)
		m.noteErr("service", msg.Err, msg.At)
		if !m.paused {
			m.svcs = msg.Snap
			m.svcGen++
			m.clampSelection()
		}
		return m, m.rearmSvc()
	case ZFSMsg:
		m.addWarnings("zfs", msg.Warnings, msg.At)
		m.noteErr("zfs", msg.Err, msg.At)
		if !m.paused {
			m.zpools = msg.Snap
			m.dataGen++
			if n := len(m.devices()); m.devSel >= n {
				m.devSel = n - 1
			}
			if m.devSel < 0 {
				m.devSel = 0
			}
			m.ensureDevVisible()
		}
		return m, m.rearmZFS()
	case LogsMsg:
		if m.drawer != nil && m.drawer.name == msg.Name {
			m.drawer.lines, m.drawer.err = msg.Lines, msg.Err
		}
		return m, nil
	case ActionMsg:
		if msg.Err != nil {
			m.setStatus(fmt.Sprintf("%s %s: %v", msg.Verb, msg.Name, msg.Err))
		} else {
			m.setStatus(fmt.Sprintf("%s %s: ok", msg.Verb, msg.Name))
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

func (m *Model) devSelKey() string {
	devs := m.devices()
	if m.devSel >= 0 && m.devSel < len(devs) {
		return devs[m.devSel].key
	}
	return ""
}

func (m *Model) restoreDevSelection(key string) {
	devs := m.devices()
	if len(devs) == 0 {
		m.devSel = 0
		return
	}
	if key != "" {
		for i, d := range devs {
			if d.key == key {
				m.devSel = i
				m.ensureDevVisible()
				return
			}
		}
	}
	if m.devSel >= len(devs) {
		m.devSel = len(devs) - 1
	}
	if m.devSel < 0 {
		m.devSel = 0
	}
	m.ensureDevVisible()
}

func (m Model) ovFocusKey() string {
	cards := m.overviewCards()
	if m.ovFocus >= 0 && m.ovFocus < len(cards) {
		return cards[m.ovFocus].key
	}
	return ""
}

func (m *Model) restoreOverviewFocus(key string) {
	if key != "" {
		for i, c := range m.overviewCards() {
			if c.key == key {
				m.ovFocus = i
				if m.overview {
					m.revealOverviewFocus()
				}
				return
			}
		}
	}
	m.clampOverviewFocus()
	if m.overview {
		m.revealOverviewFocus()
	}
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
// error frame, never take the monitor down. Results are cached by visible
// state so paused or off-tab updates skip recomputing the screen.
func (m Model) safeRender() (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprintf("mcmon: render error: %v\npress q to quit", r)
		}
	}()
	if m.cache != nil {
		key := m.currentViewKey()
		if m.cache.frameValid && m.cache.frameKey == key {
			return m.cache.frame
		}
		out = m.render()
		m.cache.frameKey = key
		m.cache.frame = out
		m.cache.frameValid = true
		return out
	}
	return m.render()
}

func (m Model) currentViewKey() viewCacheKey {
	k := viewCacheKey{
		width:     m.width,
		height:    m.height,
		tab:       m.tab,
		paused:    m.paused,
		showHelp:  m.showHelp,
		filtering: m.filtering,
		filter:    m.filter,
		uptimeMin: m.uptime / 60,
		interval:  m.currentInterval(),
		status:    m.activeStatus(),
		warn:      m.latestWarn(),
	}
	if m.confirm != nil {
		k.hasConfirm = true
		k.confirmQ = m.confirm.question
	}
	switch m.tab {
	case tabPerformance:
		k.tabDataGen = m.dataGen
		if !m.overview || m.overviewTopProcsLimit() > 0 {
			k.procGen = m.procGen
		}
		k.devSel = m.devSel
		k.showVirtual = m.showVirtual
		k.hideIdle = m.hideIdle
		k.expandZFS = m.expandZFS
		k.overview = m.overview
		k.ovFocus = m.ovFocus
		k.ovScroll = m.ovScroll
		if m.overview {
			k.ovEditMode = m.ovEditMode
			k.ovPresetBadge = m.overviewPresetBadge()
			k.ovLayout = m.overviewLayoutKey(m.overviewCards())
			k.ovCustomize = m.ovCustomize
			if m.ovCustomize {
				k.ovCustSec = m.ovCustSec
				k.ovCustIdx = m.ovCustIdx
				k.ovCustHash = m.customizeCardsHash()
			}
		}
	case tabApps:
		k.tabDataGen = m.procGen
		k.selKey = m.apps.selKey
		k.sortCol = m.apps.sortCol
		k.reverse = m.apps.reverse
		k.expandedVer = m.expandedVer
	case tabProcesses:
		k.tabDataGen = m.procGen
		k.selKey = m.procs.selKey
		k.sortCol = m.procs.sortCol
		k.reverse = m.procs.reverse
		k.flat = m.procs.flat
		k.merged = m.procs.merged
	default:
		k.tabDataGen = m.svcGen
		k.selKey = m.svc.selKey
		k.sortCol = m.svc.sortCol
		k.reverse = m.svc.reverse
		if m.drawer != nil {
			k.hasDrawer = true
			k.drawerName = m.drawer.name
			k.drawerLen = len(m.drawer.lines)
			if m.drawer.err != nil {
				k.drawerErr = m.drawer.err.Error()
			}
		}
	}
	return k
}

func (m Model) bodyHeight() int {
	return max(m.height-2, 1) // header + footer
}

func (m Model) render() string {
	if m.width < 60 || m.height < 15 {
		w := max(m.width, 10)
		return clampLines([]string{
			"mcmon",
			"",
			"terminal too small",
			fmt.Sprintf("%dx%d (need 60x15)", m.width, m.height),
		}, w, m.height)
	}
	header := m.renderHeader()
	body := m.renderBody()
	if m.showHelp {
		body = m.renderHelp()
	} else if m.overviewOn() && m.ovCustomize {
		body = m.renderCustomizeOverlay(body)
	}
	footer := m.renderFooter()

	bodyHeight := m.bodyHeight()
	bodyLines := strings.Split(body, "\n")
	if len(bodyLines) > bodyHeight {
		bodyLines = bodyLines[:bodyHeight]
	}
	for len(bodyLines) < bodyHeight {
		bodyLines = append(bodyLines, fit("", m.width))
	}
	return header + "\n" + strings.Join(bodyLines, "\n") + "\n" + footer
}

func (m Model) renderHelp() string {
	lines := []string{
		m.pal.heading.Render("Navigation"),
		"  1-4 / tab / shift+tab   switch tab",
		"  j/k / up/down           move selection or card row",
		"  h/l / left/right        switch device or card column",
		"  pgup / pgdown / g / G   page, top, or bottom",
		"  /                       filter current view (esc clears, ctrl+u resets)",
		"  p                       pause / resume live updates",
		"  ? / esc                 close this help",
		"  q / ctrl+c              quit",
		"",
		m.pal.heading.Render("Performance"),
		"  o                       toggle Overview cards / Detail list",
		"  c / v                   Overview: customize overlay / cycle presets",
		"  e                       Overview edit mode (esc/e exit, r reset)",
		"    HJKL / x / p / [/]    edit: swap card, hide, top procs, columns",
		"  t                       Overview: hide / show top processes",
		"  enter                   open focused card in Detail, or toggle virtual NICs",
		"  v / space               Detail: expand / collapse virtual & container NICs",
		"  z                       expand / collapse ZFS pool member disks",
		"  i                       hide / show idle disks and NICs",
		"",
		m.pal.heading.Render("Apps & Processes"),
		"  s / S                   cycle sort column / reverse sort order",
		"  enter                   Apps: expand or collapse primary processes",
		"  t / m                   Processes: toggle flat/tree, merged subtree stats",
		"  x / X                   send SIGTERM / SIGKILL (confirmation required)",
		"",
		m.pal.heading.Render("Services"),
		"  enter                   toggle last 5 journal log lines",
		"  u / d / r               start / stop / restart unit (confirmation)",
		"  e / D                   enable / disable unit (confirmation)",
	}
	h := m.bodyHeight()
	w := min(m.width, 78)
	panelH := min(len(lines)+2, h)
	panel := m.pane("Keybindings · ? or esc to close", lines, w, panelH, true)
	padLeft := max((m.width-w)/2, 0)
	padTop := max((h-panelH)/2, 0)
	out := make([]string, 0, h)
	for range padTop {
		out = append(out, "")
	}
	indent := strings.Repeat(" ", padLeft)
	for _, l := range panel {
		out = append(out, indent+l)
	}
	return clampLines(out, m.width, h)
}

func (m Model) renderHeader() string {
	var tabs []string
	for i, name := range tabNames {
		text := fmt.Sprintf("%d %s", i+1, name)
		if i == tabPerformance && m.overview {
			text = fmt.Sprintf("%d %s: Overview", i+1, name)
		}
		if i == m.tab {
			tabs = append(tabs, m.pal.tabSel.Render("["+text+"]"))
		} else {
			tabs = append(tabs, m.pal.tab.Render(text))
		}
	}
	left := " " + strings.Join(tabs, "  ")
	meta := fmt.Sprintf("%s · up %s · %s ", m.opts.Hostname, formatUptime(m.uptime), m.currentInterval())
	var badges []string
	if m.paused {
		badges = append(badges, m.pal.badge.Render("PAUSED"))
	}
	if m.overviewOn() && m.ovEditMode {
		badges = append(badges, m.pal.badge.Render("EDIT"))
	}
	if preset := m.overviewPresetBadge(); preset != "" {
		badges = append(badges, m.pal.cyan.Render(preset))
	}
	right := m.pal.dim.Render(meta)
	badgePrefix := strings.Join(badges, m.pal.dim.Render(" · "))
	if badgePrefix != "" {
		right = badgePrefix + m.pal.dim.Render(" · "+meta)
	}
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < 1 && badgePrefix != "" {
		shortRight := badgePrefix + " "
		if g := m.width - lipgloss.Width(left) - lipgloss.Width(shortRight); g >= 1 {
			return fit(left+strings.Repeat(" ", g)+shortRight, m.width)
		}
	}
	if gap < 1 {
		return fit(left, m.width)
	}
	return fit(left+strings.Repeat(" ", gap)+right, m.width)
}

func (m Model) renderFooter() string {
	if m.confirm != nil {
		return fit(m.pal.banner.Render(m.confirm.question+" [y/n]"), m.width)
	}
	if m.filtering {
		return fit(m.pal.badge.Render("filter: "+m.filter+"█")+"  "+m.pal.dim.Render("(enter apply · esc clear · ctrl+u reset)"), m.width)
	}
	if m.filter != "" {
		return fit(m.pal.badge.Render("filter: "+m.filter)+"  "+m.pal.dim.Render("(/ edit · esc clear)"), m.width)
	}
	if s := m.activeStatus(); s != "" {
		return fit(s, m.width)
	}
	if w := m.latestWarn(); w != "" {
		return fit(m.pal.yellow.Render("warning: "+w), m.width)
	}
	return fit(m.pal.dim.Render(m.helpLine()), m.width)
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
	n := max(m.height-7, 1)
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

func (m *Model) nextSort() {
	st := m.state()
	n := procSortCols
	switch m.tab {
	case tabApps:
		n = appSortCols
	case tabServices:
		n = svcSortCols
	}
	st.sortCol = (st.sortCol + 1) % n
}

func (m Model) filtered(name string) bool {
	if m.filter == "" {
		return true
	}
	return strings.Contains(strings.ToLower(name), strings.ToLower(m.filter))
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
