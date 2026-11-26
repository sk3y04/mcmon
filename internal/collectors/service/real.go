package service

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/godbus/dbus/v5"

	"github.com/example/mcmon/internal/models"
)

const (
	systemdDest  = "org.freedesktop.systemd1"
	managerPath  = "/org/freedesktop/systemd1"
	managerIface = "org.freedesktop.systemd1.Manager"
	unitIface    = "org.freedesktop.systemd1.Unit"
	serviceIface = "org.freedesktop.systemd1.Service"
	propsIface   = "org.freedesktop.DBus.Properties"
)

// dbusBackend is the godbus implementation of systemdAPI.
type dbusBackend struct {
	conn    *dbus.Conn
	obj     dbus.BusObject
	signals chan busSignal
	once    sync.Once
}

// newSystemBus connects to the system bus and verifies systemd owns its name.
func newSystemBus(Options) (systemdAPI, error) { return dial(dbus.SystemBus) }

// newSessionBus connects to the user's session bus.
func newSessionBus(Options) (systemdAPI, error) { return dial(dbus.SessionBus) }

func dial(connect func() (*dbus.Conn, error)) (systemdAPI, error) {
	conn, err := connect()
	if err != nil {
		return nil, err
	}
	obj := conn.Object(systemdDest, managerPath)
	var owner string
	if err := conn.Object("org.freedesktop.DBus", "/org/freedesktop/DBus").
		Call("org.freedesktop.DBus.GetNameOwner", 0, systemdDest).Store(&owner); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("systemd not on the bus: %w", err)
	}
	b := &dbusBackend{conn: conn, obj: obj, signals: make(chan busSignal, 64)}
	ch := make(chan *dbus.Signal, 64)
	conn.Signal(ch)
	go b.pump(ch)
	return b, nil
}

// pump converts godbus signals into busSignal values and drops (rather than
// blocks) when the consumer is behind.
func (b *dbusBackend) pump(ch <-chan *dbus.Signal) {
	for s := range ch {
		var sig busSignal
		switch s.Name {
		case managerIface + ".UnitFilesChanged", managerIface + ".Reloading":
			sig = busSignal{Kind: signalReload}
		case propsIface + ".PropertiesChanged":
			if len(s.Body) < 2 {
				continue
			}
			changed, ok := s.Body[1].(map[string]dbus.Variant)
			if !ok {
				continue
			}
			m := make(map[string]string, len(changed))
			for k, v := range changed {
				m[k] = variantString(v)
			}
			sig = busSignal{Kind: signalProps, Path: string(s.Path), Changed: m}
		default:
			continue
		}
		select {
		case b.signals <- sig:
		default: // overflow: the next full refresh reconciles everything
		}
	}
}

func variantString(v dbus.Variant) string {
	switch x := v.Value().(type) {
	case string:
		return x
	case uint32:
		return fmt.Sprintf("%d", x)
	case uint64:
		return fmt.Sprintf("%d", x)
	case bool:
		if x {
			return "true"
		}
		return "false"
	default:
		return fmt.Sprint(x)
	}
}

func (b *dbusBackend) Subscribe() error {
	if err := b.conn.AddMatchSignal(
		dbus.WithMatchInterface(managerIface),
		dbus.WithMatchMember("UnitFilesChanged"),
	); err != nil {
		return err
	}
	return b.conn.AddMatchSignal(
		dbus.WithMatchInterface(managerIface),
		dbus.WithMatchMember("Reloading"),
	)
}

func (b *dbusBackend) AddUnitMatch(objectPath string) error {
	return b.conn.AddMatchSignal(
		dbus.WithMatchInterface(propsIface),
		dbus.WithMatchMember("PropertiesChanged"),
		dbus.WithMatchObjectPath(dbus.ObjectPath(objectPath)),
	)
}

func (b *dbusBackend) ListUnitFiles() ([]unitFileInfo, error) {
	var raw []struct {
		Path  string
		State string
	}
	if err := b.obj.Call(managerIface+".ListUnitFiles", 0).Store(&raw); err != nil {
		return nil, err
	}
	out := make([]unitFileInfo, 0, len(raw))
	for _, r := range raw {
		out = append(out, unitFileInfo{Path: r.Path, State: r.State})
	}
	return out, nil
}

type rawUnit struct {
	Name          string
	Description   string
	LoadState     string
	ActiveState   string
	SubState      string
	Following     string
	ObjectPath    dbus.ObjectPath
	JobID         uint32
	JobType       string
	JobObjectPath dbus.ObjectPath
}

func convertUnits(raw []rawUnit) []unitInfo {
	out := make([]unitInfo, 0, len(raw))
	for _, r := range raw {
		out = append(out, unitInfo{
			Name: r.Name, Description: r.Description, LoadState: r.LoadState,
			ActiveState: r.ActiveState, SubState: r.SubState, Following: r.Following,
			ObjectPath: string(r.ObjectPath), JobID: r.JobID, JobType: r.JobType,
			JobObjectPath: string(r.JobObjectPath),
		})
	}
	return out
}

func (b *dbusBackend) ListUnitsByNames(names []string) ([]unitInfo, error) {
	var raw []rawUnit
	if err := b.obj.Call(managerIface+".ListUnitsByNames", 0, names).Store(&raw); err != nil {
		return nil, err
	}
	return convertUnits(raw), nil
}

func (b *dbusBackend) ListUnits() ([]unitInfo, error) {
	var raw []rawUnit
	if err := b.obj.Call(managerIface+".ListUnits", 0).Store(&raw); err != nil {
		return nil, err
	}
	return convertUnits(raw), nil
}

func (b *dbusBackend) UnitProps(objectPath string) (unitProps, error) {
	o := b.conn.Object(systemdDest, dbus.ObjectPath(objectPath))
	var p unitProps
	var unit map[string]dbus.Variant
	if err := o.Call(propsIface+".GetAll", 0, unitIface).Store(&unit); err != nil {
		return p, err
	}
	if v, ok := unit["ActiveState"]; ok {
		p.ActiveState, _ = v.Value().(string)
	}
	var svc map[string]dbus.Variant
	if err := o.Call(propsIface+".GetAll", 0, serviceIface).Store(&svc); err != nil {
		return p, nil // mounts/sockets have no Service interface
	}
	if v, ok := svc["MainPID"]; ok {
		if pid, ok := v.Value().(uint32); ok {
			p.MainPID = pid
		}
	}
	if v, ok := svc["User"]; ok {
		p.User, _ = v.Value().(string)
	}
	if v, ok := svc["Group"]; ok {
		p.Group, _ = v.Value().(string)
	}
	return p, nil
}

func (b *dbusBackend) Call(ctx context.Context, a Action, name string) error {
	var call *dbus.Call
	flag := dbus.Flags(dbus.FlagAllowInteractiveAuthorization)
	switch a {
	case ActionStart:
		call = b.obj.CallWithContext(ctx, managerIface+".StartUnit", flag, name, "fail")
	case ActionStop:
		call = b.obj.CallWithContext(ctx, managerIface+".StopUnit", flag, name, "fail")
	case ActionRestart:
		call = b.obj.CallWithContext(ctx, managerIface+".RestartUnit", flag, name, "fail")
	case ActionEnable:
		call = b.obj.CallWithContext(ctx, managerIface+".EnableUnitFiles", flag, []string{name}, false, true)
	case ActionDisable:
		call = b.obj.CallWithContext(ctx, managerIface+".DisableUnitFiles", flag, []string{name}, false)
	default:
		return fmt.Errorf("unknown action %q", a)
	}
	if call.Err == nil {
		return nil
	}
	var de dbus.Error
	if err, ok := call.Err.(dbus.Error); ok {
		de = err
	}
	switch {
	case de.Name == "org.freedesktop.DBus.Error.InteractiveAuthorizationRequired",
		de.Name == "org.freedesktop.DBus.Error.AccessDenied",
		de.Name == "org.freedesktop.DBus.Error.AuthFailed",
		strings.HasPrefix(de.Name, "org.freedesktop.systemd1."):
		return fmt.Errorf("%w (%s)", ErrPermission, de.Name)
	}
	return call.Err
}

func (b *dbusBackend) Signals() <-chan busSignal { return b.signals }

func (b *dbusBackend) Close() error {
	var err error
	b.once.Do(func() {
		close(b.signals)
		err = b.conn.Close()
	})
	return err
}

var (
	_ systemdAPI = (*dbusBackend)(nil)
	_ Collector  = (*systemdCollector)(nil)
	_            = models.ScopeSystem
)
