package appmatch

import "strings"

// Tables re-implemented from docs/SPEC.md §1.11 step 0b.

var opaque = set("flatpak", "snap")

var transparent = set("distrobox", "distrobox-enter", "env", "toolbox",
	"toolbox-enter", "toolbx", "toolbx-enter")

var cmdlinePrograms = set(
	"arch", "ash", "awk", "base32", "base64", "basename", "basenc", "bash", "cat",
	"chcon", "chgrp", "chmod", "chown", "chroot", "cksum", "comm", "cp", "csplit",
	"cut", "dash", "date", "dd", "df", "dircolors", "dirname", "dotnet", "du",
	"echo", "env", "expand", "expr", "factor", "false", "fish", "fmt", "fold",
	"groups", "hashsum", "head", "hostid", "hostname", "id", "install", "java",
	"join", "kill", "link", "ln", "logname", "ls", "lua", "md5sum", "mkdir",
	"mkfifo", "mknod", "mktemp", "more", "mv", "nice", "nl", "node", "nodejs",
	"nohup", "nproc", "numfmt", "od", "paste", "pathchk", "perl", "php", "pinky",
	"powershell", "pr", "printenv", "printf", "ptx", "pwd", "python", "python2",
	"python2.7", "python3", "readlink", "realpath", "relpath", "rm", "rmdir",
	"ruby", "runcon", "seq", "sh", "sha1sum", "sha224sum", "sha256sum",
	"sha384sum", "sha512sum", "shred", "shuf", "sleep", "sort", "split", "stat",
	"stdbuf", "stty", "sum", "sync", "tac", "tail", "tee", "test", "timeout",
	"touch", "tr", "true", "truncate", "tsort", "tty", "uname", "unexpand",
	"uniq", "unlink", "uptime", "users", "wc", "who", "whoami", "yes", "zsh",
)

var interpreterPrefixes = []string{
	"python2.", "python3.", "electron", "gjs", "node", "deno", "bun",
	"ruby", "perl", "lua", "php", "pwsh", "java", "wine", "proton",
}

var extraInterpreters = set(
	"bwrap", "flatpak", "gamemoderun", "mangohud", "prime-run", "steam-run",
	"xdg-open", "gio", "pkexec", "sudo", "doas",
)

// isInterpreter reports whether name is a runtime, shell, or wrapper whose
// target application lives in its arguments rather than its own executable.
func isInterpreter(name string) bool {
	low := strings.ToLower(name)
	if cmdlinePrograms[low] || extraInterpreters[low] {
		return true
	}
	for _, p := range interpreterPrefixes {
		if strings.HasPrefix(low, p) {
			return true
		}
	}
	return false
}

// flagTakesValue lists interpreter flags whose next argv token is an option
// value rather than the script path.
var flagTakesValue = set(
	"-cp", "-classpath", "--class-path", "-p", "--module-path",
	"-W", "-X", "-u", "-C", "--chdir", "--user",
)

// genericDirs are directory components that never identify a specific app.
var genericDirs = set(
	"usr", "bin", "sbin", "lib", "lib64", "lib32", "libexec", "opt", "local",
	"share", "var", "tmp", "home", "root", "etc", "run", "app", "apps",
	"resources", "bin64", "bin32", "linux", "x86_64-linux-gnu", "exports",
	"applications", "flatpak", "snap", "current", "active", "files",
)

// genericNames are process/class names too generic for fallback matching.
var genericNames = set(
	"exe", "main", "app", "application", "desktop", "launcher", "wrapper",
	"helper", "worker", "daemon", "server", "client", "service", "agent",
	"init", "systemd", "dbus-daemon", "thread", "pool", "renderer", "gpu",
	"utility", "sandbox", "zygote", "bin", "run", "start", "gui", "ui",
)

var execExceptions = map[string]string{
	"firefox-bin":           "firefox",
	"oosplash":              "libreoffice",
	"soffice.bin":           "libreoffice",
	"resources-processes":   "resources",
	"gnome-terminal-server": "gnome-terminal",
	"chrome":                "google-chrome-stable",
}

var appIgnoreList = set(
	"guake-prefs",
	"org.codeberg.dnkl.foot-server",
	"org.codeberg.dnkl.footclient",
)

var idNormalisation = map[string]string{
	"gnome-system-monitor-kde": "org.gnome.SystemMonitor",
}

func set(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}
