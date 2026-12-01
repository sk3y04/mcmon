package service

import (
	"context"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

// fakeAPI implements systemdAPI over in-memory data.
type fakeAPI struct {
	files        []unitFileInfo
	byNames      []unitInfo
	all          []unitInfo
	props        map[string]unitProps
	subscribeErr error
	sigs         chan busSignal
	actionErr    error

	listByNamesCalls int
	listAllCalls     int
	matched          []string
	lastAction       Action
	lastName         string
}

func newFake() *fakeAPI {
	return &fakeAPI{sigs: make(chan busSignal, 16), props: map[string]unitProps{}}
}

func (f *fakeAPI) Subscribe() error                       { return f.subscribeErr }
func (f *fakeAPI) ListUnitFiles() ([]unitFileInfo, error) { return f.files, nil }
func (f *fakeAPI) ListUnitsByNames([]string) ([]unitInfo, error) {
	f.listByNamesCalls++
	return f.byNames, nil
}
func (f *fakeAPI) ListUnits() ([]unitInfo, error) {
	f.listAllCalls++
	return f.all, nil
}
func (f *fakeAPI) UnitProps(path string) (unitProps, error) {
	if p, ok := f.props[path]; ok {
		return p, nil
	}
	return unitProps{}, nil
}
func (f *fakeAPI) AddUnitMatch(path string) error {
	f.matched = append(f.matched, path)
	return nil
}
func (f *fakeAPI) Call(_ context.Context, a Action, name string) error {
	f.lastAction, f.lastName = a, name
	return f.actionErr
}
func (f *fakeAPI) Signals() <-chan busSignal { return f.sigs }
func (f *fakeAPI) Close() error              { return nil }

func unit(name, load, active, path string) unitInfo {
	return unitInfo{Name: name, LoadState: load, ActiveState: active, ObjectPath: path}
}

func newTestCollector(f *fakeAPI, scope models.ServiceScope) *systemdCollector {
	c := newCollector()
	c.addBackend(&backend{api: f, scope: scope, busID: "test-bus"})
	c.Start()
	return c
}

func byName(svcs []models.Service) map[string]models.Service {
	out := make(map[string]models.Service, len(svcs))
	for _, s := range svcs {
		out[s.Name] = s
	}
	return out
}

func TestScenarioA(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{
		{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"},
		{Path: "/usr/lib/systemd/system/cron.service", State: "disabled"},
		{Path: "/usr/lib/systemd/system/foo@.service", State: "static"},
		{Path: "/usr/lib/systemd/system/tmp.mount", State: "static"},
	}
	f.byNames = []unitInfo{
		unit("sshd.service", "loaded", "active", "/org/freedesktop/systemd1/unit/sshd_2eservice"),
		unit("cron.service", "loaded", "inactive", "/org/freedesktop/systemd1/unit/cron_2eservice"),
		unit("tmp.mount", "loaded", "active", "/org/freedesktop/systemd1/unit/tmp_2emount"),
		unit("foo.service", "not-found", "inactive", "/org/freedesktop/systemd1/unit/foo_2eservice"),
	}
	f.props["/org/freedesktop/systemd1/unit/sshd_2eservice"] = unitProps{
		ActiveState: "active", MainPID: 812,
	}
	c := newTestCollector(f, models.ScopeSystem)
	svcs, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if len(svcs) != 3 {
		t.Fatalf("services = %+v", svcs)
	}
	m := byName(svcs)
	sshd := m["sshd.service"]
	if !sshd.Enabled || !sshd.Running || sshd.Failed || sshd.PID.V != 812 || sshd.User.OK {
		t.Errorf("sshd = %+v", sshd)
	}
	cron := m["cron.service"]
	if cron.Enabled || cron.Running || cron.Failed {
		t.Errorf("cron = %+v", cron)
	}
	tmp := m["tmp.mount"]
	if !tmp.Running || tmp.Enabled {
		t.Errorf("tmp.mount = %+v", tmp)
	}
	if _, ok := m["foo.service"]; ok {
		t.Error("not-found units must be dropped")
	}
	if len(f.matched) != 3 {
		t.Errorf("AddUnitMatch calls = %d", len(f.matched))
	}
}

func TestScenarioBFallbackListUnits(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = nil // empty => ListUnits fallback
	f.all = []unitInfo{
		unit("sshd.service", "loaded", "active", "/u/sshd"),
		unit("cron.service", "loaded", "inactive", "/u/cron"),
		unit("bar.service", "loaded", "failed", "/u/bar"),
		unit("dev-sda1.device", "loaded", "active", "/u/dev"),
		unit("ghost.service", "not-found", "inactive", "/u/ghost"),
		unit("tmp.mount", "loaded", "active", "/u/tmp"),
	}
	c := newTestCollector(f, models.ScopeSystem)
	svcs, _ := c.Collect(context.Background(), time.Unix(0, 0))
	m := byName(svcs)
	if len(m) != 4 {
		t.Fatalf("services = %+v", svcs)
	}
	if !m["bar.service"].Failed || m["bar.service"].Enabled {
		t.Errorf("bar = %+v", m["bar.service"])
	}
	if _, ok := m["dev-sda1.device"]; ok {
		t.Error("devices must be filtered out")
	}
	if _, ok := m["ghost.service"]; ok {
		t.Error("not-found units must be dropped")
	}
	if f.listAllCalls != 1 {
		t.Errorf("ListUnits calls = %d", f.listAllCalls)
	}
}

func TestScenarioCSubscribeFailure(t *testing.T) {
	f := newFake()
	f.subscribeErr = context.DeadlineExceeded
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	c := newTestCollector(f, models.ScopeSystem)
	c.Collect(context.Background(), time.Unix(0, 0))
	// Without signals the re-list is throttled: a monitor must not spend a
	// second on D-Bus every tick just because Subscribe failed.
	c.Collect(context.Background(), time.Unix(1, 0))
	if f.listByNamesCalls != 1 {
		t.Fatalf("unsubscribed refresh was not throttled: %d listings in 1 s", f.listByNamesCalls)
	}
	c.Collect(context.Background(), time.Unix(31, 0))
	if f.listByNamesCalls != 2 {
		t.Fatalf("unsubscribed refresh did not resume after the interval: %d listings", f.listByNamesCalls)
	}
	w := c.TakeWarnings()
	found := false
	for _, s := range w {
		if len(s) > 22 && s[:22] == "systemd: Subscribe fai" {
			found = true
		}
	}
	if !found {
		t.Errorf("warnings = %v", w)
	}
}

func TestScenarioDPropertiesChanged(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	c := newTestCollector(f, models.ScopeSystem)
	ctx := context.Background()
	c.Collect(ctx, time.Unix(0, 0))
	before := f.listByNamesCalls

	f.sigs <- busSignal{Kind: signalProps, Path: "/u/sshd",
		Changed: map[string]string{"ActiveState": "failed", "MainPID": "0"}}
	svcs, _ := c.Collect(ctx, time.Unix(1, 0))
	if f.listByNamesCalls != before {
		t.Fatalf("a property change must not trigger ListUnits (%d -> %d)", before, f.listByNamesCalls)
	}
	s := byName(svcs)["sshd.service"]
	if !s.Failed || s.Running || s.PID.OK {
		t.Errorf("sshd = %+v", s)
	}
}

func TestScenarioEIDsDifferByScope(t *testing.T) {
	path := "/org/freedesktop/systemd1/unit/sshd_2eservice"
	if ServiceID(models.ScopeSystem, path) == ServiceID(models.ScopeUser, path) {
		t.Fatal("system and user units with the same path must have different ids")
	}
	sysID := ServiceID(models.ScopeSystem, path)
	if sysID == 0 {
		t.Error("id must never be zero")
	}
}

func TestReloadSignalTriggersFullRefresh(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	c := newTestCollector(f, models.ScopeSystem)
	ctx := context.Background()
	c.Collect(ctx, time.Unix(0, 0))
	f.sigs <- busSignal{Kind: signalReload}
	f.byNames = append(f.byNames, unit("new.service", "loaded", "inactive", "/u/new"))
	c.Collect(ctx, time.Unix(1, 0))
	if f.listByNamesCalls != 2 {
		t.Fatalf("reload must force a full refresh: %d", f.listByNamesCalls)
	}
	select {
	case <-c.Changes():
	default:
		t.Error("Changes must fire after a reload signal")
	}
}

func TestUnitDisappears(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{
		{Path: "/usr/lib/systemd/system/a.service", State: "enabled"},
		{Path: "/usr/lib/systemd/system/b.service", State: "enabled"},
	}
	f.byNames = []unitInfo{
		unit("a.service", "loaded", "active", "/u/a"),
		unit("b.service", "loaded", "active", "/u/b"),
	}
	c := newTestCollector(f, models.ScopeSystem)
	ctx := context.Background()
	svcs, _ := c.Collect(ctx, time.Unix(0, 0))
	if len(svcs) != 2 {
		t.Fatalf("services = %d", len(svcs))
	}
	f.sigs <- busSignal{Kind: signalReload}
	f.byNames = []unitInfo{unit("a.service", "loaded", "active", "/u/a")}
	svcs, _ = c.Collect(ctx, time.Unix(1, 0))
	if len(svcs) != 1 || svcs[0].Name != "a.service" {
		t.Fatalf("removed unit must vanish: %+v", svcs)
	}
}

func TestEnabledStates(t *testing.T) {
	for _, state := range []string{"enabled-runtime", "static", "alias", "indirect", "generated", "disabled"} {
		f := newFake()
		f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/x.service", State: state}}
		f.byNames = []unitInfo{unit("x.service", "loaded", "inactive", "/u/x")}
		c := newTestCollector(f, models.ScopeSystem)
		svcs, _ := c.Collect(context.Background(), time.Unix(0, 0))
		if len(svcs) != 1 || svcs[0].Enabled {
			t.Errorf("state %q must not be enabled: %+v", state, svcs)
		}
	}
}

func TestDoMapsActions(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/x.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("x.service", "loaded", "active", "/u/x")}
	c := newTestCollector(f, models.ScopeSystem)
	if err := c.Do(context.Background(), models.Service{Name: "x.service", Scope: models.ScopeSystem}, ActionRestart); err != nil {
		t.Fatal(err)
	}
	if f.lastAction != ActionRestart || f.lastName != "x.service" {
		t.Fatalf("action = %v %q", f.lastAction, f.lastName)
	}
	f.actionErr = ErrPermission
	if err := c.Do(context.Background(), models.Service{Name: "x.service", Scope: models.ScopeSystem}, ActionStop); err == nil {
		t.Fatal("permission errors must propagate")
	}
}

// TestInstanceUnitUsesTemplateUnitFile is the regression test for instance
// units reporting Enabled=false: foo@bar.service is enabled by foo@.service.
func TestInstanceUnitUsesTemplateUnitFile(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{
		{Path: "/usr/lib/systemd/system/getty@.service", State: "enabled"},
		{Path: "/usr/lib/systemd/system/sshd.service", State: "disabled"},
	}
	f.byNames = []unitInfo{
		unit("getty@tty1.service", "loaded", "active", "/u/getty1"),
		unit("sshd.service", "loaded", "inactive", "/u/sshd"),
	}
	c := newTestCollector(f, models.ScopeSystem)
	svcs, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	m := byName(svcs)
	inst, ok := m["getty@tty1.service"]
	if !ok {
		t.Fatalf("instance unit missing: %+v", svcs)
	}
	if !inst.Enabled {
		t.Fatalf("getty@tty1.service Enabled = false, want true (template is enabled)")
	}
	if !inst.FilePath.OK || inst.FilePath.V != "/usr/lib/systemd/system/getty@.service" {
		t.Fatalf("FilePath = %+v, want the template path", inst.FilePath)
	}
	if m["sshd.service"].Enabled {
		t.Fatal("sshd.service reported enabled with a disabled unit file")
	}
}

// TestUnsubscribedRefreshPicksUpProperties checks that the throttled full
// refresh rebuilds the units, so MainPID is not frozen forever when signals are
// unavailable.
func TestUnsubscribedRefreshPicksUpProperties(t *testing.T) {
	f := newFake()
	f.subscribeErr = context.DeadlineExceeded
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	f.props["/u/sshd"] = unitProps{ActiveState: "active", MainPID: 100}
	c := newTestCollector(f, models.ScopeSystem)
	if got := byName(mustCollect(t, c, time.Unix(0, 0)))["sshd.service"]; got.PID.Or(0) != 100 {
		t.Fatalf("first sample pid = %d, want 100", got.PID.Or(0))
	}
	f.props["/u/sshd"] = unitProps{ActiveState: "active", MainPID: 200}
	// Inside the throttle window: the cached unit is served as-is.
	if got := byName(mustCollect(t, c, time.Unix(1, 0)))["sshd.service"]; got.PID.Or(0) != 100 {
		t.Fatalf("throttled sample pid = %d, want the cached 100", got.PID.Or(0))
	}
	// After the interval the unit is rebuilt and the new MainPID appears.
	if got := byName(mustCollect(t, c, time.Unix(31, 0)))["sshd.service"]; got.PID.Or(0) != 200 {
		t.Fatalf("refreshed pid = %d, want 200", got.PID.Or(0))
	}
}

// TestOverflowReconcileRereadsProperties is the regression test for dropped
// signals: a reconcile must re-list AND re-read properties of cached units,
// so a lost PropertiesChanged cannot freeze MainPID until daemon-reload.
func TestOverflowReconcileRereadsProperties(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	f.props["/u/sshd"] = unitProps{ActiveState: "active", MainPID: 100}
	c := newTestCollector(f, models.ScopeSystem)
	if got := byName(mustCollect(t, c, time.Unix(0, 0)))["sshd.service"]; got.PID.Or(0) != 100 {
		t.Fatalf("first pid = %d", got.PID.Or(0))
	}
	f.props["/u/sshd"] = unitProps{ActiveState: "active", MainPID: 200}
	f.sigs <- busSignal{Kind: signalReconcile}
	got := byName(mustCollect(t, c, time.Unix(1, 0)))["sshd.service"]
	if got.PID.Or(0) != 200 {
		t.Fatalf("reconcile did not re-read properties: pid = %d, want 200", got.PID.Or(0))
	}
	select {
	case <-c.Changes():
	default:
		t.Error("Changes must fire after a reconcile")
	}
}

// TestSubscribedBackstopReconciles covers the periodic backstop: even with no
// signals at all, a subscribed backend must converge within reconcileInterval.
func TestSubscribedBackstopReconciles(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	f.props["/u/sshd"] = unitProps{ActiveState: "active", MainPID: 100}
	c := newTestCollector(f, models.ScopeSystem)
	mustCollect(t, c, time.Unix(0, 0))
	f.props["/u/sshd"] = unitProps{ActiveState: "active", MainPID: 300}
	// Inside the window: cached, no re-list.
	if got := byName(mustCollect(t, c, time.Unix(10, 0)))["sshd.service"]; got.PID.Or(0) != 100 {
		t.Fatalf("early refresh re-read properties: pid = %d", got.PID.Or(0))
	}
	// After the backstop interval the properties are re-read.
	if got := byName(mustCollect(t, c, time.Unix(61, 0)))["sshd.service"]; got.PID.Or(0) != 300 {
		t.Fatalf("backstop did not reconcile: pid = %d, want 300", got.PID.Or(0))
	}
}

// TestUnitChurnDebounced pins the churn policy: UnitNew/UnitRemoved schedule a
// re-list on the next poll but must not kick an immediate refresh (a desktop
// host creates and destroys transient scopes constantly).
func TestUnitChurnDebounced(t *testing.T) {
	f := newFake()
	f.files = []unitFileInfo{{Path: "/usr/lib/systemd/system/sshd.service", State: "enabled"}}
	f.byNames = []unitInfo{unit("sshd.service", "loaded", "active", "/u/sshd")}
	c := newTestCollector(f, models.ScopeSystem)
	mustCollect(t, c, time.Unix(0, 0))
	before := f.listByNamesCalls

	f.sigs <- busSignal{Kind: signalUnitChurn}
	f.byNames = append(f.byNames, unit("transient.service", "loaded", "active", "/u/transient"))
	// The churn signal alone must not trigger a re-list...
	c.backends[0].drain()
	if f.listByNamesCalls != before {
		t.Fatalf("unit churn triggered an immediate re-list: %d -> %d", before, f.listByNamesCalls)
	}
	select {
	case <-c.Changes():
		t.Fatal("unit churn must not kick the immediate-refresh channel")
	default:
	}
	// ...but the next poll picks the new unit up.
	svcs := mustCollect(t, c, time.Unix(1, 0))
	if _, ok := byName(svcs)["transient.service"]; !ok {
		t.Fatalf("churned-in unit missing after poll: %+v", svcs)
	}
}

func mustCollect(t *testing.T, c *systemdCollector, now time.Time) []models.Service {
	t.Helper()
	svcs, err := c.Collect(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	return svcs
}

// TestParseUint32Bounds pins the range check: 2^32 must be rejected, not
// truncated to 0 (which would read as "no MainPID").
func TestParseUint32Bounds(t *testing.T) {
	if v, err := parseUint32("4294967295"); err != nil || v != 4294967295 {
		t.Fatalf("max uint32 = %d,%v", v, err)
	}
	if _, err := parseUint32("4294967296"); err == nil {
		t.Fatal("2^32 must be rejected")
	}
	if _, err := parseUint32(""); err == nil {
		t.Fatal("empty is not a number")
	}
	if _, err := parseUint32("12a"); err == nil {
		t.Fatal("trailing garbage must be rejected")
	}
}
