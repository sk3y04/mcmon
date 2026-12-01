// Package service implements the systemd services collector of spec 1.12.
//
// The D-Bus surface sits behind the systemdAPI interface so the listing
// algorithm, the property cache and the signal handling are testable with a
// fake bus; real.go binds it to godbus.
package service

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/example/mcmon/internal/models"
)

// ErrPermission is returned when polkit refuses an action (or no agent is
// available). The TUI renders "needs polkit agent or root".
var ErrPermission = errors.New("needs polkit agent or root")

// signalKind distinguishes the D-Bus signals the collector cares about.
type signalKind int

const (
	signalProps signalKind = iota
	signalReload
	// signalReconcile forces a full re-list AND property re-read. It is
	// emitted when the signal channel overflowed (a PropertiesChanged was
	// dropped), so the lost update is recovered instead of staying stale
	// until the next daemon-reload.
	signalReconcile
	// signalUnitChurn marks a unit load/unload (UnitNew/UnitRemoved). It
	// schedules a re-list on the NEXT poll but does not kick an immediate
	// refresh: on a desktop host transient scopes churn constantly, and a
	// full re-list per signal would cost more than the domain itself.
	signalUnitChurn
)

// busSignal is one D-Bus signal, already decoded and detached from godbus.
type busSignal struct {
	Kind    signalKind
	Path    string
	Changed map[string]string // property -> stringified value
}

// unitFileInfo is one entry of Manager.ListUnitFiles.
type unitFileInfo struct {
	Path  string
	State string
}

// unitInfo is one row of Manager.ListUnits[ByNames].
type unitInfo struct {
	Name          string
	Description   string
	LoadState     string
	ActiveState   string
	SubState      string
	Following     string
	ObjectPath    string
	JobID         uint32
	JobType       string
	JobObjectPath string
}

// unitProps are the properties the collector tracks per unit.
type unitProps struct {
	ActiveState string
	MainPID     uint32
	User        string
	Group       string
}

// systemdAPI is the Manager surface plus the property reads. A fake
// implementation is used in tests.
type systemdAPI interface {
	// Subscribe adds the match rules for UnitFilesChanged/Reloading.
	Subscribe() error
	ListUnitFiles() ([]unitFileInfo, error)
	ListUnitsByNames(names []string) ([]unitInfo, error)
	ListUnits() ([]unitInfo, error)
	UnitProps(objectPath string) (unitProps, error)
	// AddUnitMatch subscribes to PropertiesChanged for one unit path.
	AddUnitMatch(objectPath string) error
	Call(ctx context.Context, action Action, name string) error
	Signals() <-chan busSignal
	Close() error
}

// Options configures the collector.
type Options struct {
	ProcRoot string
	SysRoot  string
	// NoSessionBus disables the user-bus backend (tests, headless hosts).
	NoSessionBus bool
}

// backend is one D-Bus connection (system or user).
type backend struct {
	api   systemdAPI
	scope models.ServiceScope
	busID string // "system-bus" / "user-bus"

	cache      map[string]*models.Service
	unitFiles  map[string]unitFileInfo
	matched    map[string]bool
	subscribed bool
	full       bool
	// reconcileProps makes the next fullRefresh re-read properties of cached
	// units too (overflow recovery / periodic backstop), not just new ones.
	reconcileProps bool
	initialised    bool
	lastFull       time.Time
	warnings       []string
	warned         map[string]bool
	onReload       func()
}

// systemdCollector lists units from every available backend.
type systemdCollector struct {
	backends []*backend
	openrc   *openrcBackend
	changes  chan struct{}
	warnings []string
	warned   map[string]bool
	mu       sync.Mutex
}

// NewSystemd connects to the system bus and, when available, the user bus.
// Both are best-effort: a missing bus degrades to a warning, never an error.
func NewSystemd(o Options) Collector {
	sysRoot := o.SysRoot
	if sysRoot == "" {
		sysRoot = "/sys"
	}
	c := newCollector()
	sysErr := error(nil)
	if api, err := newSystemBus(o); err == nil {
		c.addBackend(&backend{api: api, scope: models.ScopeSystem, busID: "system-bus"})
	} else {
		sysErr = err
		c.warn("systemd: system bus: %v", err)
	}
	if !o.NoSessionBus {
		if api, err := newSessionBus(o); err == nil {
			c.addBackend(&backend{api: api, scope: models.ScopeUser, busID: "user-bus"})
		} else if sysErr != nil {
			c.warn("systemd: session bus: %v", err)
		}
	}
	if len(c.backends) == 0 {
		// No systemd at all: try OpenRC, else report the domain as unavailable.
		if rc, ok := newOpenRC(sysRoot); ok {
			c.openrc = rc
		} else {
			c.warn("services: unavailable (no systemd bus, no OpenRC)")
		}
	}
	return c
}

// newCollector builds an empty collector (used by tests).
func newCollector() *systemdCollector {
	return &systemdCollector{changes: make(chan struct{}, 1), warned: map[string]bool{}}
}

func (c *systemdCollector) addBackend(b *backend) {
	b.cache = map[string]*models.Service{}
	b.unitFiles = map[string]unitFileInfo{}
	b.matched = map[string]bool{}
	b.warned = map[string]bool{}
	b.onReload = c.signalChange
	c.backends = append(c.backends, b)
}

func (c *systemdCollector) warn(format string, args ...any) {
	c.mu.Lock()
	c.warnings = append(c.warnings, fmt.Sprintf(format, args...))
	c.mu.Unlock()
}

// Name implements collectors.Collector.
func (*systemdCollector) Name() string { return "service" }

// TakeWarnings implements collectors.Warner.
func (c *systemdCollector) TakeWarnings() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	w := c.warnings
	for _, b := range c.backends {
		w = append(w, b.warnings...)
		b.warnings = nil
	}
	if c.openrc != nil {
		w = append(w, c.openrc.warnings...)
		c.openrc.warnings = nil
	}
	c.warnings = nil
	return w
}

// Changes fires when a reload signal asked for an earlier refresh.
func (c *systemdCollector) Changes() <-chan struct{} { return c.changes }

func (c *systemdCollector) signalChange() {
	select {
	case c.changes <- struct{}{}:
	default:
	}
}

// Start wires subscriptions for every backend. main() calls it once.
func (c *systemdCollector) Start() {
	for _, b := range c.backends {
		if err := b.api.Subscribe(); err != nil {
			c.warn("systemd: Subscribe failed on %s: %v", b.busID, err)
			b.subscribed = false
			continue
		}
		b.subscribed = true
	}
}

// Collect returns every unit of every backend, sorted by scope then name.
func (c *systemdCollector) Collect(ctx context.Context, now time.Time) ([]models.Service, error) {
	var out []models.Service
	for _, b := range c.backends {
		if ctx.Err() != nil {
			break
		}
		out = append(out, b.refresh(ctx, now)...)
	}
	if c.openrc != nil {
		out = append(out, c.openrc.refresh(now)...)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Scope != out[j].Scope {
			return out[i].Scope < out[j].Scope
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// Do performs one unit action through the backend that owns the unit.
func (c *systemdCollector) Do(ctx context.Context, svc models.Service, a Action) error {
	for _, b := range c.backends {
		if b.scope != svc.Scope {
			continue
		}
		return b.api.Call(ctx, a, svc.Name)
	}
	if c.openrc != nil {
		// Not a permission problem: the OpenRC fallback is read-only.
		return fmt.Errorf("%s: unit actions are not supported on OpenRC", a)
	}
	return fmt.Errorf("no bus for scope %s", svc.Scope)
}

// Close releases the backend connections (D-Bus sockets, signal pumps).
func (c *systemdCollector) Close() error {
	var firstErr error
	for _, b := range c.backends {
		if err := b.api.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// unsubscribedRefreshInterval bounds the full re-list when the bus refused our
// match rules. Without signals a re-list is the only way to notice a change,
// but doing it on every Collect costs seconds on a 300-unit host.
const unsubscribedRefreshInterval = 30 * time.Second

// reconcileInterval is the subscribed backstop: even with match rules in place,
// signals can be dropped (channel overflow) or missed (a unit loading without
// a file change). A bounded periodic re-list + property re-read guarantees the
// cache converges; 60 s keeps the D-Bus cost ~12x below a per-poll re-list.
const reconcileInterval = 60 * time.Second

// refresh implements the listing algorithm (spec 1.12 steps 1-8).
func (b *backend) refresh(ctx context.Context, now time.Time) []models.Service {
	b.drain()
	switch {
	case !b.initialised, b.full:
		b.fullRefresh(ctx, now)
	case !b.subscribed:
		if now.Sub(b.lastFull) >= unsubscribedRefreshInterval {
			b.fullRefresh(ctx, now)
		}
	case now.Sub(b.lastFull) >= reconcileInterval:
		// Backstop for dropped/missed signals while subscribed.
		b.reconcileProps = true
		b.fullRefresh(ctx, now)
	}
	out := make([]models.Service, 0, len(b.cache))
	for _, s := range b.cache {
		out = append(out, *s)
	}
	return out
}

// drain applies queued signals non-blockingly.
func (b *backend) drain() {
	ch := b.api.Signals()
	if ch == nil {
		return
	}
	for {
		select {
		case sig, ok := <-ch:
			if !ok {
				return
			}
			b.apply(sig)
		default:
			return
		}
	}
}

func (b *backend) apply(sig busSignal) {
	switch sig.Kind {
	case signalReload:
		b.full = true
		if b.onReload != nil {
			b.onReload()
		}
	case signalReconcile:
		b.full = true
		b.reconcileProps = true
		if b.onReload != nil {
			b.onReload()
		}
	case signalUnitChurn:
		b.full = true // picked up by the next poll, not an immediate re-list
	case signalProps:
		s, ok := b.cache[sig.Path]
		if !ok {
			return
		}
		if v, ok := sig.Changed["ActiveState"]; ok {
			s.ActiveState = v
			s.Running = v == "active"
			s.Failed = v == "failed"
		}
		if v, ok := sig.Changed["MainPID"]; ok {
			if pid, err := parseUint32(v); err == nil && pid != 0 {
				s.PID = models.Some(pid)
			} else {
				s.PID = models.None[uint32]()
			}
		}
		if v, ok := sig.Changed["User"]; ok {
			s.User = optString(v)
		}
		if v, ok := sig.Changed["Group"]; ok {
			s.Group = optString(v)
		}
	}
}

// fullRefresh re-lists units and reconciles the cache.
func (b *backend) fullRefresh(ctx context.Context, now time.Time) {
	b.lastFull = now
	files, err := b.api.ListUnitFiles()
	if err != nil {
		b.warnOnce("listunitfiles", "systemd: ListUnitFiles: %v", err)
		b.full = false
		return
	}
	b.unitFiles = make(map[string]unitFileInfo, len(files))
	names := make([]string, 0, len(files))
	for _, f := range files {
		key := unitFileName(f.Path)
		b.unitFiles[key] = f
		names = append(names, key)
	}
	units, err := b.api.ListUnitsByNames(names)
	if err != nil || len(units) == 0 {
		if units, err = b.api.ListUnits(); err != nil {
			b.warnOnce("listunits", "systemd: ListUnits: %v", err)
			b.full = false
			return
		}
	}

	next := make(map[string]*models.Service, len(units))
	for _, u := range units {
		if ctx.Err() != nil {
			return
		}
		if u.LoadState == "not-found" || !hasWantedSuffix(u.Name) {
			continue
		}
		if old, ok := b.cache[u.ObjectPath]; ok && b.subscribed {
			// Signals keep the properties fresh; only the listed fields are
			// updated here. Without signals the unit is rebuilt below. A
			// reconcile (overflow recovery / backstop) re-reads properties
			// of cached units as well, so a dropped signal cannot freeze
			// MainPID or ActiveState forever.
			old.Name = u.Name
			old.LoadState = u.LoadState
			old.ActiveState = u.ActiveState
			old.Running = u.ActiveState == "active"
			old.Failed = u.ActiveState == "failed"
			if b.reconcileProps {
				if props, err := b.api.UnitProps(u.ObjectPath); err == nil {
					applyProps(old, props)
				} else {
					b.warnOnce("props:"+u.ObjectPath, "systemd: properties of %s: %v", u.Name, err)
				}
			}
			next[u.ObjectPath] = old
			continue
		}
		s := &models.Service{
			ID:          ServiceID(b.scope, u.ObjectPath),
			Scope:       b.scope,
			Name:        u.Name,
			Description: optString(u.Description),
			LoadState:   u.LoadState,
			ActiveState: u.ActiveState,
			Running:     u.ActiveState == "active",
			Failed:      u.ActiveState == "failed",
		}
		f, ok := b.unitFiles[unitFileNameFromName(u.Name)]
		if !ok {
			f, ok = b.unitFiles[u.Name]
		}
		if ok {
			s.Enabled = f.State == "enabled"
			s.FilePath = models.Some(f.Path)
		}
		if props, err := b.api.UnitProps(u.ObjectPath); err == nil {
			applyProps(s, props)
		} else {
			b.warnOnce("props:"+u.ObjectPath, "systemd: properties of %s: %v", u.Name, err)
		}
		if b.subscribed && !b.matched[u.ObjectPath] {
			if err := b.api.AddUnitMatch(u.ObjectPath); err == nil {
				b.matched[u.ObjectPath] = true
			}
		}
		next[u.ObjectPath] = s
	}
	b.cache = next
	b.initialised = true
	b.full = false
	b.reconcileProps = false
}

// applyProps overlays one D-Bus property read onto a service row. MainPID 0
// clears the PID (the unit's main process exited).
func applyProps(s *models.Service, props unitProps) {
	if props.ActiveState != "" {
		s.ActiveState = props.ActiveState
		s.Running = props.ActiveState == "active"
		s.Failed = props.ActiveState == "failed"
	}
	if props.MainPID != 0 {
		s.PID = models.Some(props.MainPID)
	} else {
		s.PID = models.None[uint32]()
	}
	s.User = optString(props.User)
	s.Group = optString(props.Group)
}

func (b *backend) warnOnce(key, format string, args ...any) {
	if b.warned[key] {
		return
	}
	b.warned[key] = true
	b.warnings = append(b.warnings, fmt.Sprintf(format, args...))
}

// Start subscribes to the bus signals the collector needs. It is a no-op for
// collectors that do not implement Start (for example the OpenRC fallback).
func Start(c Collector) {
	if s, ok := c.(interface{ Start() }); ok {
		s.Start()
	}
}

// Close releases the collector's bus connections. Like Start, it is a
// package-level helper because the Collector interface shape is fixed.
func Close(c Collector) {
	if s, ok := c.(interface{ Close() error }); ok {
		_ = s.Close()
	}
}

// TakeWarnings drains the collector's non-fatal issues (the interface does not
// embed collectors.Warner because the spec fixes its shape).
func TakeWarnings(c Collector) []string {
	if w, ok := c.(interface{ TakeWarnings() []string }); ok {
		return w.TakeWarnings()
	}
	return nil
}

func hasWantedSuffix(name string) bool {
	return strings.HasSuffix(name, ".service") || strings.HasSuffix(name, ".socket") ||
		strings.HasSuffix(name, ".mount")
}

// unitFileName returns the basename of a unit file. Templates keep their "@."
// form: it is the key that instance units are mapped onto.
func unitFileName(path string) string {
	return basePath(path)
}

// unitFileNameFromName maps a listed unit name to its unit-file key. An
// instance (foo@bar.service) is enabled by its template file (foo@.service),
// so the instance part is dropped; a template or plain name is returned as is.
func unitFileNameFromName(name string) string {
	at := strings.IndexByte(name, '@')
	if at < 0 || strings.HasPrefix(name[at+1:], ".") {
		return name
	}
	dot := strings.LastIndexByte(name, '.')
	if dot < at {
		return name
	}
	return name[:at+1] + name[dot:]
}

func basePath(p string) string {
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		return p[i+1:]
	}
	return p
}

func optString(v string) models.Opt[string] {
	if v == "" {
		return models.None[string]()
	}
	return models.Some(v)
}

func parseUint32(s string) (uint32, error) {
	if s == "" {
		return 0, errors.New("empty number")
	}
	var v uint64
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("not a number: %q", s)
		}
		v = v*10 + uint64(s[i]-'0')
		if v >= 1<<32 {
			return 0, fmt.Errorf("out of range: %q", s)
		}
	}
	return uint32(v), nil
}
