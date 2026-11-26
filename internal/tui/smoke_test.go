package tui

import (
	"io"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// TestProgramSmoke runs the real Bubble Tea program with scripted input and a
// discarded output, proving that Init/Update/View wire up and that "q" quits.
func TestProgramSmoke(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	m := New(Options{Hostname: hostname, Interval: time.Second})
	m.width, m.height = 80, 24
	p := tea.NewProgram(m,
		tea.WithInput(strings.NewReader("2q")),
		tea.WithOutput(io.Discard),
	)
	done := make(chan error, 1)
	go func() { _, err := p.Run(); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("program: %v", err)
		}
	case <-time.After(5 * time.Second):
		p.Quit()
		t.Fatal("program did not exit after q")
	}
}
