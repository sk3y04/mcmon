package appmatch

import (
	"os"
	"path/filepath"
	"strings"
)

// DesktopApp is one installed .desktop entry.
type DesktopApp struct {
	ID      string
	Name    string
	Command string // canonical Exec path, "" when exec=none
	Exec    Exec
	Icon    string
}

// DataDirs returns the application directories in priority order:
// $XDG_DATA_HOME (default $HOME/.local/share) followed by $XDG_DATA_DIRS
// (default exactly /usr/share).
func DataDirs(home, dataHome, dataDirs string) []string {
	var out []string
	if dataHome != "" {
		out = append(out, dataHome)
	} else if home != "" {
		out = append(out, filepath.Join(home, ".local/share"))
	} else {
		out = append(out, "/")
	}
	if dataDirs == "" {
		out = append(out, "/usr/share")
	} else {
		for _, d := range strings.Split(dataDirs, ":") {
			if d != "" {
				out = append(out, d)
			}
		}
	}
	return out
}

// LoadDesktopApps scans <dir>/applications/*.desktop for every dir in order.
// The first occurrence of an app id wins (user dir shadows system dirs).
func LoadDesktopApps(dirs []string, pathEnv string) []DesktopApp {
	seen := map[string]bool{}
	var out []DesktopApp
	for _, dir := range dirs {
		appsDir := filepath.Join(dir, "applications")
		ents, err := os.ReadDir(appsDir)
		if err != nil {
			continue
		}
		for _, e := range ents {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".desktop") {
				continue
			}
			id := strings.TrimSuffix(e.Name(), ".desktop")
			if seen[id] {
				continue
			}
			seen[id] = true
			if appIgnoreList[id] {
				continue
			}
			b, err := os.ReadFile(filepath.Join(appsDir, e.Name()))
			if err != nil {
				continue
			}
			app, ok := parseDesktopEntry(id, b, pathEnv)
			if !ok {
				continue
			}
			out = append(out, app)
		}
	}
	sortApps(out)
	return out
}

// parseDesktopEntry implements the exact-prefix parsing rules: the group starts
// at the line equal to "[Desktop Entry]" and ends at the next line starting
// with "["; keys are matched by exact prefix, the last occurrence wins, and CRLF
// files therefore never match.
func parseDesktopEntry(id string, b []byte, pathEnv string) (DesktopApp, bool) {
	inGroup := false
	var name, execLine, icon, typ string
	var noDisplay, hidden bool
	for _, line := range strings.Split(string(b), "\n") {
		if !inGroup {
			if line == "[Desktop Entry]" {
				inGroup = true
			}
			continue
		}
		if strings.HasPrefix(line, "[") {
			break
		}
		switch {
		case strings.HasPrefix(line, "NoDisplay="):
			noDisplay = strings.TrimSpace(line[len("NoDisplay="):]) == "true"
		case strings.HasPrefix(line, "Hidden="):
			hidden = strings.TrimSpace(line[len("Hidden="):]) == "true"
		case strings.HasPrefix(line, "Type="):
			typ = strings.TrimSpace(line[len("Type="):])
		case strings.HasPrefix(line, "Name="):
			name = strings.TrimSpace(line[len("Name="):])
		case strings.HasPrefix(line, "Exec="):
			execLine = line[len("Exec="):]
		case strings.HasPrefix(line, "Icon="):
			icon = strings.TrimSpace(line[len("Icon="):])
		}
	}
	if !inGroup || noDisplay || hidden || typ != "Application" {
		return DesktopApp{}, false
	}
	if name == "" || execLine == "" {
		return DesktopApp{}, false
	}
	ex := ResolveExec(execLine, pathEnv)
	return DesktopApp{ID: id, Name: name, Command: ex.Path, Exec: ex, Icon: icon}, true
}
