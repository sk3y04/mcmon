package appmatch

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sk3y04/mcmon/internal/models"
)

// env builds a temp bin dir plus user/system data dirs.
type env struct {
	root string
	bin  string
	user string
	sys  string
}

func newEnv(t *testing.T) env {
	t.Helper()
	root := t.TempDir()
	e := env{root: root, bin: filepath.Join(root, "bin"),
		user: filepath.Join(root, "user-share"), sys: filepath.Join(root, "usr-share")}
	for _, d := range []string{e.bin, filepath.Join(e.user, "applications"), filepath.Join(e.sys, "applications")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e env) exe(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(e.bin, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func (e env) link(t *testing.T, name, target string) {
	t.Helper()
	if err := os.Symlink(target, filepath.Join(e.bin, name)); err != nil {
		t.Fatal(err)
	}
}

func (e env) desktop(t *testing.T, dir, id, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "applications", id+".desktop"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e env) matcher(t *testing.T) *Matcher {
	t.Helper()
	return NewMatcher(Options{
		ProcRoot: filepath.Join(e.root, "proc"),
		SysRoot:  filepath.Join(e.root, "sys"),
		DataDirs: []string{e.user, e.sys},
		PathEnv:  e.bin,
		UID:      1000,
	})
}

// TestMatcherReloadsInstalledApps is the regression test for the frozen app
// set: an app installed while mcmon runs must appear once the refresh interval
// elapses, without restarting the monitor.
func TestMatcherReloadsInstalledApps(t *testing.T) {
	e := newEnv(t)
	exe := e.exe(t, "newapp")
	m := e.matcher(t)
	procs := map[uint32]*models.Process{
		500: {PID: 500, Name: "newapp", Exe: exe, State: models.StateSleeping},
	}
	if apps := m.Match(procs); len(apps) != 0 {
		t.Fatalf("app not installed yet, matched %+v", apps)
	}
	e.desktop(t, e.user, "newapp", "[Desktop Entry]\nType=Application\nName=New App\nExec=newapp\n")
	// Inside the refresh window the cached set is served.
	if apps := m.Match(procs); len(apps) != 0 {
		t.Fatalf("reload fired early: %+v", apps)
	}
	m.loadedAt = m.loadedAt.Add(-appsRefreshInterval)
	apps := m.Match(procs)
	if len(apps) != 1 || apps[0].ID != "newapp" {
		t.Fatalf("installed app never appeared: %+v", apps)
	}
}

func TestResolveExec(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "myapp")
	python := e.exe(t, "python3.12")
	e.link(t, "python3", python)
	bash := e.exe(t, "bash")
	e.link(t, "sh", bash)
	e.exe(t, "evince")

	cases := []struct {
		exec     string
		wantPath string
		wantArgs []string
	}{
		{"flatpak run org.example.App", "", nil},
		{"snap run firefox", "", nil},
		{"env LANG=C myapp --foo", filepath.Join(e.bin, "myapp"), []string{"myapp", "--foo"}},
		{"python3 /opt/tool.py", python, []string{"python3", "/opt/tool.py"}},
		{"-x myapp --bar", filepath.Join(e.bin, "myapp"), []string{"myapp", "--bar"}},
		{"sh -c true", "", nil},
		{"evince %U", filepath.Join(e.bin, "evince"), []string{"evince", "%U"}},
		{"does-not-exist %U", "", nil},
	}
	for _, c := range cases {
		got := ResolveExec(c.exec, e.bin)
		if got.Path != c.wantPath {
			t.Errorf("ResolveExec(%q).Path = %q, want %q", c.exec, got.Path, c.wantPath)
		}
		if len(got.Args) != len(c.wantArgs) {
			t.Errorf("ResolveExec(%q).Args = %v, want %v", c.exec, got.Args, c.wantArgs)
			continue
		}
		for i := range got.Args {
			if got.Args[i] != c.wantArgs[i] {
				t.Errorf("ResolveExec(%q).Args = %v, want %v", c.exec, got.Args, c.wantArgs)
				break
			}
		}
	}
}

func TestDesktopParsing(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "evince")
	e.exe(t, "myapp")
	e.exe(t, "python3.12")
	e.link(t, "python3", filepath.Join(e.bin, "python3.12"))

	e.desktop(t, e.user, "org.gnome.Evince",
		"[Desktop Entry]\nName=Document Viewer\nExec=evince %U\nType=Application\n")
	e.desktop(t, e.user, "hidden",
		"[Desktop Entry]\nName=Hidden\nExec=evince\nType=Application\nNoDisplay=true\n")
	e.desktop(t, e.user, "crlf",
		"[Desktop Entry]\r\nName=CRLF\r\nExec=evince\r\nType=Application\r\n")
	e.desktop(t, e.user, "localised",
		"[Desktop Entry]\nName[de]=Foo\nName=Foo\nExec=myapp\nType=Application\n")
	e.desktop(t, e.user, "twoexec",
		"[Desktop Entry]\nName=Two\nExec=env LANG=C myapp --foo\nType=Application\n")
	e.desktop(t, e.user, "flatpak",
		"[Desktop Entry]\nName=Flat\nExec=flatpak run org.example.App\nType=Application\n")
	e.desktop(t, e.user, "py",
		"[Desktop Entry]\nName=Py\nExec=python3 /opt/tool.py\nType=Application\n")
	e.desktop(t, e.user, "guake-prefs",
		"[Desktop Entry]\nName=Guake prefs\nExec=myapp\nType=Application\n")
	// The same id in the system dir must lose against the user dir.
	e.desktop(t, e.user, "dup", "[Desktop Entry]\nName=User Dup\nExec=myapp\nType=Application\n")
	e.desktop(t, e.sys, "dup", "[Desktop Entry]\nName=System Dup\nExec=myapp\nType=Application\n")
	e.desktop(t, e.sys, "onlys",
		"[Desktop Entry]\nName=Only System\nExec=myapp\nType=Application\n")

	m := e.matcher(t)
	byID := map[string]DesktopApp{}
	for _, a := range m.Apps() {
		byID[a.ID] = a
	}
	if _, ok := byID["org.gnome.Evince"]; !ok {
		t.Error("org.gnome.Evince missing")
	}
	if _, ok := byID["hidden"]; ok {
		t.Error("NoDisplay=true must be excluded")
	}
	if _, ok := byID["crlf"]; ok {
		t.Error("CRLF files must not match [Desktop Entry]")
	}
	if byID["localised"].Name != "Foo" {
		t.Errorf("localised name = %q", byID["localised"].Name)
	}
	if byID["twoexec"].Command != filepath.Join(e.bin, "myapp") {
		t.Errorf("twoexec command = %q", byID["twoexec"].Command)
	}
	if byID["flatpak"].Command != "" {
		t.Errorf("flatpak must be exec=none, got %q", byID["flatpak"].Command)
	}
	if filepath.Base(byID["py"].Command) != "python3.12" {
		t.Errorf("py command = %q (python3.12 is not in CMDLINE_PROGRAMS)", byID["py"].Command)
	}
	if _, ok := byID["guake-prefs"]; ok {
		t.Error("ignore-list entry must be removed")
	}
	if byID["dup"].Name != "User Dup" {
		t.Errorf("user data dir must win: %q", byID["dup"].Name)
	}
	if _, ok := byID["onlys"]; !ok {
		t.Error("system-only app missing")
	}
	// CRLF: the group header never matches, so no Name/Exec is found either.
}

func TestExecDisambiguation(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "firefox")
	e.exe(t, "firefox-bin")
	e.desktop(t, e.user, "firefox",
		"[Desktop Entry]\nName=Firefox\nExec=firefox %u\nType=Application\n")
	e.desktop(t, e.user, "firefox-private",
		"[Desktop Entry]\nName=Firefox Private\nExec=firefox --private-window %u\nType=Application\n")

	m := e.matcher(t)
	procs := map[uint32]*models.Process{
		1: {PID: 1, Exe: filepath.Join(e.bin, "firefox"), Cmd: []string{"firefox"}},
		2: {PID: 2, Exe: filepath.Join(e.bin, "firefox"),
			Cmd: []string{"firefox", "--private-window", "about:blank"}},
		3: {PID: 3, Exe: filepath.Join(e.bin, "firefox-bin"), Cmd: []string{"firefox-bin"}},
	}
	apps := m.Match(procs)
	got := map[string][]uint32{}
	for _, a := range apps {
		got[a.ID] = a.PIDs
	}
	if len(got["firefox"]) != 2 || got["firefox"][0] != 1 || got["firefox"][1] != 3 {
		t.Errorf("firefox pids = %v", got["firefox"])
	}
	if len(got["firefox-private"]) != 1 || got["firefox-private"][0] != 2 {
		t.Errorf("firefox-private pids = %v", got["firefox-private"])
	}
	// firefox-bin goes through the exceptions table to the "firefox" basename;
	// cmdline carries no --private-window, so the private entry does not
	// qualify and the plain firefox entry wins.
	if len(got["firefox"]) != 2 || got["firefox"][1] != 3 {
		t.Errorf("firefox-bin must map to firefox: %v", got["firefox"])
	}
}

func TestCgroupMatching(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "evince")
	e.desktop(t, e.user, "org.gnome.Evince",
		"[Desktop Entry]\nName=Document Viewer\nExec=evince %U\nType=Application\n")

	appSlice := filepath.Join(e.root, "sys", "fs", "cgroup", "user.slice", "user-1000.slice",
		"user@1000.service", "app.slice")
	unit := filepath.Join(appSlice, "app-gnome-org.gnome.Evince@12345.service")
	for _, d := range []string{unit, filepath.Join(unit, "child")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(unit, "cgroup.procs"), []byte("300\n301\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unit, "child", "cgroup.procs"), []byte("302\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := e.matcher(t)
	procs := map[uint32]*models.Process{
		300: {PID: 300, Exe: filepath.Join(e.bin, "evince")},
		301: {PID: 301, Exe: filepath.Join(e.bin, "evince")},
		302: {PID: 302, Exe: filepath.Join(e.bin, "evince")},
		303: {PID: 303, Exe: filepath.Join(e.bin, "evince")},
	}
	apps := m.Match(procs)
	if len(apps) != 1 {
		t.Fatalf("apps = %+v", apps)
	}
	a := apps[0]
	if a.Source != "cgroup" {
		t.Errorf("source = %s", a.Source)
	}
	if len(a.PIDs) != 3 || a.PIDs[0] != 300 || a.PIDs[2] != 302 {
		t.Errorf("pids = %v", a.PIDs)
	}
}

func TestNoCgroupTreeFallsBackToExec(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "evince")
	e.desktop(t, e.user, "org.gnome.Evince",
		"[Desktop Entry]\nName=Document Viewer\nExec=evince\nType=Application\n")
	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{7: {PID: 7, Exe: filepath.Join(e.bin, "evince")}})
	if len(apps) != 1 || apps[0].Source != "exe" || len(apps[0].PIDs) != 1 {
		t.Fatalf("apps = %+v", apps)
	}
}

func TestSnapAppID(t *testing.T) {
	cases := map[string]string{
		"snap.firefox.firefox-1234-5678-90ab-cdef-1234567890ab.scope":                   "firefox_firefox",
		"snap.gnome-calculator.gnome-calculator-1111-2222-3333-4444-555555555555.scope": "gnome-calculator_gnome-calculator",
		"snap.foo.bar.scope":        "foo_bar",
		"app-gnome-firefox-1.scope": "",
	}
	for in, want := range cases {
		if got := SnapAppID(in); got != want {
			t.Errorf("SnapAppID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestIDNormalisation(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "gnome-system-monitor-kde")
	e.desktop(t, e.user, "gnome-system-monitor-kde",
		"[Desktop Entry]\nName=System Monitor\nExec=gnome-system-monitor-kde\nType=Application\n")
	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		9: {PID: 9, Exe: filepath.Join(e.bin, "gnome-system-monitor-kde")},
	})
	if len(apps) != 1 || apps[0].ID != "org.gnome.SystemMonitor" {
		t.Fatalf("apps = %+v", apps)
	}
}

func TestAmbiguousEqualScoresDropped(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "app")
	e.desktop(t, e.user, "a1", "[Desktop Entry]\nName=A1\nExec=app --same\nType=Application\n")
	e.desktop(t, e.user, "a2", "[Desktop Entry]\nName=A2\nExec=app --same\nType=Application\n")
	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		5: {PID: 5, Exe: filepath.Join(e.bin, "app"), Cmd: []string{"app", "--same"}},
	})
	if len(apps) != 0 {
		t.Fatalf("tie must drop attribution: %+v", apps)
	}
}

// TestBinaryNamedDesktopEntryBeatsException covers distros that ship the real
// binary as the desktop entry (firefox-bin.desktop): the firefox-bin->firefox
// exception must not shadow the direct basename match.
func TestBinaryNamedDesktopEntryBeatsException(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "firefox-bin") // the desktop entry's wrapper script
	// The running process is the real binary elsewhere, same basename.
	realBin := filepath.Join(e.root, "opt", "firefox", "firefox-bin")
	if err := os.MkdirAll(filepath.Dir(realBin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(realBin, []byte{0x7f, 'E', 'L', 'F'}, 0o755); err != nil {
		t.Fatal(err)
	}
	e.desktop(t, e.user, "firefox-bin",
		"[Desktop Entry]\nName=Mozilla Firefox (bin)\nExec=firefox-bin --name=firefox-bin %u\nType=Application\n")
	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		10: {PID: 10, Exe: realBin, Cmd: []string{"firefox-bin", "--name=firefox-bin"}},
		11: {PID: 11, Exe: realBin, Cmd: []string{"firefox-bin", "--name=firefox-bin", "-contentproc"}},
	})
	if len(apps) != 1 || apps[0].ID != "firefox-bin" {
		t.Fatalf("apps = %+v", apps)
	}
	if len(apps[0].PIDs) != 2 || apps[0].PIDs[0] != 10 || apps[0].PIDs[1] != 11 {
		t.Fatalf("pids = %v", apps[0].PIDs)
	}
}

// TestWrapperScriptMatchesByArgv covers Steam: the desktop entry runs
// steam.sh under bash, so neither the executable nor the comm name identifies
// the app — only argv does.
func TestWrapperScriptMatchesByArgv(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "steam")
	bash := e.exe(t, "bash")
	e.desktop(t, e.user, "steam",
		"[Desktop Entry]\nName=Steam\nExec=steam %U\nType=Application\n")
	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		// Executed script: cmdline[0] is the script itself.
		20: {PID: 20, Exe: bash, Cmd: []string{"/home/u/.local/share/Steam/steam.sh", "-s"}},
		// Interpreter form: bash /path/steam.sh.
		21: {PID: 21, Exe: bash, Cmd: []string{"/bin/bash", "/home/u/.local/share/Steam/steam.sh", "-s"}},
		// An unrelated shell must not be swept in.
		22: {PID: 22, Exe: bash, Cmd: []string{"bash", "-c", "sleep 1"}},
	})
	if len(apps) != 1 || apps[0].ID != "steam" {
		t.Fatalf("apps = %+v", apps)
	}
	if len(apps[0].PIDs) != 2 || apps[0].PIDs[0] != 20 || apps[0].PIDs[1] != 21 {
		t.Fatalf("pids = %v", apps[0].PIDs)
	}
}

func TestVersionedInterpreterAndJavaAndElectron(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "lutris")
	py313 := e.exe(t, "python3.13")
	java := e.exe(t, "java")
	electron := e.exe(t, "electron32")
	e.exe(t, "sklauncher")
	e.exe(t, "vesktop")

	e.desktop(t, e.sys, "net.lutris.Lutris",
		"[Desktop Entry]\nName=Lutris\nExec=lutris %U\nType=Application\nStartupWMClass=net.lutris.Lutris\n")
	e.desktop(t, e.sys, "sklauncher-AM",
		"[Desktop Entry]\nName=SKlauncher\nExec=sklauncher %U\nType=Application\n")
	e.desktop(t, e.sys, "vesktop",
		"[Desktop Entry]\nName=Vesktop\nExec=vesktop %U\nType=Application\n")

	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		10: {PID: 10, Name: "lutris", Exe: py313, Cmd: []string{py313, "-s", "/usr/bin/lutris"}},
		11: {PID: 11, Name: "java", Exe: java, Cmd: []string{java, "-Xmx2G", "-jar", "/opt/sklauncher/SKlauncher.jar"}},
		12: {PID: 12, Name: "electron", Exe: electron, Cmd: []string{electron, "/usr/lib/vesktop/resources/app.asar"}},
		13: {PID: 13, Name: "python3.13", Exe: py313, Cmd: []string{py313, "-c", "import lutris"}},
	})
	got := map[string][]uint32{}
	for _, a := range apps {
		got[a.ID] = a.PIDs
	}
	if len(got["net.lutris.Lutris"]) != 1 || got["net.lutris.Lutris"][0] != 10 {
		t.Fatalf("lutris match = %v, want [10] (inline -c must not match)", got["net.lutris.Lutris"])
	}
	if len(got["sklauncher-AM"]) != 1 || got["sklauncher-AM"][0] != 11 {
		t.Fatalf("sklauncher match = %v, want [11]", got["sklauncher-AM"])
	}
	if len(got["vesktop"]) != 1 || got["vesktop"][0] != 12 {
		t.Fatalf("vesktop match = %v, want [12]", got["vesktop"])
	}
}

func TestWrapperScriptWMClassDeletedAndSubdirs(t *testing.T) {
	e := newEnv(t)
	wrapper := filepath.Join(e.bin, "onlyoffice-desktopeditors")
	if err := os.WriteFile(wrapper, []byte("#!/bin/sh\nAPP_PATH=/opt/onlyoffice/desktopeditors\nexec $APP_PATH/DesktopEditors \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	e.exe(t, "vscodium")
	e.exe(t, "mission-center")
	e.exe(t, "discord")
	e.exe(t, "subapp")

	e.desktop(t, e.sys, "onlyoffice-desktopeditors",
		"[Desktop Entry]\nName=ONLYOFFICE\nExec=/usr/bin/onlyoffice-desktopeditors %U\nType=Application\nStartupWMClass=ONLYOFFICE\n")
	// Point Exec at the temp wrapper script so wrapperExecTarget inspects it.
	e.desktop(t, e.user, "onlyoffice-desktopeditors",
		"[Desktop Entry]\nName=ONLYOFFICE\nExec="+wrapper+" %U\nType=Application\nStartupWMClass=ONLYOFFICE\n")
	e.desktop(t, e.sys, "codium",
		"[Desktop Entry]\nName=VSCodium\nExec=vscodium --ozone-platform-hint=auto -- %F\nType=Application\nStartupWMClass=VSCodium\n")
	e.desktop(t, e.sys, "mission-center-AM",
		"[Desktop Entry]\nName=Mission Center\nExec=mission-center\nType=Application\nStartupWMClass=missioncenter\n")
	e.desktop(t, e.sys, "discord",
		"[Desktop Entry]\nName=Discord\nExec=discord\nType=Application\n")
	subDir := filepath.Join(e.sys, "applications", "kde")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "subapp.desktop"),
		[]byte("[Desktop Entry]\nName=Sub App\nExec=subapp\nType=Application\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		1: {PID: 1, Name: "DesktopEditors", Exe: "/opt/onlyoffice/desktopeditors/DesktopEditors"},
		2: {PID: 2, Name: "codium", Exe: "/usr/share/vscodium/codium"},
		3: {PID: 3, Name: "missioncenter", Exe: "/tmp/.mount_Missio123456/usr/bin/missioncenter"},
		4: {PID: 4, Name: "Discord", Exe: "/opt/discord/Discord (deleted)"},
		5: {PID: 5, Name: "subapp", Exe: filepath.Join(e.bin, "subapp")},
	})
	got := map[string][]uint32{}
	for _, a := range apps {
		got[a.ID] = a.PIDs
	}
	for id, wantPID := range map[string]uint32{
		"onlyoffice-desktopeditors": 1,
		"codium":                    2,
		"mission-center-AM":         3,
		"discord":                   4,
		"kde-subapp":                5,
	} {
		if len(got[id]) != 1 || got[id][0] != wantPID {
			t.Errorf("app %q pids = %v, want [%d]", id, got[id], wantPID)
		}
	}
}

func TestNestedCgroupSliceAndUnmatchedAppScope(t *testing.T) {
	e := newEnv(t)
	e.exe(t, "firefox")
	e.desktop(t, e.user, "firefox",
		"[Desktop Entry]\nName=Firefox\nExec=firefox\nType=Application\n")
	e.desktop(t, e.user, "org.freedesktop.Xwayland",
		"[Desktop Entry]\nName=Xwayland\nExec=firefox\nType=Application\nNoDisplay=true\n")

	appSlice := filepath.Join(e.root, "sys", "fs", "cgroup", "user.slice", "user-1000.slice",
		"user@1000.service", "app.slice")
	nested := filepath.Join(appSlice, "app-graphical.slice", "app-firefox-1234.scope")
	unmatched := filepath.Join(appSlice, "app-antigravity-211992.scope")
	hiddenScope := filepath.Join(appSlice, "app-org.freedesktop.Xwayland-99.scope")
	serviceUnit := filepath.Join(appSlice, "xdg-desktop-portal-gtk.service")
	for _, d := range []string{nested, unmatched, hiddenScope, serviceUnit} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range map[string]string{
		filepath.Join(nested, "cgroup.procs"):      "100\n",
		filepath.Join(unmatched, "cgroup.procs"):   "200\n",
		filepath.Join(hiddenScope, "cgroup.procs"): "300\n",
		filepath.Join(serviceUnit, "cgroup.procs"): "400\n",
	} {
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		100: {PID: 100, Name: "firefox", Exe: "/opt/firefox/firefox"},
		200: {PID: 200, Name: "antigravity", Exe: "/opt/antigravity/antigravity"},
		300: {PID: 300, Name: "Xwayland", Exe: "/usr/bin/Xwayland"},
		400: {PID: 400, Name: "xdg-desktop-portal", Exe: "/usr/libexec/xdg-desktop-portal-gtk"},
	})
	got := map[string]models.App{}
	for _, a := range apps {
		got[a.ID] = a
	}
	if a, ok := got["firefox"]; !ok || a.Source != "cgroup" || len(a.PIDs) != 1 || a.PIDs[0] != 100 {
		t.Fatalf("nested slice firefox = %+v", a)
	}
	if a, ok := got["antigravity"]; !ok || a.Source != "cgroup" || a.Name != "Antigravity" || len(a.PIDs) != 1 || a.PIDs[0] != 200 {
		t.Fatalf("unmatched app scope antigravity = %+v", a)
	}
	if _, ok := got["org.freedesktop.Xwayland"]; ok {
		t.Fatal("NoDisplay desktop entry must not be resurrected by app scope fallback")
	}
	if len(got) != 2 {
		t.Fatalf("unexpected apps: %+v", got)
	}
}

func TestFlatpakArgvMatchWithoutCgroup(t *testing.T) {
	e := newEnv(t)
	e.desktop(t, e.sys, "com.spotify.Client",
		"[Desktop Entry]\nName=Spotify\nExec=flatpak run com.spotify.Client %U\nType=Application\n")
	m := e.matcher(t)
	apps := m.Match(map[uint32]*models.Process{
		50: {PID: 50, Name: "bwrap", Exe: "/usr/bin/bwrap",
			Cmd: []string{"bwrap", "--ro-bind", "/", "/", "--setenv", "FLATPAK_ID", "com.spotify.Client", "spotify"}},
	})
	if len(apps) != 1 || apps[0].ID != "com.spotify.Client" {
		t.Fatalf("flatpak bwrap match = %+v", apps)
	}
}

func TestDataDirsIncludesHomeAndDeduplicates(t *testing.T) {
	got := DataDirs("/home/u", "", "/usr/local/share:/usr/share:/usr/share")
	want := []string{"/home/u/.local/share", "/usr/local/share", "/usr/share"}
	if len(got) != len(want) {
		t.Fatalf("DataDirs = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("DataDirs[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
