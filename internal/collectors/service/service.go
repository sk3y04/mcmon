// Package service defines the systemd services collector contract.
package service

import (
	"context"

	"github.com/sk3y04/mcmon/internal/collectors"
	"github.com/sk3y04/mcmon/internal/models"
)

// Action is a unit control verb.
type Action string

// Action values accepted by Collector.Do.
const (
	ActionStart   Action = "start"
	ActionStop    Action = "stop"
	ActionRestart Action = "restart"
	ActionEnable  Action = "enable"
	ActionDisable Action = "disable"
)

// Collector lists services and controls them over D-Bus.
type Collector interface {
	collectors.Collector[[]models.Service]
	// Do performs an action. It MUST pass dbus.FlagAllowInteractiveAuthorization
	// so polkit can prompt; a polkit denial returns ErrPermission.
	Do(ctx context.Context, svc models.Service, a Action) error
	// Logs returns at most n recent journal lines of the unit (n <= 5 by default).
	Logs(ctx context.Context, svc models.Service, n int) ([]string, error)
	// Changes fires when UnitFilesChanged / Reloading / PropertiesChanged require a refresh
	// sooner than the poll interval. Nil when D-Bus is unavailable.
	Changes() <-chan struct{}
}
