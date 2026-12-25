package tui

import (
	"testing"
	"time"
)

func newBenchModel(b *testing.B, h int) Model {
	b.Helper()
	b.Setenv("NO_COLOR", "1")
	s := synthetic()
	m := New(Options{Hostname: hostname, Interval: time.Second})
	m.width, m.height = 120, h
	m.cpu, m.mem, m.disks, m.nets, m.gpus = s.cpu, s.mem, s.disks, s.nets, s.gpus
	m.table, m.svcs = s.table, s.svcs
	m.uptime = s.cpu.UptimeSeconds
	for range 30 {
		m.pushRings("cpu", "mem", "disk", "net", "gpu")
	}
	m.clampSelection()
	return m
}

// BenchmarkViewPerformance measures a live Performance-tab update + View tick.
func BenchmarkViewPerformance(b *testing.B) {
	m := newBenchModel(b, 40)
	snap := m.cpu
	t0 := time.Unix(1000, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		snap.UtilizationPct = float64(20 + i%60)
		next, _ := m.Update(CPUMsg{Snap: snap, At: t0.Add(time.Duration(i) * time.Second)})
		m = next.(Model)
		_ = m.View()
	}
}

// BenchmarkViewOverview measures a live Overview-mode update + View tick.
func BenchmarkViewOverview(b *testing.B) {
	m := newBenchModel(b, 50)
	next, _ := m.handleKeyString("o")
	m = next.(Model)
	snap := m.cpu
	t0 := time.Unix(1000, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		snap.UtilizationPct = float64(20 + i%60)
		next, _ := m.Update(CPUMsg{Snap: snap, At: t0.Add(time.Duration(i) * time.Second)})
		m = next.(Model)
		_ = m.View()
	}
}

// BenchmarkViewOverviewScroll measures scrolling Overview without new telemetry.
func BenchmarkViewOverviewScroll(b *testing.B) {
	m := newBenchModel(b, 30)
	next, _ := m.handleKeyString("o")
	m = next.(Model)
	_ = m.View()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		key := "j"
		if i%2 == 1 {
			key = "k"
		}
		next, _ := m.handleKeyString(key)
		m = next.(Model)
		_ = m.View()
	}
}

// BenchmarkViewPaused measures Bubble Tea Update + View when paused and
// background telemetry messages continue arriving.
func BenchmarkViewPaused(b *testing.B) {
	m := newBenchModel(b, 40)
	next, _ := m.handleKeyString("p")
	m = next.(Model)
	_ = m.View()
	snap := m.cpu
	t0 := time.Unix(1000, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		next, _ := m.Update(CPUMsg{Snap: snap, At: t0.Add(time.Duration(i) * time.Second)})
		m = next.(Model)
		_ = m.View()
	}
}

// BenchmarkViewOffTabUpdate measures Bubble Tea Update + View on the Processes
// tab when an unrelated domain (CPU) ticks.
func BenchmarkViewOffTabUpdate(b *testing.B) {
	m := newBenchModel(b, 40)
	next, _ := m.handleKeyString("3")
	m = next.(Model)
	_ = m.View()
	snap := m.cpu
	t0 := time.Unix(1000, 0)

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		snap.UtilizationPct = float64(20 + i%60)
		next, _ := m.Update(CPUMsg{Snap: snap, At: t0.Add(time.Duration(i) * time.Second)})
		m = next.(Model)
		_ = m.View()
	}
}
