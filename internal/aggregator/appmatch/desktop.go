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
	WMClass string // StartupWMClass, if present
	TryExec string // canonical TryExec path, if present
}

// DataDirs returns the application directories in priority order:
// $XDG_DATA_HOME (default $HOME/.local/share) followed by $XDG_DATA_DIRS
// (default /usr/share), deduplicated while preserving order.
func DataDirs(home, dataHome, dataDirs string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(d string) {
		if d == "" || seen[d] {
			return
		}
		seen[d] = true
		out = append(out, d)
	}
	switch {
	case dataHome != "":
		add(dataHome)
	case home != "":
		add(filepath.Join(home, ".local", "share"))
	default:
		add("/")
	}
	if dataDirs == "" {
		add("/usr/share")
		return out
	}
	for d := range strings.SplitSeq(dataDirs, ":") {
		add(d)
	}
	return out
}

// LoadDesktopApps scans <dir>/applications for .desktop files in every dir in
// order. The first occurrence of an app id wins (user dir shadows system dirs).
func LoadDesktopApps(dirs []string, pathEnv string) []DesktopApp {
	apps, _ := loadDesktopEntries(dirs, pathEnv)
	return apps
}

func loadDesktopEntries(dirs []string, pathEnv string) (apps []DesktopApp, hidden map[string]bool) {
	seen := map[string]bool{}
	hidden = map[string]bool{}
	for _, dir := range dirs {
		appsDir := filepath.Join(dir, "applications")
		walkDesktopFiles(appsDir, "", func(rel, path string) {
			id := strings.ReplaceAll(strings.TrimSuffix(rel, ".desktop"), string(filepath.Separator), "-")
			if seen[id] {
				return
			}
			seen[id] = true
			if appIgnoreList[id] {
				hidden[id] = true
				hidden[strings.ToLower(id)] = true
				return
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return
			}
			app, status := parseDesktopEntry(id, b, pathEnv)
			if status == entryHidden {
				hidden[id] = true
				hidden[strings.ToLower(id)] = true
				return
			}
			if status != entryOK {
				return
			}
			apps = append(apps, app)
		})
	}
	sortApps(apps)
	return apps, hidden
}

func walkDesktopFiles(dir, relPrefix string, visit func(rel, path string)) {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		name := e.Name()
		full := filepath.Join(dir, name)
		rel := name
		if relPrefix != "" {
			rel = filepath.Join(relPrefix, name)
		}
		if e.IsDir() {
			walkDesktopFiles(full, rel, visit)
			continue
		}
		if strings.HasSuffix(name, ".desktop") {
			visit(rel, full)
		}
	}
}

type entryStatus int

const (
	entryInvalid entryStatus = iota
	entryHidden
	entryOK
)

// parseDesktopEntry parses the [Desktop Entry] group using exact-prefix key
// matching (last occurrence wins; CRLF headers intentionally fail to match).
func parseDesktopEntry(id string, b []byte, pathEnv string) (DesktopApp, entryStatus) {
	inGroup := false
	var name, execLine, icon, typ, wmClass, tryExec string
	var noDisplay, hidden bool
	for line := range strings.SplitSeq(string(b), "\n") {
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
		case strings.HasPrefix(line, "StartupWMClass="):
			wmClass = strings.TrimSpace(line[len("StartupWMClass="):])
		case strings.HasPrefix(line, "TryExec="):
			tryExec = strings.TrimSpace(line[len("TryExec="):])
		}
	}
	if !inGroup {
		return DesktopApp{}, entryInvalid
	}
	if noDisplay || hidden {
		return DesktopApp{}, entryHidden
	}
	if typ != "Application" || name == "" || execLine == "" {
		return DesktopApp{}, entryInvalid
	}
	ex := ResolveExec(execLine, pathEnv)
	var resolvedTry string
	if tryExec != "" {
		if p, ok := resolveToken(tryExec, defaultPath(pathEnv)); ok {
			resolvedTry = p
		}
	}
	return DesktopApp{
		ID:      id,
		Name:    name,
		Command: ex.Path,
		Exec:    ex,
		Icon:    icon,
		WMClass: wmClass,
		TryExec: resolvedTry,
	}, entryOK
}
