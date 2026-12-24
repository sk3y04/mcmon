package models

// ServiceScope says which D-Bus instance owns the unit.
type ServiceScope string

// ServiceScope values for system and user D-Bus managers.
const (
	ScopeSystem ServiceScope = "system"
	ScopeUser   ServiceScope = "user"
)

// Service mirrors magpie.services.Service.
type Service struct {
	ID          uint64          `json:"id"` // FNV-1a64(scope + "\x00" + unit object path)
	Scope       ServiceScope    `json:"scope"`
	Name        string          `json:"name"` // "sshd.service"
	Description Opt[string]     `json:"description"`
	Enabled     bool            `json:"enabled"`
	Running     bool            `json:"running"`
	Failed      bool            `json:"failed"`
	ActiveState string          `json:"active_state"`
	LoadState   string          `json:"load_state"`
	PID         Opt[uint32]     `json:"pid"`
	User        Opt[string]     `json:"user"`
	Group       Opt[string]     `json:"group"`
	FilePath    Opt[string]     `json:"file_path"`
	Usage       Opt[UsageStats] `json:"usage"` // merged stats of MainPID subtree
}
