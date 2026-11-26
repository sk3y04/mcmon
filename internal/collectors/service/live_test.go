package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/example/mcmon/internal/models"
)

// TestLiveSystemd talks to the real bus; it skips on machines without systemd.
func TestLiveSystemd(t *testing.T) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("no systemd on this host")
	}
	c := NewSystemd(Options{})
	Start(c)
	ctx := context.Background()
	svcs, err := c.Collect(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(svcs) == 0 {
		t.Skip("no units visible from this environment")
	}
	seen := map[uint64]bool{}
	running := 0
	for _, s := range svcs {
		if seen[s.ID] {
			t.Fatalf("duplicate service id %d for %s", s.ID, s.Name)
		}
		seen[s.ID] = true
		if s.Running {
			running++
		}
		if s.Scope != models.ScopeSystem && s.Scope != models.ScopeUser {
			t.Fatalf("bad scope %q", s.Scope)
		}
	}
	if running == 0 {
		t.Error("no running units: the property path is broken")
	}
	// A second collect must not change the row count (only properties may move).
	again, err := c.Collect(ctx, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(again) != len(svcs) {
		t.Errorf("row count changed between collects: %d -> %d", len(svcs), len(again))
	}
	// Logs are read-only and unprivileged.
	for _, s := range svcs {
		if s.Name != "sshd.service" {
			continue
		}
		lines, err := c.Logs(ctx, s, 5)
		if err != nil {
			t.Fatalf("logs: %v", err)
		}
		if len(lines) > 5 {
			t.Errorf("logs returned %d lines", len(lines))
		}
		break
	}
}

// TestLivePermissionMapping documents that an unprivileged action on a system
// unit is refused without a polkit agent. It never starts or stops a unit: it
// only checks that a deliberately invalid unit name cannot hang the caller.
func TestLivePermissionMapping(t *testing.T) {
	if _, err := os.Stat("/run/systemd/system"); err != nil {
		t.Skip("no systemd on this host")
	}
	if os.Geteuid() == 0 {
		t.Skip("root would be allowed to act")
	}
	c := NewSystemd(Options{NoSessionBus: true})
	Start(c)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// A non-existent unit makes systemd answer immediately; the point is that
	// the call returns an error rather than blocking.
	err := c.Do(ctx, models.Service{Name: "mcmon-does-not-exist.service", Scope: models.ScopeSystem}, ActionStart)
	if err == nil {
		t.Fatal("starting a missing unit must fail")
	}
	if ctx.Err() != nil {
		t.Fatal("the action blocked until the context deadline")
	}
}
