package appmatch

// Tables re-implemented from the specification (spec 1.11 step 0b), not copied
// from upstream source.

// opaque programs launch another application and cannot be matched by their own
// executable.
var opaque = set("flatpak", "snap")

// transparent programs are skipped and resolution continues with the next token.
var transparent = set("distrobox", "distrobox-enter", "env", "toolbox",
	"toolbox-enter", "toolbx", "toolbx-enter")

// cmdlinePrograms are interpreters and shell utilities: they are matched through
// their command line (argv disambiguation), never by executable.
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

// execExceptions map a process executable basename to the desktop app's
// executable basename.
var execExceptions = map[string]string{
	"firefox-bin":           "firefox",
	"oosplash":              "libreoffice",
	"soffice.bin":           "libreoffice",
	"resources-processes":   "resources",
	"gnome-terminal-server": "gnome-terminal",
	"chrome":                "google-chrome-stable",
}

// appIgnoreList entries are removed from the installed-apps map before matching.
var appIgnoreList = set(
	"guake-prefs",
	"org.codeberg.dnkl.foot-server",
	"org.codeberg.dnkl.footclient",
)

// idNormalisation rewrites ids after matching (spec 1.11 step 2.8).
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
