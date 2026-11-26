package service

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/example/mcmon/internal/models"
)

// openrcBackend is the no-systemd fallback for Gentoo/OpenRC hosts. The state
// directories are marked [?] in the spec; every missing directory degrades to
// "not running" plus a warning instead of an error.
type openrcBackend struct {
	runlevels string
	runDir    string
	warnings  []string
	warned    map[string]bool
}

// newOpenRC returns a backend only when systemd is absent and OpenRC state
// exists on this host.
func newOpenRC(sysRoot string) (*openrcBackend, bool) {
	if _, err := os.Stat("/run/systemd/system"); err == nil {
		return nil, false
	}
	if _, err := os.Stat("/etc/runlevels"); err != nil {
		return nil, false
	}
	return &openrcBackend{
		runlevels: "/etc/runlevels",
		runDir:    "/run/openrc",
		warned:    map[string]bool{},
	}, true
}

func (o *openrcBackend) refresh(now time.Time) []models.Service {
	enabled := map[string]bool{}
	levels, err := os.ReadDir(o.runlevels)
	if err != nil {
		o.warnOnce("runlevels", "services: %v", err)
		return nil
	}
	for _, lvl := range levels {
		if !lvl.IsDir() {
			continue
		}
		ents, err := os.ReadDir(filepath.Join(o.runlevels, lvl.Name()))
		if err != nil {
			continue
		}
		for _, e := range ents {
			enabled[e.Name()] = true
		}
	}
	running := o.stateDir("started")
	failed := o.stateDir("failed")
	starting := o.stateDir("starting")

	names := make([]string, 0, len(enabled))
	for n := range enabled {
		names = append(names, n)
	}
	out := make([]models.Service, 0, len(names))
	for _, name := range names {
		s := models.Service{
			ID:          ServiceID(models.ScopeSystem, "openrc:"+name),
			Scope:       models.ScopeSystem,
			Name:        name,
			Enabled:     true,
			Running:     running[name] || starting[name],
			Failed:      failed[name],
			ActiveState: "inactive",
			LoadState:   "loaded",
			User:        models.Some("root"),
			Group:       models.Some("root"),
		}
		switch {
		case s.Failed:
			s.ActiveState = "failed"
		case s.Running:
			s.ActiveState = "active"
		}
		if pid, ok := o.readPID(name); ok {
			s.PID = models.Some(pid)
		}
		out = append(out, s)
	}
	return out
}

func (o *openrcBackend) stateDir(name string) map[string]bool {
	out := map[string]bool{}
	dir := filepath.Join(o.runDir, name)
	ents, err := os.ReadDir(dir)
	if err != nil {
		o.warnOnce(name, "services: %s missing; %s state unknown", dir, name)
		return out
	}
	for _, e := range ents {
		out[e.Name()] = true
	}
	return out
}

func (o *openrcBackend) readPID(name string) (uint32, bool) {
	for _, p := range []string{
		filepath.Join(o.runDir, name+".pid"),
		filepath.Join("/run", name+".pid"),
	} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		v, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
		if err == nil && v > 0 {
			return uint32(v), true
		}
	}
	return 0, false
}

func (o *openrcBackend) warnOnce(key, format string, args ...any) {
	if o.warned[key] {
		return
	}
	o.warned[key] = true
	o.warnings = append(o.warnings, fmt.Sprintf(format, args...))
}
