package appmatch

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/example/mcmon/internal/models"
)

// Options configures the matcher.
type Options struct {
	ProcRoot string
	SysRoot  string
	DataHome string   // $XDG_DATA_HOME
	DataDirs []string // $XDG_DATA_DIRS entries; nil means /usr/share
	Home     string   // $HOME, used when DataHome is empty
	PathEnv  string   // $PATH
	UID      int
}

// Matcher maps processes to installed applications using cgroup matching first
// and executable matching second (spec 1.11).
type Matcher struct {
	opts Options

	apps   []DesktopApp
	byID   map[string]DesktopApp
	byExec map[string][]DesktopApp
	byBase map[string][]DesktopApp
	// pathCache memoises the PATH search per process name. Kernel threads and
	// other-user processes (exe unreadable) would otherwise stat every PATH
	// directory on every refresh.
	pathCache map[string]string
	loadedAt  time.Time
	warnings  []string
}

// NewMatcher builds a matcher and loads the installed apps.
func NewMatcher(o Options) *Matcher {
	if o.ProcRoot == "" {
		o.ProcRoot = "/proc"
	}
	if o.SysRoot == "" {
		o.SysRoot = "/sys"
	}
	if o.UID == 0 {
		o.UID = os.Getuid()
	}
	if o.Home == "" {
		o.Home = os.Getenv("HOME")
	}
	if o.PathEnv == "" {
		o.PathEnv = os.Getenv("PATH")
	}
	m := &Matcher{opts: o, byID: map[string]DesktopApp{},
		byExec: map[string][]DesktopApp{}, byBase: map[string][]DesktopApp{},
		pathCache: map[string]string{}}
	m.Reload()
	return m
}

// DataDirs returns the configured application directories.
func (m *Matcher) DataDirs() []string {
	dirs := m.opts.DataDirs
	if dirs == nil {
		dirs = DataDirs(m.opts.Home, m.opts.DataHome, "")
	}
	return dirs
}

// Reload rescans the installed apps.
func (m *Matcher) Reload() {
	m.apps = LoadDesktopApps(m.DataDirs(), m.opts.PathEnv)
	m.byID = make(map[string]DesktopApp, len(m.apps))
	m.byExec = make(map[string][]DesktopApp, len(m.apps))
	m.byBase = make(map[string][]DesktopApp, len(m.apps))
	for _, a := range m.apps {
		m.byID[a.ID] = a
		if a.Command == "" {
			continue
		}
		m.byExec[a.Command] = append(m.byExec[a.Command], a)
		base := filepath.Base(a.Command)
		m.byBase[base] = append(m.byBase[base], a)
	}
	m.pathCache = map[string]string{}
	m.loadedAt = time.Now()
}

// searchName resolves a bare process name once and remembers the verdict.
func (m *Matcher) searchName(name string) (string, bool) {
	if v, ok := m.pathCache[name]; ok {
		return v, v != ""
	}
	v, ok := SearchPath(name, m.opts.PathEnv)
	if len(m.pathCache) > 8192 {
		m.pathCache = map[string]string{}
	}
	if !ok {
		m.pathCache[name] = ""
		return "", false
	}
	m.pathCache[name] = v
	return v, true
}

// Apps returns the installed apps (for tests and the TUI).
func (m *Matcher) Apps() []DesktopApp { return m.apps }

// TakeWarnings returns and clears non-fatal issues.
func (m *Matcher) TakeWarnings() []string {
	w := m.warnings
	m.warnings = nil
	return w
}

// appsRefreshInterval bounds how often the installed-app set is rescanned.
// Desktop entries change when packages are installed or removed; without a
// refresh a newly installed app would never appear for the life of the
// process. Match runs on a single goroutine, so the reload needs no lock.
const appsRefreshInterval = 30 * time.Second

// Match returns one App per installed application that owns processes.
func (m *Matcher) Match(procs map[uint32]*models.Process) []models.App {
	if time.Since(m.loadedAt) >= appsRefreshInterval {
		m.Reload()
	}
	attributed := map[string]*models.App{}
	add := func(id string, pids []uint32, source string) {
		app, ok := m.byID[id]
		if !ok {
			return
		}
		if a := attributed[id]; a != nil {
			// An app found through cgroups is never augmented by executable
			// matching (spec 1.11 step 2).
			if a.Source == "cgroup" {
				return
			}
			a.PIDs = append(a.PIDs, pids...)
			return
		}
		attributed[id] = &models.App{ID: id, Name: app.Name, Command: app.Command,
			Source: source, PIDs: append([]uint32(nil), pids...)}
	}

	// Step 1: cgroup matching (current user only).
	for id, pids := range m.cgroupApps() {
		add(id, pids, "cgroup")
	}

	// Step 2: executable matching for every process not already attributed.
	claimed := map[uint32]bool{}
	for _, a := range attributed {
		for _, p := range a.PIDs {
			claimed[p] = true
		}
	}
	exeApps := map[string][]uint32{}
	// Thousands of processes share a handful of executables: cache the lookup.
	cache := map[string]string{}
	for pid, p := range procs {
		if claimed[pid] {
			continue
		}
		id, ok := m.matchProcess(p, cache)
		if !ok {
			continue
		}
		exeApps[id] = append(exeApps[id], pid)
	}
	for id, pids := range exeApps {
		norm := id
		if n, ok := idNormalisation[id]; ok {
			norm = n
		}
		if norm != id {
			// Normalised id: cgroup attribution wins when it already exists.
			if _, exists := attributed[norm]; exists {
				continue
			}
			app := m.byID[id]
			attributed[norm] = &models.App{ID: norm, Name: app.Name, Command: app.Command,
				Source: "exe", PIDs: uniqSorted(pids)}
			continue
		}
		add(id, pids, "exe")
	}

	out := make([]models.App, 0, len(attributed))
	for _, a := range attributed {
		a.PIDs = uniqSorted(a.PIDs)
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// ambiguous marks an executable that resolves to several apps and therefore
// needs argv disambiguation on every process.
const ambiguous = "\x00ambiguous"

// matchProcess returns the installed app id for one process (spec 1.11 step 2).
// cache maps an executable path to its resolved id — or to "" when it matches
// nothing — so a 1000-process table does the string work once per executable.
// When the executable says nothing (shell wrappers, scripts under an
// interpreter) the argv is consulted as a last resort.
func (m *Matcher) matchProcess(p *models.Process, cache map[string]string) (string, bool) {
	exe := p.Exe
	if exe == "" {
		if resolved, ok := m.searchName(p.Name); ok {
			exe = resolved
		} else if repl, ok := execExceptions[p.Name]; ok {
			if resolved, ok := m.searchName(repl); ok {
				exe = resolved
			}
		}
	}
	if exe != "" {
		if id, ok := m.matchExecutable(exe, p, cache); ok {
			return id, true
		}
	}
	// Steam runs steam.sh under bash, and other launchers use similar
	// wrappers: neither the executable nor the comm name identifies the app.
	return m.matchArgv(p)
}

// matchExecutable resolves one executable path against the installed apps,
// caching the executable→id verdict.
func (m *Matcher) matchExecutable(exe string, p *models.Process, cache map[string]string) (string, bool) {
	if id, ok := cache[exe]; ok {
		switch id {
		case "":
			// Known miss: the basename path below may still match.
		case ambiguous:
			if app, ok := argvDisambiguate(m.byExec[exe], p.Cmd); ok {
				return app.ID, true
			}
			return "", false
		default:
			return id, true
		}
	} else {
		cands := m.byExec[exe]
		switch len(cands) {
		case 1:
			cache[exe] = cands[0].ID
			return cands[0].ID, true
		case 0:
			cache[exe] = ""
		default:
			cache[exe] = ambiguous
			if app, ok := argvDisambiguate(cands, p.Cmd); ok {
				return app.ID, true
			}
			return "", false // a direct hit stops here, even when ambiguous
		}
	}

	base := filepath.Base(exe)
	// Direct basename first. A distro may install firefox-bin.desktop whose
	// command is the firefox-bin wrapper while execExceptions still points at
	// "firefox"; looking up the exception first dropped the app entirely.
	if id, ok := m.matchBase(base, p.Cmd); ok {
		return id, true
	}
	if repl, ok := execExceptions[base]; ok {
		if id, ok := m.matchBase(repl, p.Cmd); ok {
			return id, true
		}
	}
	return "", false
}

// matchBase matches one executable basename, disambiguating by argv when
// several desktop entries share the same executable.
func (m *Matcher) matchBase(base string, cmdline []string) (string, bool) {
	cands := m.byBase[base]
	if len(cands) == 0 {
		return "", false
	}
	if len(cands) == 1 {
		return cands[0].ID, true
	}
	if app, ok := argvDisambiguate(cands, cmdline); ok {
		return app.ID, true
	}
	return "", false
}

// scriptSuffixes are stripped from argv names so steam.sh resolves to the
// steam desktop entry.
var scriptSuffixes = []string{".sh", ".bash", ".zsh", ".fish", ".py", ".pl", ".rb", ".js", ".mjs"}

// matchArgv matches wrapper launches: argv[0] is the script itself
// (steam.sh ...), or argv[0] is a shell/interpreter and argv[1] is the script
// (bash /path/steam.sh ...). Only script-bearing arguments are considered, so
// plain shells are not swept into an app.
func (m *Matcher) matchArgv(p *models.Process) (string, bool) {
	if len(p.Cmd) == 0 {
		return "", false
	}
	var names []string
	seen := map[string]bool{}
	add := func(raw string) {
		base := filepath.Base(raw)
		if base == "" || base == "." || base == "/" {
			return
		}
		if !seen[base] {
			seen[base] = true
			names = append(names, base)
		}
		for _, suf := range scriptSuffixes {
			if stem := strings.TrimSuffix(base, suf); stem != base && stem != "" && !seen[stem] {
				seen[stem] = true
				names = append(names, stem)
			}
		}
	}
	argv0 := filepath.Base(p.Cmd[0])
	add(p.Cmd[0])
	if cmdlinePrograms[argv0] && len(p.Cmd) > 1 {
		add(p.Cmd[1])
	}
	for _, name := range names {
		if id, ok := m.matchBase(name, p.Cmd); ok {
			return id, true
		}
	}
	return "", false
}

// cgroupApps maps app ids to the PIDs of their user-session cgroups.
func (m *Matcher) cgroupApps() map[string][]uint32 {
	out := map[string][]uint32{}
	base := filepath.Join(m.opts.SysRoot, "fs/cgroup/user.slice",
		"user-"+strconv.Itoa(m.opts.UID)+".slice",
		"user@"+strconv.Itoa(m.opts.UID)+".service", "app.slice")
	ents, err := os.ReadDir(base)
	if err != nil {
		return out // no systemd user session: everything falls to step 2
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".slice") && !strings.HasSuffix(name, ".scope") &&
			!strings.HasSuffix(name, ".service") {
			continue
		}
		id := m.appIDFromUnit(name)
		if id == "" {
			continue
		}
		if _, ok := m.byID[id]; !ok {
			continue // not an installed app
		}
		pids := readCgroupPIDs(filepath.Join(base, name))
		if len(pids) == 0 {
			continue
		}
		out[id] = append(out[id], pids...)
	}
	for id := range out {
		sort.Slice(out[id], func(i, j int) bool { return out[id][i] < out[id][j] })
	}
	return out
}

// appIDFromUnit handles snap scopes and the general systemd unit scheme.
func (m *Matcher) appIDFromUnit(unit string) string {
	if strings.HasPrefix(unit, "snap.") {
		return SnapAppID(unit)
	}
	return AppIDFromUnit(unit)
}

// SnapAppID derives an app id from a snap scope name such as
// snap.firefox.firefox-<uuid>.scope. The UUID is stripped by cutting at the
// fifth hyphen counted from the end (spec 1.11 step 1, marked [?]).
func SnapAppID(unit string) string {
	if !strings.HasPrefix(unit, "snap.") {
		return ""
	}
	parts := strings.Split(unit, ".")
	if len(parts) < 3 || parts[len(parts)-1] != "scope" {
		return ""
	}
	body := append([]string(nil), parts[1:len(parts)-1]...)
	last := body[len(body)-1]
	hyphens := 0
	for i := len(last) - 1; i >= 0; i-- {
		if last[i] == '-' {
			hyphens++
			if hyphens == 5 {
				last = last[:i]
				break
			}
		}
	}
	body[len(body)-1] = last
	return strings.Join(body, "_")
}

// readCgroupPIDs returns cgroup.procs of dir and every subdirectory.
func readCgroupPIDs(dir string) []uint32 {
	var out []uint32
	var walk func(string)
	walk = func(d string) {
		if b, err := os.ReadFile(filepath.Join(d, "cgroup.procs")); err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				if v, err := strconv.ParseUint(line, 10, 32); err == nil {
					out = append(out, uint32(v))
				}
			}
		}
		ents, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range ents {
			if e.IsDir() {
				walk(filepath.Join(d, e.Name()))
			}
		}
	}
	walk(dir)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

func uniqSorted(in []uint32) []uint32 {
	sort.Slice(in, func(i, j int) bool { return in[i] < in[j] })
	out := in[:0]
	for i, v := range in {
		if i == 0 || v != out[len(out)-1] {
			out = append(out, v)
		}
	}
	return out
}
