package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const overviewStateVersion = 1

// OverviewState is the persisted Overview layout configuration and active mode
// saved across interactive TUI restarts.
type OverviewState struct {
	Active bool
	Config OverviewConfig
}

type overviewStateJSON struct {
	Version      int      `json:"version"`
	Active       bool     `json:"overview_active"`
	Preset       string   `json:"preset,omitempty"`
	CardOrder    []string `json:"card_order,omitempty"`
	HiddenCards  []string `json:"hidden_cards,omitempty"`
	Columns      string   `json:"columns,omitempty"`
	Interval     string   `json:"interval,omitempty"`
	ShowSpark    *bool    `json:"show_spark,omitempty"`
	TopProcs     *int     `json:"top_procs,omitempty"`
	ShowMeta     *bool    `json:"show_meta,omitempty"`
	PerCore      string   `json:"per_core,omitempty"`
	ShowKernel   *bool    `json:"show_kernel,omitempty"`
	ShowMemState *bool    `json:"show_mem_state,omitempty"`
	ShowSwapZram *bool    `json:"show_swap_zram,omitempty"`
	ShowGPUSens  *bool    `json:"show_gpu_sensors,omitempty"`
	ShowGPUExtra *bool    `json:"show_gpu_extra,omitempty"`
}

// OverviewConfigPath returns the per-user Overview config file path following
// the XDG Base Directory specification ($XDG_CONFIG_HOME/mcmon/overview.json,
// falling back to $HOME/.config/mcmon/overview.json).
func OverviewConfigPath() (string, error) {
	if dir := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); dir != "" && filepath.IsAbs(dir) {
		return filepath.Join(dir, "mcmon", "overview.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", fmt.Errorf("resolve home directory: %w", err)
	}
	return filepath.Join(home, ".config", "mcmon", "overview.json"), nil
}

// MarshalOverviewState encodes state as indented, human-readable JSON.
func MarshalOverviewState(state OverviewState) ([]byte, error) {
	c := state.Config
	var hidden []string
	for k, v := range c.CardHidden {
		if v {
			hidden = append(hidden, k)
		}
	}
	slices.Sort(hidden)

	intervalStr := ""
	if c.Interval > 0 {
		intervalStr = c.Interval.String()
	}
	topProcs := c.TopProcs
	doc := overviewStateJSON{
		Version:      overviewStateVersion,
		Active:       state.Active,
		Preset:       strings.ToLower(c.Preset.String()),
		CardOrder:    slices.Clone(c.CardOrder),
		HiddenCards:  hidden,
		Columns:      strings.ToLower(c.Columns.String()),
		Interval:     intervalStr,
		ShowSpark:    &c.ShowSpark,
		TopProcs:     &topProcs,
		ShowMeta:     &c.ShowMeta,
		PerCore:      strings.ToLower(c.PerCore.String()),
		ShowKernel:   &c.ShowKernel,
		ShowMemState: &c.ShowMemState,
		ShowSwapZram: &c.ShowSwapZram,
		ShowGPUSens:  &c.ShowGPUSens,
		ShowGPUExtra: &c.ShowGPUExtra,
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// UnmarshalOverviewState decodes a persisted OverviewState JSON document,
// falling back to DefaultOverviewConfig(baseInterval) for any omitted or
// unrecognized fields.
func UnmarshalOverviewState(data []byte, baseInterval time.Duration) (OverviewState, error) {
	var doc overviewStateJSON
	if err := json.Unmarshal(data, &doc); err != nil {
		return OverviewState{}, err
	}
	cfg := DefaultOverviewConfig(baseInterval)
	if p, ok := parseOverviewPreset(doc.Preset); ok {
		if p != PresetCustom {
			cfg.ApplyPreset(p)
		}
		cfg.Preset = p
	}
	if len(doc.CardOrder) > 0 {
		cfg.CardOrder = slices.Clone(doc.CardOrder)
	}
	if len(doc.HiddenCards) > 0 {
		cfg.CardHidden = make(map[string]bool, len(doc.HiddenCards))
		for _, k := range doc.HiddenCards {
			if k != "" {
				cfg.CardHidden[k] = true
			}
		}
	}
	if col, ok := parseOverviewColumns(doc.Columns); ok {
		cfg.Columns = col
	}
	if doc.Interval != "" {
		if d, err := time.ParseDuration(doc.Interval); err == nil && d > 0 {
			cfg.Interval = d
		}
	}
	if doc.ShowSpark != nil {
		cfg.ShowSpark = *doc.ShowSpark
	}
	if doc.TopProcs != nil {
		cfg.TopProcs = sanitizeTopProcs(*doc.TopProcs)
	}
	if doc.ShowMeta != nil {
		cfg.ShowMeta = *doc.ShowMeta
	}
	if pc, ok := parsePerCoreMode(doc.PerCore); ok {
		cfg.PerCore = pc
	}
	if doc.ShowKernel != nil {
		cfg.ShowKernel = *doc.ShowKernel
	}
	if doc.ShowMemState != nil {
		cfg.ShowMemState = *doc.ShowMemState
	}
	if doc.ShowSwapZram != nil {
		cfg.ShowSwapZram = *doc.ShowSwapZram
	}
	if doc.ShowGPUSens != nil {
		cfg.ShowGPUSens = *doc.ShowGPUSens
	}
	if doc.ShowGPUExtra != nil {
		cfg.ShowGPUExtra = *doc.ShowGPUExtra
	}
	return OverviewState{Active: doc.Active, Config: cfg}, nil
}

func parseOverviewPreset(s string) (OverviewPreset, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "full":
		return PresetFull, true
	case "clean":
		return PresetClean, true
	case "compact":
		return PresetCompact, true
	case "vertical":
		return PresetVertical, true
	case "custom":
		return PresetCustom, true
	default:
		return PresetFull, false
	}
}

func parseOverviewColumns(s string) (OverviewColumns, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "auto":
		return ColumnsAuto, true
	case "1":
		return ColumnsOne, true
	case "2":
		return ColumnsTwo, true
	case "3":
		return ColumnsThree, true
	default:
		return ColumnsAuto, false
	}
}

func parsePerCoreMode(s string) (PerCoreMode, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "full":
		return PerCoreFull, true
	case "compact":
		return PerCoreCompact, true
	case "off":
		return PerCoreOff, true
	default:
		return PerCoreFull, false
	}
}

func sanitizeTopProcs(n int) int {
	if slices.Contains(overviewTopProcOptions, n) {
		return n
	}
	if n <= 0 {
		return 0
	}
	return defaultOverviewTopProcs
}

// LoadOverviewState reads path if it exists. Missing files return
// (OverviewState{}, false, nil) so first-time runs start cleanly on defaults.
func LoadOverviewState(path string, baseInterval time.Duration) (OverviewState, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return OverviewState{}, false, nil
		}
		return OverviewState{}, false, err
	}
	state, err := UnmarshalOverviewState(data, baseInterval)
	if err != nil {
		return OverviewState{}, false, err
	}
	return state, true, nil
}

// WriteOverviewState atomically writes state to path, creating parent
// directories when absent.
func WriteOverviewState(path string, state OverviewState) error {
	data, err := MarshalOverviewState(state)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".overview-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// OverviewStore serializes asynchronous Overview state saves to one file path
// and drops stale out-of-order writes from earlier tea.Cmd goroutines.
type OverviewStore struct {
	path    string
	mu      sync.Mutex
	lastSeq uint64
}

// NewOverviewStore creates a store writing to path.
func NewOverviewStore(path string) *OverviewStore {
	return &OverviewStore{path: path}
}

// Save persists state if seq is newer than the last written sequence number.
func (s *OverviewStore) Save(seq uint64, state OverviewState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seq < s.lastSeq {
		return nil
	}
	if err := WriteOverviewState(s.path, state); err != nil {
		return err
	}
	s.lastSeq = seq
	return nil
}

// Flush unconditionally persists the final state on shutdown.
func (s *OverviewStore) Flush(state OverviewState) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := WriteOverviewState(s.path, state); err != nil {
		return err
	}
	s.lastSeq = ^uint64(0)
	return nil
}
