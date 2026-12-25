package tui

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func pressAndRun(t *testing.T, m Model, key string) Model {
	t.Helper()
	next, cmd := m.handleKeyString(key)
	nm := next.(Model)
	if cmd != nil {
		if msg := cmd(); msg != nil {
			after, _ := nm.Update(msg)
			nm = after.(Model)
		}
	}
	return nm
}

// TestOverviewStateJSONRoundTripAndDefaults covers serializing all fields,
// missing files, corrupt JSON, and partial files falling back to defaults.
func TestOverviewStateJSONRoundTripAndDefaults(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.json")
	if _, ok, err := LoadOverviewState(missing, time.Second); err != nil || ok {
		t.Fatalf("missing file returned ok=%v err=%v", ok, err)
	}

	want := OverviewState{
		Active: true,
		Config: OverviewConfig{
			Preset:       PresetCustom,
			CardOrder:    []string{"gpu:0000:43:00.0", "cpu", "mem", "gpu:0000:01:00.0"},
			CardHidden:   map[string]bool{"gpu:0000:63:00.0": true},
			Columns:      ColumnsThree,
			Interval:     500 * time.Millisecond,
			ShowSpark:    false,
			TopProcs:     3,
			ShowMeta:     false,
			PerCore:      PerCoreCompact,
			ShowKernel:   false,
			ShowMemState: false,
			ShowSwapZram: false,
			ShowGPUSens:  false,
			ShowGPUExtra: false,
		},
	}

	path := filepath.Join(dir, "nested", "overview.json")
	if err := WriteOverviewState(path, want); err != nil {
		t.Fatalf("WriteOverviewState: %v", err)
	}
	got, ok, err := LoadOverviewState(path, time.Second)
	if err != nil || !ok {
		t.Fatalf("LoadOverviewState: ok=%v err=%v", ok, err)
	}
	if got.Active != want.Active ||
		got.Config.Preset != want.Config.Preset ||
		strings.Join(got.Config.CardOrder, ",") != strings.Join(want.Config.CardOrder, ",") ||
		!got.Config.CardHidden["gpu:0000:63:00.0"] ||
		got.Config.Columns != want.Config.Columns ||
		got.Config.Interval != want.Config.Interval ||
		got.Config.ShowSpark != want.Config.ShowSpark ||
		got.Config.TopProcs != want.Config.TopProcs ||
		got.Config.ShowMeta != want.Config.ShowMeta ||
		got.Config.PerCore != want.Config.PerCore ||
		got.Config.ShowKernel != want.Config.ShowKernel ||
		got.Config.ShowMemState != want.Config.ShowMemState ||
		got.Config.ShowSwapZram != want.Config.ShowSwapZram ||
		got.Config.ShowGPUSens != want.Config.ShowGPUSens ||
		got.Config.ShowGPUExtra != want.Config.ShowGPUExtra {
		t.Fatalf("round-trip mismatch:\n got: %+v\nwant: %+v", got, want)
	}

	// Corrupt JSON returns an error cleanly.
	corrupt := filepath.Join(dir, "corrupt.json")
	if err := os.WriteFile(corrupt, []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadOverviewState(corrupt, time.Second); err == nil {
		t.Fatal("corrupt JSON must return an error")
	}

	// Partial JSON (only preset and overview_active) applies preset and defaults.
	partial := filepath.Join(dir, "partial.json")
	if err := os.WriteFile(partial, []byte(`{"version":1,"overview_active":true,"preset":"clean"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	pState, ok, err := LoadOverviewState(partial, 2*time.Second)
	if err != nil || !ok {
		t.Fatalf("partial load failed: ok=%v err=%v", ok, err)
	}
	if !pState.Active || pState.Config.Preset != PresetClean || pState.Config.TopProcs != 0 ||
		pState.Config.ShowMeta || pState.Config.ShowMemState || pState.Config.Interval != 2*time.Second {
		t.Fatalf("partial state mismatch: %+v", pState)
	}
}

// TestOverviewStoreOrderingAndConcurrency verifies out-of-order async saves
// cannot clobber newer state and concurrent writes stay atomic under -race.
func TestOverviewStoreOrderingAndConcurrency(t *testing.T) {
	path := filepath.Join(t.TempDir(), "overview.json")
	store := NewOverviewStore(path)

	newer := OverviewState{Active: true, Config: DefaultOverviewConfig(time.Second)}
	newer.Config.Columns = ColumnsThree
	older := OverviewState{Active: false, Config: DefaultOverviewConfig(time.Second)}
	older.Config.Columns = ColumnsOne

	if err := store.Save(5, newer); err != nil {
		t.Fatalf("Save(5): %v", err)
	}
	if err := store.Save(3, older); err != nil {
		t.Fatalf("Save(3): %v", err)
	}
	loaded, ok, err := LoadOverviewState(path, time.Second)
	if err != nil || !ok {
		t.Fatalf("LoadOverviewState: ok=%v err=%v", ok, err)
	}
	if !loaded.Active || loaded.Config.Columns != ColumnsThree {
		t.Fatalf("stale write overwrote newer state: %+v", loaded)
	}

	var wg sync.WaitGroup
	for i := uint64(6); i < 20; i++ {
		wg.Go(func() {
			s := OverviewState{Active: true, Config: DefaultOverviewConfig(time.Second)}
			s.Config.TopProcs = 5
			_ = store.Save(i, s)
		})
	}
	wg.Wait()

	final := OverviewState{Active: true, Config: DefaultOverviewConfig(500 * time.Millisecond)}
	final.Config.ApplyPreset(PresetVertical)
	if err := store.Flush(final); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	loaded, ok, err = LoadOverviewState(path, time.Second)
	if err != nil || !ok {
		t.Fatalf("LoadOverviewState after Flush: ok=%v err=%v", ok, err)
	}
	if loaded.Config.Preset != PresetVertical || loaded.Config.Columns != ColumnsOne ||
		loaded.Config.Interval != 500*time.Millisecond {
		t.Fatalf("Flush state mismatch: %+v", loaded)
	}
}

// TestOverviewPersistsAcrossRestart simulates editing the layout in one mcmon
// session, restarting into a fresh Model loaded from overview.json, verifying
// Overview mode and customizations restore (including ProcNeeded=false for
// TopProcs=0), and verifying reset (r) and Detail mode persist too.
func TestOverviewPersistsAcrossRestart(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	path := filepath.Join(t.TempDir(), "overview.json")
	s := synthetic()

	newSession := func(initial *OverviewState, procNeed, gpuProcsNeed *atomic.Bool) Model {
		store := NewOverviewStore(path)
		m := New(Options{
			Hostname:        hostname,
			Interval:        time.Second,
			InitialOverview: initial,
			Actions:         Actions{SaveOverview: store.Save},
			ProcNeeded:      procNeed,
			GPUProcsNeeded:  gpuProcsNeed,
		})
		m.width, m.height = 120, 45
		m.cpu, m.mem, m.disks, m.nets, m.gpus = s.cpu, s.mem, s.disks, s.nets, s.gpus
		m.table, m.svcs = s.table, s.svcs
		m.uptime = s.cpu.UptimeSeconds
		for range 20 {
			m.pushRings("cpu", "mem", "disk", "net", "gpu")
		}
		return m
	}

	// Session 1: open Overview, enter edit mode, swap CPU & Memory, hide GPU 1,
	// switch to Clean preset (TopProcs=0), change interval to 2s.
	var p1, g1 atomic.Bool
	m1 := newSession(nil, &p1, &g1)
	if m1.OverviewDirty() {
		t.Fatal("fresh unmodified model must not be dirty")
	}
	m1 = pressAndRun(t, m1, "o")     // enter Overview
	m1 = pressAndRun(t, m1, "e")     // enter Edit mode
	m1 = pressAndRun(t, m1, "L")     // swap CPU and Memory -> [mem, cpu, gpu0, gpu1, gpu2]
	m1 = pressAndRun(t, m1, "j")     // move to GPU 1 (index 3)
	m1 = pressAndRun(t, m1, "x")     // hide GPU 1
	m1 = pressAndRun(t, m1, "v")     // apply Clean preset (TopProcs=0, preserves hidden GPU 1 & order)
	m1 = pressAndRun(t, m1, "c")     // open Customize overlay
	m1 = pressAndRun(t, m1, "l")     // Metrics
	m1 = pressAndRun(t, m1, "l")     // Layout
	m1 = pressAndRun(t, m1, "j")     // Grid columns
	m1 = pressAndRun(t, m1, "j")     // Refresh interval
	m1 = pressAndRun(t, m1, "space") // 1s -> 2s
	if !m1.OverviewDirty() {
		t.Fatal("edited model must report OverviewDirty() == true")
	}

	// Simulate restart: load overview.json into a brand-new Model.
	loaded, ok, err := LoadOverviewState(path, time.Second)
	if err != nil || !ok {
		t.Fatalf("LoadOverviewState after session 1: ok=%v err=%v", ok, err)
	}
	var p2, g2 atomic.Bool
	m2 := newSession(&loaded, &p2, &g2)

	if !m2.overview {
		t.Fatal("restarted model did not reopen in Overview mode")
	}
	if m2.ovCfg.Preset != PresetClean || m2.ovCfg.TopProcs != 0 || m2.currentInterval() != 2*time.Second {
		t.Fatalf("restarted config mismatch: %+v", m2.ovCfg)
	}
	if p2.Load() || g2.Load() {
		t.Fatalf("restarted Overview with TopProcs=0 must set ProcNeeded/GPUProcsNeeded=false: proc=%v gpu=%v",
			p2.Load(), g2.Load())
	}
	gotCards := cardKeys(m2.overviewCards())
	wantCards := []string{"mem", "cpu", "gpu:0000:01:00.0", "gpu:0000:63:00.0"}
	if strings.Join(gotCards, ",") != strings.Join(wantCards, ",") {
		t.Fatalf("restarted visible cards = %v, want %v", gotCards, wantCards)
	}

	// Session 2: toggle back to Detail view (o) and verify restart opens in Detail
	// while retaining customized Overview layout when pressing o.
	m2 = pressAndRun(t, m2, "o")
	loaded2, ok, err := LoadOverviewState(path, time.Second)
	if err != nil || !ok {
		t.Fatalf("LoadOverviewState after leaving Overview: ok=%v err=%v", ok, err)
	}
	var p3, g3 atomic.Bool
	m3 := newSession(&loaded2, &p3, &g3)
	if m3.overview {
		t.Fatal("restarted model should start in Detail after quitting from Detail")
	}
	if strings.Join(cardKeys(m3.overviewCards()), ",") != strings.Join(wantCards, ",") {
		t.Fatalf("saved Overview card order lost when starting in Detail: %v", cardKeys(m3.overviewCards()))
	}

	// Session 3: reset via Overview edit mode (r) and verify restart restores full defaults.
	m3 = pressAndRun(t, m3, "o")
	m3 = pressAndRun(t, m3, "e")
	m3 = pressAndRun(t, m3, "r")
	loaded3, ok, err := LoadOverviewState(path, time.Second)
	if err != nil || !ok {
		t.Fatalf("LoadOverviewState after reset: ok=%v err=%v", ok, err)
	}
	var p4, g4 atomic.Bool
	m4 := newSession(&loaded3, &p4, &g4)
	if m4.ovCfg.Preset != PresetFull || len(m4.overviewCards()) != 5 || m4.currentInterval() != time.Second {
		t.Fatalf("reset state did not persist cleanly across restart: %+v cards=%d", m4.ovCfg, len(m4.overviewCards()))
	}
}

// TestOverviewConfigPathXDG checks XDG_CONFIG_HOME handling and fallback.
func TestOverviewConfigPathXDG(t *testing.T) {
	xdg := filepath.Join(t.TempDir(), "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err := OverviewConfigPath()
	if err != nil {
		t.Fatalf("OverviewConfigPath: %v", err)
	}
	want := filepath.Join(xdg, "mcmon", "overview.json")
	if got != want {
		t.Fatalf("OverviewConfigPath = %q, want %q", got, want)
	}

	// Relative XDG_CONFIG_HOME must be ignored per XDG Base Directory spec.
	home := filepath.Join(t.TempDir(), "home")
	t.Setenv("XDG_CONFIG_HOME", "relative/path")
	t.Setenv("HOME", home)
	got, err = OverviewConfigPath()
	if err != nil {
		t.Fatalf("OverviewConfigPath fallback: %v", err)
	}
	want = filepath.Join(home, ".config", "mcmon", "overview.json")
	if got != want {
		t.Fatalf("OverviewConfigPath fallback = %q, want %q", got, want)
	}
}
