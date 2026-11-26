package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/example/mcmon/internal/models"
)

// handleKey implements every binding of spec Phase 6.
func (m Model) handleKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	return m.handleKeyString(msg.String())
}

// handleKeyString is the testable core of the key handling.
func (m Model) handleKeyString(key string) (tea.Model, tea.Cmd) {

	if m.confirm != nil {
		switch key {
		case "y":
			cf := m.confirm
			m.confirm = nil
			return m.runConfirmed(cf)
		case "n", "esc":
			m.confirm = nil
			m.status = "cancelled"
		}
		return m, nil
	}

	if m.filtering {
		switch key {
		case "esc":
			m.filtering, m.filter = false, ""
		case "enter":
			m.filtering = false
		case "backspace":
			if len(m.filter) > 0 {
				m.filter = m.filter[:len(m.filter)-1]
			}
		default:
			if len(key) == 1 && key[0] >= 0x20 && key[0] < 0x7f {
				m.filter += key
			}
		}
		m.clampSelection()
		return m, nil
	}

	switch key {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "?":
		m.showHelp = !m.showHelp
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
		m.moveSelection(-1)
	case "down", "j":
		m.moveSelection(1)
	case "pgup":
		m.moveSelection(-m.pageSize())
	case "pgdown":
		m.moveSelection(m.pageSize())
	case "g":
		m.moveSelection(-1 << 20)
	case "G":
		m.moveSelection(1 << 20)
	case "/":
		m.filtering, m.filter = true, ""
	case "esc":
		m.filter = ""
		m.drawer = nil
		m.status = ""
		m.clampSelection()
	case "s":
		m.nextSort()
		m.clampSelection()
	case "S":
		st := m.state()
		st.reverse = !st.reverse
	case "t":
		if m.tab == tabProcesses {
			m.procs.flat = !m.procs.flat
		}
	case "m":
		if m.tab == tabProcesses {
			m.procs.merged = !m.procs.merged
		}
	case "h", "left":
		if m.tab == tabPerformance && m.devSel > 0 {
			m.devSel--
		}
	case "l", "right":
		if m.tab == tabPerformance && m.devSel < len(m.devices())-1 {
			m.devSel++
		}
	case "enter":
		return m.handleEnter()
	case "x", "X":
		return m.handleSignal(key)
	case "u", "d", "r", "e", "D":
		if m.tab == tabServices {
			return m.handleServiceAction(key)
		}
	}
	return m, nil
}

// handleEnter expands an app, opens a service drawer, or toggles a tree node.
func (m Model) handleEnter() (tea.Model, tea.Cmd) {
	switch m.tab {
	case tabApps:
		r, ok := m.selectedRow()
		if !ok {
			return m, nil
		}
		m.apps.expanded[r.key] = !m.apps.expanded[r.key]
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
		if m.procs.flat {
			return m, nil
		}
		r, ok := m.selectedRow()
		if !ok {
			return m, nil
		}
		m.procs.expanded[r.key] = !m.procs.expanded[r.key]
		return m, nil
	}
	return m, nil
}

// handleSignal asks for confirmation before sending SIGTERM/SIGKILL.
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
		if _, ok := m.appByKey(r.key); !ok {
			return m, nil
		}
		m.confirm = &confirmation{question: fmt.Sprintf("%s every primary process of %s?", label, r.key),
			action: "kill-app:" + sig, name: r.key, pid: 0}
		return m, nil
	}
	pid, err := parsePID(r.key)
	if err != nil {
		return m, nil
	}
	m.confirm = &confirmation{question: fmt.Sprintf("%s pid %d (%s)?", label, pid, r.cells[0]),
		action: "kill:" + sig, name: r.key, pid: pid}
	return m, nil
}

// handleServiceAction asks for confirmation before a unit action.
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

// runConfirmed executes a confirmed action inside a Cmd.
func (m Model) runConfirmed(cf *confirmation) (tea.Model, tea.Cmd) {
	// Guard the callback this action is about to use: a partial Actions struct
	// must produce a message, never a nil call inside a Cmd goroutine.
	switch {
	case strings.HasPrefix(cf.action, "kill-app:"):
		sig := strings.TrimPrefix(cf.action, "kill-app:")
		app, ok := m.appByKey(cf.name)
		if !ok {
			return m, nil
		}
		kill := m.opts.Actions.Kill
		if kill == nil {
			m.status = "actions unavailable"
			return m, nil
		}
		pids := append([]uint32(nil), app.Primary...)
		return m, func() tea.Msg {
			var firstErr error
			for _, pid := range pids {
				if err := kill(pid, sig); err != nil && firstErr == nil {
					firstErr = err
				}
			}
			return ActionMsg{Verb: "SIG" + sig, Name: cf.name, Err: firstErr}
		}
	case strings.HasPrefix(cf.action, "kill:"):
		sig := strings.TrimPrefix(cf.action, "kill:")
		kill := m.opts.Actions.Kill
		if kill == nil {
			m.status = "actions unavailable"
			return m, nil
		}
		pid := cf.pid
		return m, func() tea.Msg {
			return ActionMsg{Verb: "SIG" + sig, Name: fmt.Sprintf("%d", pid), Err: kill(pid, sig)}
		}
	case strings.HasPrefix(cf.action, "service:"):
		action := strings.TrimPrefix(cf.action, "service:")
		do := m.opts.Actions.Service
		if do == nil {
			m.status = "actions unavailable"
			return m, nil
		}
		svc := cf.svc
		return m, func() tea.Msg {
			return ActionMsg{Verb: action, Name: svc.Name, Err: do(svc, action)}
		}
	}
	return m, nil
}

// helpLine renders the context-sensitive key hints.
func (m Model) helpLine() string {
	if m.showHelp {
		return "1-4 tabs · j/k move · / filter · s sort · S reverse · t tree/flat · m merged · x/X signal · u d r e D services · ? close help · q quit"
	}
	switch m.tab {
	case tabPerformance:
		return "1-4 tabs · h/l device · j/k · / filter · ? help · q quit"
	case tabApps:
		return "1-4 tabs · enter expand · s sort · S reverse · x TERM · X KILL · / filter · ? help · q quit"
	case tabProcesses:
		return "1-4 tabs · t flat/tree · m merged · s sort · x TERM · X KILL · / filter · ? help · q quit"
	default:
		return "1-4 tabs · enter logs · u start · d stop · r restart · e enable · D disable · / filter · ? help · q quit"
	}
}

func parsePID(s string) (uint32, error) {
	var v uint64
	if s == "" {
		return 0, fmt.Errorf("empty pid")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("bad pid %q", s)
		}
		v = v*10 + uint64(s[i]-'0')
	}
	return uint32(v), nil
}

// appByKey finds the app row key (<id>) in the current table.
func (m Model) appByKey(key string) (models.App, bool) {
	for _, a := range m.table.Apps {
		if a.ID == key {
			return a, true
		}
	}
	return models.App{}, false
}

// serviceByKey resolves a service row key to the unit.
func (m Model) serviceByKey(key string) (models.Service, bool) {
	for _, s := range m.svcs {
		if fmt.Sprintf("%d", s.ID) == key {
			return s, true
		}
	}
	return models.Service{}, false
}
