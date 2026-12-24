package network

import (
	"os"
	"path/filepath"
	"strings"
)

// kindOf classifies an interface by name prefix and sysfs markers (spec 1.4,
// `[D]`: no NetworkManager D-Bus).
func kindOf(sysRoot, name string) string {
	switch {
	case strings.HasPrefix(name, "bn"):
		return "bluetooth"
	case strings.HasPrefix(name, "br"), strings.HasPrefix(name, "virbr"):
		return "bridge"
	case strings.HasPrefix(name, "docker"):
		return "docker"
	case strings.HasPrefix(name, "eth"), strings.HasPrefix(name, "en"):
		return "wired"
	case strings.HasPrefix(name, "ib"):
		return "infiniband"
	case strings.HasPrefix(name, "mp"):
		return "multipass"
	case strings.HasPrefix(name, "veth"):
		return "virtual"
	case strings.HasPrefix(name, "vpn"), strings.HasPrefix(name, "wg"):
		return "vpn"
	case strings.HasPrefix(name, "wl"), strings.HasPrefix(name, "ww"):
		return "wireless"
	}
	dir := filepath.Join(sysRoot, "class", "net", name)
	if _, err := os.Stat(filepath.Join(dir, "wireless")); err == nil {
		return "wireless"
	}
	if _, err := os.Stat(filepath.Join(dir, "phy80211")); err == nil {
		return "wireless"
	}
	if _, err := os.Stat(filepath.Join(dir, "tun_flags")); err == nil {
		return "tun"
	}
	return "unknown"
}
