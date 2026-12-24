package appmatch

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/sk3y04/mcmon/internal/models"
)

// Options configures the matcher.
type Options struct {
	ProcRoot    string
	SysRoot     string
	DataHome    string   // $XDG_DATA_HOME
	DataDirs    []string // explicit data dirs; nil resolves Home/DataHome/DataDirsEnv
	DataDirsEnv string   // $XDG_DATA_DIRS when DataDirs is nil
	Home        string   // $HOME, used when DataHome is empty
	PathEnv     string   // $PATH
	UID         int
}

// Matcher maps processes to installed applications using cgroup matching first
// and executable, wrapper, and argv matching second.
type Matcher struct {
	opts Options

	apps        []DesktopApp
	byID        map[string]DesktopApp
	byExec      map[string][]DesktopApp
	byBase      map[string][]DesktopApp
	byBaseLower map[string][]DesktopApp
	byWMClass   map[string][]DesktopApp
	byIDLower   map[string][]DesktopApp
	byNorm      map[string][]DesktopApp
	hiddenIDs   map[string]bool
	// pathCache memoises PATH searches per process name so unreadable kernel
	// threads and other-user processes do not stat every PATH dir on every tick.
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
	m := &Matcher{
		opts:      o,
		pathCache: map[string]string{},
	}
	m.Reload()
	return m
}

// DataDirs returns the configured application directories.
func (m *Matcher) DataDirs() []string {
	if m.opts.DataDirs != nil {
		return m.opts.DataDirs
	}
	return DataDirs(m.opts.Home, m.opts.DataHome, m.opts.DataDirsEnv)
}

// Reload rescans the installed apps and rebuilds the lookup indexes.
func (m *Matcher) Reload() {
	m.apps, m.hiddenIDs = loadDesktopEntries(m.DataDirs(), m.opts.PathEnv)
	m.byID = make(map[string]DesktopApp, len(m.apps))
	m.byExec = make(map[string][]DesktopApp, len(m.apps))
	m.byBase = make(map[string][]DesktopApp, len(m.apps))
	m.byBaseLower = make(map[string][]DesktopApp, len(m.apps))
	m.byWMClass = make(map[string][]DesktopApp, len(m.apps))
	m.byIDLower = make(map[string][]DesktopApp, len(m.apps))
	m.byNorm = make(map[string][]DesktopApp, len(m.apps))

	for _, a := range m.apps {
		m.byID[a.ID] = a
		indexDesktopAliases(m.byIDLower, m.byNorm, a.ID, a)
		if a.WMClass != "" {
			indexWMClass(m.byWMClass, m.byNorm, a.WMClass, a)
		}
		if a.TryExec != "" {
			base := strings.ToLower(filepath.Base(a.TryExec))
			appendUniqueApp(m.byBaseLower, base, a)
			appendUniqueApp(m.byNorm, normKey(base), a)
		}
		if a.Command == "" {
			continue
		}
		m.byExec[a.Command] = append(m.byExec[a.Command], a)
		base := filepath.Base(a.Command)
		m.byBase[base] = append(m.byBase[base], a)
		appendUniqueApp(m.byBaseLower, strings.ToLower(base), a)
		appendUniqueApp(m.byNorm, normKey(base), a)
		if len(a.Exec.Args) > 0 {
			rawBase := strings.ToLower(filepath.Base(a.Exec.Args[0]))
			appendUniqueApp(m.byBaseLower, rawBase, a)
			appendUniqueApp(m.byNorm, normKey(rawBase), a)
		}
		if target := wrapperExecTarget(a.Command); target != "" {
			low := strings.ToLower(target)
			appendUniqueApp(m.byBaseLower, low, a)
			appendUniqueApp(m.byNorm, normKey(low), a)
		}
	}
	m.pathCache = map[string]string{}
	m.loadedAt = time.Now()
}

func appendUniqueApp(idx map[string][]DesktopApp, key string, app DesktopApp) {
	if key == "" {
		return
	}
	for _, existing := range idx[key] {
		if existing.ID == app.ID {
			return
		}
	}
	idx[key] = append(idx[key], app)
}

func indexDesktopAliases(byIDLower, byNorm map[string][]DesktopApp, id string, app DesktopApp) {
	low := strings.ToLower(id)
	appendUniqueApp(byIDLower, low, app)
	appendUniqueApp(byNorm, normKey(low), app)

	// AppImageManager installs desktop files as "<app>-AM.desktop".
	if trimmed := strings.TrimSuffix(low, "-am"); trimmed != low && trimmed != "" {
		appendUniqueApp(byIDLower, trimmed, app)
		appendUniqueApp(byNorm, normKey(trimmed), app)
	}
	// Reverse-DNS ids such as org.kde.dolphin or net.lutris.Lutris.
	if dot := strings.LastIndexByte(low, '.'); dot >= 0 && dot+1 < len(low) {
		tail := low[dot+1:]
		if !genericNames[tail] {
			appendUniqueApp(byIDLower, tail, app)
			appendUniqueApp(byNorm, normKey(tail), app)
		}
	}
}

func indexWMClass(byWMClass, byNorm map[string][]DesktopApp, wm string, app DesktopApp) {
	low := strings.ToLower(wm)
	appendUniqueApp(byWMClass, low, app)
	appendUniqueApp(byNorm, normKey(low), app)
	if dot := strings.LastIndexByte(low, '.'); dot >= 0 && dot+1 < len(low) {
		tail := low[dot+1:]
		if !genericNames[tail] {
			appendUniqueApp(byWMClass, tail, app)
			appendUniqueApp(byNorm, normKey(tail), app)
		}
	}
}

func normKey(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	out := b.String()
	if len(out) < 3 || genericNames[out] {
		return ""
	}
	return out
}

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

// Apps returns the installed apps.
func (m *Matcher) Apps() []DesktopApp { return m.apps }

// TakeWarnings returns and clears non-fatal issues.
func (m *Matcher) TakeWarnings() []string {
	w := m.warnings
	m.warnings = nil
	return w
}

// appsRefreshInterval bounds how often the installed-app set is rescanned so
// packages installed while mcmon is running appear without a restart. Match
// runs on a single goroutine, so Reload needs no lock.
const appsRefreshInterval = 30 * time.Second

// Match returns one App per application that owns running processes.
func (m *Matcher) Match(procs map[uint32]*models.Process) []models.App {
	if time.Since(m.loadedAt) >= appsRefreshInterval {
		m.Reload()
	}
	attributed := map[string]*models.App{}
	addDesktop := func(id string, pids []uint32, source string) {
		app, ok := m.byID[id]
		if !ok {
			return
		}
		if a := attributed[id]; a != nil {
			// An app found through cgroups is never augmented by executable matching.
			if a.Source == "cgroup" {
				return
			}
			a.PIDs = append(a.PIDs, pids...)
			return
		}
		attributed[id] = &models.App{
			ID:      id,
			Name:    app.Name,
			Command: app.Command,
			Source:  source,
			PIDs:    append([]uint32(nil), pids...),
		}
	}

	for _, cg := range m.cgroupApps(procs) {
		if cg.desktopID != "" {
			addDesktop(cg.desktopID, cg.pids, "cgroup")
			continue
		}
		if a := attributed[cg.id]; a != nil {
			a.PIDs = append(a.PIDs, cg.pids...)
			continue
		}
		attributed[cg.id] = &models.App{
			ID:      cg.id,
			Name:    cg.name,
			Command: cg.command,
			Source:  "cgroup",
			PIDs:    append([]uint32(nil), cg.pids...),
		}
	}

	claimed := map[uint32]bool{}
	for _, a := range attributed {
		for _, p := range a.PIDs {
			claimed[p] = true
		}
	}

	exeApps := map[string][]uint32{}
	cache := map[string]string{}
	for pid, p := range procs {
		if p == nil || claimed[pid] {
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
			if _, exists := attributed[norm]; exists {
				continue
			}
			app := m.byID[id]
			attributed[norm] = &models.App{
				ID:      norm,
				Name:    app.Name,
				Command: app.Command,
				Source:  "exe",
				PIDs:    uniqSorted(pids),
			}
			continue
		}
		addDesktop(id, pids, "exe")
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

func (m *Matcher) matchProcess(p *models.Process, cache map[string]string) (string, bool) {
	exe := strings.TrimSuffix(p.Exe, " (deleted)")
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
		id, ok, stop := m.matchExecutable(exe, p, cache)
		if ok {
			return id, true
		}
		if stop {
			return "", false
		}
	}
	if id, ok := m.matchArgv(p, exe); ok {
		return id, true
	}
	// Last resort: bundled apps whose binary lives inside a named directory
	// (e.g. /opt/onlyoffice/desktopeditors/DesktopEditors or /usr/share/vscodium/codium).
	if exe != "" && !isInterpreter(filepath.Base(exe)) {
		if id, ok := m.matchBundleDir(exe, p.Cmd); ok {
			return id, true
		}
	}
	return "", false
}

// matchExecutable resolves one executable path against installed apps. stop is
// true when an exact byExec entry was ambiguous and disambiguation failed,
// preventing fallback heuristics from overriding an explicit tie.
func (m *Matcher) matchExecutable(exe string, p *models.Process, cache map[string]string) (id string, ok, stop bool) {
	if cached, found := cache[exe]; found {
		switch cached {
		case "":
		case ambiguous:
			if app, matched := argvDisambiguate(m.byExec[exe], p.Cmd); matched {
				return app.ID, true, true
			}
			return "", false, true
		default:
			return cached, true, true
		}
	} else {
		cands := m.byExec[exe]
		switch len(cands) {
		case 0:
			cache[exe] = ""
		case 1:
			// An interpreter binary (e.g. python3 -> python3.12) may be shared
			// with unrelated scripts; require argv matching instead of claiming
			// every process running that interpreter.
			if isInterpreter(filepath.Base(exe)) {
				cache[exe] = ambiguous
				if app, matched := argvDisambiguate(cands, p.Cmd); matched {
					return app.ID, true, true
				}
				return "", false, false
			}
			cache[exe] = cands[0].ID
			return cands[0].ID, true, true
		default:
			cache[exe] = ambiguous
			if app, matched := argvDisambiguate(cands, p.Cmd); matched {
				return app.ID, true, true
			}
			return "", false, true
		}
	}

	base := filepath.Base(exe)
	// Direct basename beats execExceptions so distros shipping firefox-bin.desktop
	// are not redirected to a nonexistent firefox.desktop.
	if id, ok := m.matchBase(base, p.Cmd); ok {
		return id, true, false
	}
	if repl, ok := execExceptions[base]; ok {
		if id, ok := m.matchBase(repl, p.Cmd); ok {
			return id, true, false
		}
	}
	if !isInterpreter(base) {
		if id, ok := m.matchFallbackName(base, p.Cmd); ok {
			return id, true, false
		}
	}
	return "", false, false
}

func (m *Matcher) matchBase(base string, cmdline []string) (string, bool) {
	cands := m.byBase[base]
	return pickCandidate(cands, cmdline)
}

func (m *Matcher) matchFallbackName(name string, cmdline []string) (string, bool) {
	low := strings.ToLower(name)
	if low == "" || genericNames[low] || isInterpreter(low) {
		return "", false
	}
	if id, ok := pickCandidate(m.byBaseLower[low], cmdline); ok {
		return id, true
	}
	if id, ok := pickCandidate(m.byWMClass[low], cmdline); ok {
		return id, true
	}
	if id, ok := pickCandidate(m.byIDLower[low], cmdline); ok {
		return id, true
	}
	if nk := normKey(low); nk != "" && len(m.byNorm[nk]) == 1 {
		return m.byNorm[nk][0].ID, true
	}
	return "", false
}

func pickCandidate(cands []DesktopApp, cmdline []string) (string, bool) {
	switch len(cands) {
	case 0:
		return "", false
	case 1:
		return cands[0].ID, true
	default:
		if app, ok := argvDisambiguate(cands, cmdline); ok {
			return app.ID, true
		}
		return "", false
	}
}

func (m *Matcher) matchBundleDir(exe string, cmdline []string) (string, bool) {
	dir := filepath.Dir(exe)
	for depth := 0; depth < 3 && dir != "" && dir != "/" && dir != "."; depth++ {
		seg := filepath.Base(dir)
		dir = filepath.Dir(dir)
		low := strings.ToLower(seg)
		if genericDirs[low] {
			continue
		}
		// AppImage FUSE mount points look like ".mount_<Prefix><6 random chars>".
		if strings.HasPrefix(low, ".mount_") {
			continue
		}
		if id, ok := m.matchFallbackName(seg, cmdline); ok {
			return id, true
		}
	}
	return "", false
}

var scriptSuffixes = []string{
	".sh", ".bash", ".zsh", ".fish", ".py", ".pl", ".rb", ".js", ".mjs",
	".jar", ".asar", ".exe", ".appimage",
}

func (m *Matcher) matchArgv(p *models.Process, exe string) (string, bool) {
	if id, ok := m.matchFlatpakArgv(p.Cmd); ok {
		return id, true
	}
	var names []string
	seen := map[string]bool{}
	add := func(raw string) {
		if raw == "" || strings.HasPrefix(raw, "-") {
			return
		}
		// Windows paths under Wine use backslashes.
		raw = strings.ReplaceAll(raw, "\\", "/")
		base := filepath.Base(raw)
		if base == "" || base == "." || base == "/" {
			return
		}
		// Electron bundles pass .../resources/app.asar or .../app/main.js;
		// identify the app from its enclosing directory instead of "app.asar".
		lowBase := strings.ToLower(base)
		if lowBase == "app.asar" || lowBase == "main.js" || lowBase == "index.js" || lowBase == "apprun" {
			addBundleParentNames(raw, seen, &names)
			return
		}
		if !seen[base] {
			seen[base] = true
			names = append(names, base)
		}
		for _, suf := range scriptSuffixes {
			if strings.HasSuffix(lowBase, suf) {
				stem := base[:len(base)-len(suf)]
				if stem != "" && !seen[stem] {
					seen[stem] = true
					names = append(names, stem)
				}
			}
		}
	}

	if len(p.Cmd) > 0 {
		argv0 := filepath.Base(strings.ReplaceAll(p.Cmd[0], "\\", "/"))
		add(p.Cmd[0])
		if isInterpreter(argv0) || (exe != "" && isInterpreter(filepath.Base(exe))) {
			scanInterpreterArgs(p.Cmd[1:], add)
		}
	}
	if p.Name != "" && !isInterpreter(p.Name) && !genericNames[strings.ToLower(p.Name)] {
		add(p.Name)
	}

	for _, name := range names {
		if id, ok := m.matchBase(name, p.Cmd); ok {
			return id, true
		}
	}
	for _, name := range names {
		if id, ok := m.matchFallbackName(name, p.Cmd); ok {
			return id, true
		}
	}
	return "", false
}

// matchFlatpakArgv matches Flatpak launcher and bwrap invocations even when
// processes are not placed in a systemd app.slice cgroup.
func (m *Matcher) matchFlatpakArgv(cmd []string) (string, bool) {
	if len(cmd) < 2 {
		return "", false
	}
	argv0 := filepath.Base(cmd[0])
	switch argv0 {
	case "flatpak":
		if cmd[1] != "run" {
			return "", false
		}
		for _, tok := range cmd[2:] {
			if strings.HasPrefix(tok, "-") || strings.HasPrefix(tok, "@@") {
				continue
			}
			if id, ok := m.resolveDesktopID(tok); ok {
				return id, true
			}
		}
	case "bwrap":
		for i := 1; i+2 < len(cmd); i++ {
			if cmd[i] == "--setenv" && cmd[i+1] == "FLATPAK_ID" {
				if id, ok := m.resolveDesktopID(cmd[i+2]); ok {
					return id, true
				}
			}
		}
	}
	return "", false
}

func scanInterpreterArgs(args []string, add func(string)) {
	for i := 0; i < len(args); i++ {
		tok := args[i]
		if tok == "--" {
			if i+1 < len(args) {
				add(args[i+1])
			}
			return
		}
		// Inline shell/script code (-c "sleep 1") is not a script file path.
		if tok == "-c" || tok == "-e" || tok == "--eval" {
			return
		}
		if tok == "-jar" || tok == "-m" {
			if i+1 < len(args) {
				add(args[i+1])
			}
			return
		}
		if strings.HasPrefix(tok, "-") {
			// Skip a value token for flags that take a separate argument.
			if flagTakesValue[tok] {
				i++
			}
			continue
		}
		// Skip env assignments (FOO=bar) passed to env/wrappers.
		if strings.Contains(tok, "=") && !strings.Contains(tok, "/") {
			continue
		}
		add(tok)
		return
	}
}

func addBundleParentNames(path string, seen map[string]bool, names *[]string) {
	dir := filepath.Dir(path)
	for depth := 0; depth < 3 && dir != "" && dir != "/" && dir != "."; depth++ {
		seg := filepath.Base(dir)
		dir = filepath.Dir(dir)
		low := strings.ToLower(seg)
		if genericDirs[low] {
			continue
		}
		if !seen[seg] {
			seen[seg] = true
			*names = append(*names, seg)
		}
		return
	}
}

type cgroupEntry struct {
	id        string
	desktopID string
	name      string
	command   string
	pids      []uint32
}

func (m *Matcher) resolveDesktopID(id string) (string, bool) {
	if _, ok := m.byID[id]; ok {
		return id, true
	}
	low := strings.ToLower(id)
	if cands := m.byIDLower[low]; len(cands) == 1 {
		return cands[0].ID, true
	}
	if cands := m.byWMClass[low]; len(cands) == 1 {
		return cands[0].ID, true
	}
	return "", false
}

func (m *Matcher) cgroupApps(procs map[uint32]*models.Process) []cgroupEntry {
	base := filepath.Join(m.opts.SysRoot, "fs", "cgroup", "user.slice",
		"user-"+strconv.Itoa(m.opts.UID)+".slice",
		"user@"+strconv.Itoa(m.opts.UID)+".service", "app.slice")
	var out []cgroupEntry
	m.scanCgroupDir(base, procs, 0, &out)
	return out
}

func (m *Matcher) scanCgroupDir(dir string, procs map[uint32]*models.Process, depth int, out *[]cgroupEntry) {
	if depth > 3 {
		return
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		isSlice := strings.HasSuffix(name, ".slice")
		isScope := strings.HasSuffix(name, ".scope")
		isService := strings.HasSuffix(name, ".service")
		if !isSlice && !isScope && !isService {
			continue
		}
		full := filepath.Join(dir, name)
		id := m.appIDFromUnit(name)
		if id == "" {
			if isSlice {
				m.scanCgroupDir(full, procs, depth+1, out)
			}
			continue
		}
		if deskID, ok := m.resolveDesktopID(id); ok {
			pids := filterLivePIDs(readCgroupPIDs(full), procs)
			if len(pids) == 0 {
				continue
			}
			*out = append(*out, cgroupEntry{id: deskID, desktopID: deskID, pids: pids})
			continue
		}
		// Nested grouping slices (e.g. app-graphical.slice under uwsm) contain
		// per-app scopes/services inside them.
		if isSlice {
			m.scanCgroupDir(full, procs, depth+1, out)
			continue
		}
		// Explicit app scopes in app.slice (app-*, flatpak-*, snap.*) represent
		// launcher-started apps even when no .desktop entry exists for them.
		if !isScope || !isExplicitAppScope(name) {
			continue
		}
		if m.hiddenIDs[id] || m.hiddenIDs[strings.ToLower(id)] {
			continue
		}
		pids := filterLivePIDs(readCgroupPIDs(full), procs)
		if len(pids) == 0 {
			continue
		}
		*out = append(*out, cgroupEntry{
			id:      id,
			name:    prettyScopeName(id),
			command: primaryScopeCommand(pids, procs),
			pids:    pids,
		})
	}
}

func isExplicitAppScope(unit string) bool {
	return strings.HasPrefix(unit, "app-") ||
		strings.HasPrefix(unit, "apps-") ||
		strings.HasPrefix(unit, "flatpak-") ||
		strings.HasPrefix(unit, "snap.")
}

func filterLivePIDs(pids []uint32, procs map[uint32]*models.Process) []uint32 {
	if len(procs) == 0 {
		return pids
	}
	out := make([]uint32, 0, len(pids))
	for _, pid := range pids {
		if procs[pid] != nil {
			out = append(out, pid)
		}
	}
	return out
}

func prettyScopeName(id string) string {
	s := id
	if dot := strings.LastIndexByte(s, '.'); dot >= 0 && dot+1 < len(s) {
		s = s[dot+1:]
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' })
	if len(parts) == 0 {
		return id
	}
	for i, p := range parts {
		runes := []rune(p)
		if len(runes) > 0 && unicode.IsLower(runes[0]) {
			runes[0] = unicode.ToUpper(runes[0])
			parts[i] = string(runes)
		}
	}
	return strings.Join(parts, " ")
}

func primaryScopeCommand(pids []uint32, procs map[uint32]*models.Process) string {
	for _, pid := range pids {
		if p := procs[pid]; p != nil && p.Exe != "" {
			return strings.TrimSuffix(p.Exe, " (deleted)")
		}
	}
	return ""
}

func (m *Matcher) appIDFromUnit(unit string) string {
	if strings.HasPrefix(unit, "snap.") {
		return SnapAppID(unit)
	}
	return AppIDFromUnit(unit)
}

// SnapAppID derives an app id from a snap scope name such as
// snap.firefox.firefox-<uuid>.scope by cutting the trailing UUID at the fifth
// hyphen counted from the end.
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

func readCgroupPIDs(dir string) []uint32 {
	var out []uint32
	var walk func(string)
	walk = func(d string) {
		if b, err := os.ReadFile(filepath.Join(d, "cgroup.procs")); err == nil {
			for line := range strings.SplitSeq(string(b), "\n") {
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
	slices.Sort(out)
	return out
}

func uniqSorted(in []uint32) []uint32 {
	slices.Sort(in)
	out := in[:0]
	for i, v := range in {
		if i == 0 || v != out[len(out)-1] {
			out = append(out, v)
		}
	}
	return out
}
