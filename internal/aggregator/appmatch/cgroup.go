// Package appmatch contains the pure functions used to map processes to apps.
package appmatch

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// unitRe extracts the application id from a systemd unit name following the
// XDG "Systemd and desktop environments" naming scheme:
//
//	app[lication]-<launcher>-<APPID>@<instance>.service
//	app-<launcher>-<APPID>-<random>.scope
//	app-flatpak-<APPID>-<n>.scope, dbus-<bus>-<APPID>@<n>.service
//
// (Go RE2: no lookaround, uses lazy quantifiers instead.)
var unitRe = regexp.MustCompile(`^(?:apps|app|flatpak|dbus)-(?:[^-]*-)?(?:([^-]+)-[^-]*\.scope|([^@]+?)(?:@[^@]*)?\.(?:service|slice))$`)

// AppIDFromUnit returns the (unescaped) application id for a unit name, or "".
func AppIDFromUnit(unit string) string {
	m := unitRe.FindStringSubmatch(unit)
	if m == nil {
		return ""
	}
	id := m[1]
	if id == "" {
		id = m[2]
	}
	return systemdUnescape(id)
}

// systemdUnescape decodes \xNN escapes. If the result is not valid UTF-8 the
// input is returned unchanged.
func systemdUnescape(s string) string {
	if !strings.Contains(s, `\x`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] == 'x' {
			if n, err := strconv.ParseUint(s[i+2:i+4], 16, 8); err == nil {
				b.WriteByte(byte(n))
				i += 4
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	if out := b.String(); utf8.ValidString(out) {
		return out
	}
	return s
}

// LastCgroupComponent returns the last path element of a cgroup v2 line
// "0::/user.slice/.../app-gnome-foo-1.scope".
func LastCgroupComponent(line string) string {
	line = strings.TrimSpace(line)
	if i := strings.LastIndexByte(line, '/'); i >= 0 {
		return line[i+1:]
	}
	return ""
}
