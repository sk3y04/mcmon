// Package tui is the Bubble Tea v2 front-end. It never reads /proc or /sys.
package tui

import (
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/example/mcmon/internal/collectors"
	"github.com/example/mcmon/internal/models"
)

// Msg types: one per domain. They wrap collectors.Update so the TUI can show
// warnings next to the data.
type (
	CPUMsg  collectors.Update[models.CPUSnapshot]
	MemMsg  collectors.Update[models.MemorySnapshot]
	ProcMsg collectors.Update[models.ProcessTable]
)

// Feeds groups the channels created in main().
type Feeds struct {
	CPU  chan collectors.Update[models.CPUSnapshot]
	Mem  chan collectors.Update[models.MemorySnapshot]
	Proc chan collectors.Update[models.ProcessTable]
}

// wait returns a Cmd that blocks (in Bubble Tea's own goroutine) until the next
// update arrives, converts it to a tea.Msg, and is re-armed by Update.
func wait[T any, M tea.Msg](ch <-chan collectors.Update[T], conv func(collectors.Update[T]) M) tea.Cmd {
	return func() tea.Msg { return conv(<-ch) }
}

// Model is the root model.
type Model struct {
	feeds  Feeds
	cpu    models.CPUSnapshot
	width  int
	height int
	tab    int
}

// New builds the root model.
func New(f Feeds) Model { return Model{feeds: f} }

// Init arms one waiter per feed.
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		wait(m.feeds.CPU, func(u collectors.Update[models.CPUSnapshot]) tea.Msg { return CPUMsg(u) }),
	)
}

// Update handles input and data.
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			return m, tea.Quit
		case "tab":
			m.tab = (m.tab + 1) % 3
		}
	case CPUMsg:
		m.cpu = msg.Snap
		return m, wait(m.feeds.CPU, func(u collectors.Update[models.CPUSnapshot]) tea.Msg { return CPUMsg(u) })
	}
	return m, nil
}

// View renders. In Bubble Tea v2 View returns tea.View and screen options are
// declared on it.
func (m Model) View() tea.View {
	s := lipgloss.NewStyle().Bold(true).Render("mcmon") + "\n"
	v := tea.NewView(s)
	v.AltScreen = true
	return v
}
