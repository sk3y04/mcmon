package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

const (
	killAppPrefix         = "kill-app:"
	msgActionsUnavailable = "actions unavailable"
)

func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	return m.handleKeyInput(msg.String(), msg.Text)
}

func (m Model) handleKeyString(key string) (tea.Model, tea.Cmd) {
	return m.handleKeyInput(key, "")
}

func (m Model) handleKeyInput(key, text string) (tea.Model, tea.Cmd) {
	if m.confirm != nil {
		switch key {
		case "y":
			cf := m.confirm
			m.confirm = nil
			return m.runConfirmed(cf)
		case "n", "esc":
			m.confirm = nil
			m.setStatus("cancelled")
		}
		return m, nil
	}

	if m.filtering {
		return m.handleFilterKey(key, text), nil
	}

	if m.showHelp {
		switch key {
		case "?", "esc":
			m.showHelp = false
		case "q", "ctrl+c":
			return m, tea.Quit
		}
		return m, nil
	}

	if m.overviewOn() && m.ovCustomize {
		return m.handleCustomizeKey(key)
	}

	if m.overviewOn() && m.ovEditMode {
		return m.handleOverviewEditKey(key)
	}

	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "?":
		m.showHelp = true
	case "p":
		m.paused = !m.paused
		m.syncVisibility()
		if m.paused {
			m.setStatus("updates paused (press p to resume)")
		} else {
			m.setStatus("updates resumed")
		}
	case "1", "2", "3", "4":
		m.setTab(int(key[0] - '1'))
		m.clampSelection()
	case "tab":
		m.setTab((m.tab + 1) % tabCount)
		m.clampSelection()
	case "shift+tab":
		m.setTab((m.tab + tabCount - 1) % tabCount)
		m.clampSelection()
	case "up", "k":
		if m.overviewOn() {
			m.overviewMove(-1, 0)
			return m, nil
		}
		m.moveSelection(-1)
	case "down", "j":
		if m.overviewOn() {
			m.overviewMove(1, 0)
			return m, nil
		}
		m.moveSelection(1)
	case "pgup":
		if m.overviewOn() {
			m.scrollOverview(-m.overviewHeight())
			return m, nil
		}
		m.moveSelection(-m.pageSize())
	case "pgdown":
		if m.overviewOn() {
			m.scrollOverview(m.overviewHeight())
			return m, nil
		}
		m.moveSelection(m.pageSize())
	case "g":
		if m.overviewOn() {
			m.ovFocus = 0
			m.revealOverviewFocus()
			return m, nil
		}
		m.moveSelection(-1 << 20)
	case "G":
		if m.overviewOn() {
			m.ovFocus = len(m.overviewCards()) - 1
			m.clampOverviewFocus()
			m.revealOverviewFocus()
			return m, nil
		}
		m.moveSelection(1 << 20)
	case "/":
		m.filtering = true
	case "esc":
		m.filter = ""
		m.drawer = nil
		m.status = ""
		m.clampSelection()
	case "s":
		if m.tab != tabPerformance {
			m.nextSort()
			m.clampSelection()
		}
	case "S":
		if m.tab != tabPerformance {
			st := m.state()
			st.reverse = !st.reverse
		}
	case "t":
		if m.overviewOn() {
			if m.overviewTopProcsLimit() > 0 {
				m.ovPrevTopProcs = m.overviewTopProcsLimit()
				m.ovCfg.TopProcs = 0
				m.hideTopProcs = true
			} else {
				restore := m.ovPrevTopProcs
				if restore <= 0 {
					restore = defaultOverviewTopProcs
				}
				m.ovCfg.TopProcs = restore
				m.hideTopProcs = false
			}
			m.ovCfg.Preset = PresetCustom
			m.dataGen++
			m.syncVisibility()
			m.clampOverviewFocus()
			m.revealOverviewFocus()
			return m.withOverviewSave()
		} else if m.tab == tabProcesses {
			m.procs.flat = !m.procs.flat
		}
	case "m":
		if m.tab == tabProcesses {
			m.procs.merged = !m.procs.merged
		}
	case "h", "left":
		if m.overviewOn() {
			m.overviewMove(0, -1)
		} else if m.tab == tabPerformance {
			m.moveDevSelection(-1)
		}
	case "l", "right":
		if m.overviewOn() {
			m.overviewMove(0, 1)
		} else if m.tab == tabPerformance {
			m.moveDevSelection(1)
		}
	case "o":
		if m.tab == tabPerformance {
			m = m.toggleOverview()
			return m.withOverviewSave()
		}
	case "c":
		if m.overviewOn() {
			m.ovCustomize = true
			m.ovCustSec = ovSecCards
			m.ovCustIdx = 0
			m.clampCustomizeCursor()
		}
	case "v":
		if m.overviewOn() {
			m.cycleOverviewPreset()
			return m.withOverviewSave()
		} else if m.tab == tabPerformance {
			m = m.toggleVirtual()
		}
	case "space":
		if m.tab == tabPerformance && !m.overview {
			m = m.toggleVirtual()
		}
	case "i":
		if m.tab == tabPerformance {
			m = m.toggleIdleFilter()
		}
	case "z":
		if m.tab == tabPerformance {
			m = m.toggleZFS()
		}
	case "enter":
		return m.handleEnter()
	case "x", "X":
		return m.handleSignal(key)
	case "e":
		if m.overviewOn() {
			m.ovEditMode = true
		} else if m.tab == tabServices {
			return m.handleServiceAction(key)
		}
	case "u", "d", "r", "D":
		if m.tab == tabServices {
			return m.handleServiceAction(key)
		}
	}
	return m, nil
}

func (m Model) handleFilterKey(key, text string) Model {
	switch key {
	case "esc":
		m.filtering, m.filter = false, ""
	case "enter":
		m.filtering = false
	case "ctrl+u":
		m.filter = ""
	case "ctrl+w":
		m.filter = trimLastWord(m.filter)
	case "backspace":
		if m.filter != "" {
			_, size := utf8.DecodeLastRuneInString(m.filter)
			m.filter = m.filter[:len(m.filter)-size]
		}
	case "space":
		m.filter += " "
	default:
		switch {
		case text != "":
			m.filter += text
		case utf8.RuneCountInString(key) == 1:
			r, _ := utf8.DecodeRuneInString(key)
			if unicode.IsPrint(r) {
				m.filter += key
			}
		}
	}
	m.clampSelection()
	return m
}

func trimLastWord(s string) string {
	s = strings.TrimRight(s, " ")
	if i := strings.LastIndexByte(s, ' '); i >= 0 {
		return s[:i+1]
	}
	return ""
}

func (m Model) handleEnter() (tea.Model, tea.Cmd) {
	if m.overviewOn() {
		return m.overviewSelectDetail()
	}
	switch m.tab {
	case tabPerformance:
		return m.toggleVirtual(), nil
	case tabApps:
		r, ok := m.selectedRow()
		if !ok {
			return m, nil
		}
		if appID, _, isChild := parseAppChildKey(r.key); isChild {
			delete(m.apps.expanded, appID)
			m.apps.selKey = appID
			m.expandedVer++
			return m, nil
		}
		m.apps.expanded[r.key] = !m.apps.expanded[r.key]
		m.expandedVer++
		return m, nil
	case tabServices:
		r, ok := m.selectedRow()
		if !ok {
			return m, nil
		}
		svc, ok := m.serviceByKey(r.key)
		if !ok {
			return m, nil
		}
		if m.drawer != nil && m.drawer.name == svc.Name {
			m.drawer = nil
			return m, nil
		}
		m.drawer = &drawerState{name: svc.Name}
		if m.opts.Actions.Logs == nil {
			m.drawer.err = fmt.Errorf("logs unavailable")
			return m, nil
		}
		fetch := m.opts.Actions.Logs
		return m, func() tea.Msg {
			lines, err := fetch(svc)
			return LogsMsg{Name: svc.Name, Lines: lines, Err: err}
		}
	case tabProcesses:
		// Processes tree is always expanded; t toggles flat and m toggles merged stats.
		return m, nil
	}
	return m, nil
}

// parseAppChildKey parses an expanded app child row key "app:<id>:<pid>".
func parseAppChildKey(key string) (appID string, pid uint32, ok bool) {
	rest, found := strings.CutPrefix(key, "app:")
	if !found {
		return "", 0, false
	}
	sep := strings.LastIndexByte(rest, ':')
	if sep <= 0 {
		return "", 0, false
	}
	p, err := parsePID(rest[sep+1:])
	if err != nil {
		return "", 0, false
	}
	return rest[:sep], p, true
}

// handleSignal asks for confirmation before sending SIGTERM/SIGKILL. Starttime
// is captured here and re-verified before signalling to guard against PID reuse.
func (m Model) handleSignal(key string) (tea.Model, tea.Cmd) {
	if m.tab != tabApps && m.tab != tabProcesses {
		return m, nil
	}
	r, ok := m.selectedRow()
	if !ok {
		return m, nil
	}
	sig, label := "TERM", "SIGTERM"
	if key == "X" {
		sig, label = "KILL", "SIGKILL"
	}
	if m.tab == tabApps {
		if _, pid, isChild := parseAppChildKey(r.key); isChild {
			p := m.table.Procs[pid]
			if p == nil {
				return m, nil
			}
			m.confirm = &confirmation{
				question: fmt.Sprintf("%s pid %d (%s)?", label, pid, DisplayName(p)),
				action:   "kill:" + sig,
				name:     fmt.Sprintf("%d", pid),
				pid:      pid,
				ticks:    map[uint32]uint64{pid: p.StartTicks},
			}
			return m, nil
		}
		app, ok := m.appByKey(r.key)
		if !ok {
			return m, nil
		}
		ticks := make(map[uint32]uint64, len(app.Primary))
		for _, pid := range app.Primary {
			if p := m.table.Procs[pid]; p != nil {
				ticks[pid] = p.StartTicks
			}
		}
		unit := "primary process"
		if len(app.Primary) != 1 {
			unit = "primary processes"
		}
		m.confirm = &confirmation{
			question: fmt.Sprintf("%s %s (%d %s)?", label, app.Name, len(app.Primary), unit),
			action:   killAppPrefix + sig,
			name:     app.ID,
			ticks:    ticks,
		}
		return m, nil
	}
	pid, ticks, err := parseProcKey(r.key)
	if err != nil {
		return m, nil
	}
	name := ""
	if p := m.table.Procs[pid]; p != nil {
		name = DisplayName(p)
	} else if len(r.cells) > 0 {
		name = strings.TrimSpace(r.cells[0])
	}
	m.confirm = &confirmation{
		question: fmt.Sprintf("%s pid %d (%s)?", label, pid, name),
		action:   "kill:" + sig,
		name:     r.key,
		pid:      pid,
		ticks:    map[uint32]uint64{pid: ticks},
	}
	return m, nil
}

func (m Model) handleServiceAction(key string) (tea.Model, tea.Cmd) {
	r, ok := m.selectedRow()
	if !ok {
		return m, nil
	}
	svc, ok := m.serviceByKey(r.key)
	if !ok {
		return m, nil
	}
	actions := map[string]struct{ verb, action string }{
		"u": {"start", "start"},
		"d": {"stop", "stop"},
		"r": {"restart", "restart"},
		"e": {"enable", "enable"},
		"D": {"disable", "disable"},
	}
	a, ok := actions[key]
	if !ok {
		return m, nil
	}
	m.confirm = &confirmation{
		question: fmt.Sprintf("%s %s?", a.verb, svc.Name),
		action:   "service:" + a.action,
		name:     svc.Name,
		svc:      svc,
	}
	return m, nil
}

func (m Model) runConfirmed(cf *confirmation) (tea.Model, tea.Cmd) {
	switch {
	case strings.HasPrefix(cf.action, killAppPrefix):
		sig := strings.TrimPrefix(cf.action, killAppPrefix)
		app, ok := m.appByKey(cf.name)
		if !ok {
			return m, nil
		}
		kill := m.opts.Actions.Kill
		if kill == nil {
			m.setStatus(msgActionsUnavailable)
			return m, nil
		}
		pids := append([]uint32(nil), app.Primary...)
		ticks := cf.ticks
		procs := m.table.Procs
		appName := app.Name
		return m, func() tea.Msg {
			var firstErr error
			killed := 0
			for _, pid := range pids {
				p := procs[pid]
				if p == nil || p.StartTicks != ticks[pid] {
					continue
				}
				killed++
				if err := kill(pid, sig, ticks[pid]); err != nil && firstErr == nil {
					firstErr = err
				}
			}
			if killed == 0 {
				firstErr = fmt.Errorf("no primary process still matches; nothing signalled")
			}
			return ActionMsg{Verb: "SIG" + sig, Name: appName, Err: firstErr}
		}
	case strings.HasPrefix(cf.action, "kill:"):
		sig := strings.TrimPrefix(cf.action, "kill:")
		kill := m.opts.Actions.Kill
		if kill == nil {
			m.setStatus(msgActionsUnavailable)
			return m, nil
		}
		pid := cf.pid
		ticks := cf.ticks[pid]
		if p := m.table.Procs[pid]; p == nil || p.StartTicks != ticks {
			m.setStatus(fmt.Sprintf("pid %d exited or was reused; not signalling", pid))
			return m, nil
		}
		return m, func() tea.Msg {
			return ActionMsg{Verb: "SIG" + sig, Name: fmt.Sprintf("%d", pid), Err: kill(pid, sig, ticks)}
		}
	case strings.HasPrefix(cf.action, "service:"):
		action := strings.TrimPrefix(cf.action, "service:")
		do := m.opts.Actions.Service
		if do == nil {
			m.setStatus(msgActionsUnavailable)
			return m, nil
		}
		svc := cf.svc
		return m, func() tea.Msg {
			return ActionMsg{Verb: action, Name: svc.Name, Err: do(svc, action)}
		}
	}
	return m, nil
}

func (m Model) helpLine() string {
	if m.showHelp {
		return "? / esc close help · q quit"
	}
	if m.overviewOn() && m.ovCustomize {
		return "tab/h/l section · j/k item · space/enter change · K/J move · r reset · esc/c/q close"
	}
	if m.overviewOn() && m.ovEditMode {
		return "EDIT · hjkl focus · HJKL move · x hide · p procs · [/] cols · c overlay · r reset · esc/e done"
	}
	switch m.tab {
	case tabPerformance:
		if m.overview {
			line := "1-4 tabs · h/j/k/l · e edit · v preset · c customize · o details · ? help · q quit"
			if info := m.overviewScrollInfo(); info != "" {
				return info + " · " + line
			}
			return line
		}
		return "1-4 tabs · h/l device · j/k · o overview · v virtual · z zfs · i idle · / filter · p pause · ? help · q quit"
	case tabApps:
		return "1-4 tabs · enter expand · s/S sort · x/X signal · / filter · p pause · ? help · q quit"
	case tabProcesses:
		return "1-4 tabs · t flat/tree · m merged · s/S sort · x/X signal · / filter · p pause · ? help · q quit"
	default:
		return "1-4 tabs · enter logs · u/d/r/e/D unit · s/S sort · / filter · p pause · ? help · q quit"
	}
}

func parsePID(s string) (uint32, error) {
	if s == "" {
		return 0, fmt.Errorf("empty pid")
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("bad pid %q", s)
		}
		v = v*10 + uint64(s[i]-'0')
		if v >= 1<<32 {
			return 0, fmt.Errorf("bad pid %q", s)
		}
	}
	return uint32(v), nil
}

func parseProcKey(s string) (pid uint32, ticks uint64, err error) {
	before, after, ok := strings.Cut(s, ":")
	if !ok {
		return 0, 0, fmt.Errorf("bad process key %q", s)
	}
	pid, err = parsePID(before)
	if err != nil {
		return 0, 0, err
	}
	ticks, err = strconv.ParseUint(after, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("bad process key %q", s)
	}
	return pid, ticks, nil
}

func (m Model) appByKey(key string) (models.App, bool) {
	for _, a := range m.table.Apps {
		if a.ID == key {
			return a, true
		}
	}
	return models.App{}, false
}

func (m Model) serviceByKey(key string) (models.Service, bool) {
	for _, s := range m.svcs {
		if fmt.Sprintf("%d", s.ID) == key {
			return s, true
		}
	}
	return models.Service{}, false
}
