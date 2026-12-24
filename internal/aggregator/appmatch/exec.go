package appmatch

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// DefaultPathEnv is used when $PATH is unset (spec 1.11 step 0b).
const DefaultPathEnv = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/snap/bin"

// Exec is the resolved executable of a desktop entry.
type Exec struct {
	Path string   // canonical absolute path, "" when the entry cannot be matched by exec
	Args []string // original tokens from the resolving index onward
}

func defaultPath(pathEnv string) string {
	if pathEnv == "" {
		return DefaultPathEnv
	}
	return pathEnv
}

// ResolveExec resolves the executable and argument list from a desktop Exec line.
func ResolveExec(execLine, pathEnv string) Exec {
	pathEnv = defaultPath(pathEnv)
	tokens := splitExec(execLine)
	for i, tok := range tokens {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		resolved, ok := resolveToken(tok, pathEnv)
		if !ok {
			continue
		}
		name := filepath.Base(resolved)
		switch {
		case opaque[name]:
			return Exec{}
		case transparent[name]:
			continue
		case cmdlinePrograms[name]:
			return Exec{}
		}
		return Exec{Path: resolved, Args: tokens[i:]}
	}
	return Exec{}
}

// splitExec splits on ASCII whitespace while keeping double-quoted spans
// together (single quotes are kept verbatim per spec 1.11), dropping empties.
func splitExec(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (c == ' ' || c == '\t' || c == '\n' || c == '\r') {
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return out
}

func resolveToken(tok, pathEnv string) (string, bool) {
	var candidate string
	if filepath.IsAbs(tok) {
		if st, err := os.Stat(tok); err == nil && st.IsDir() {
			return "", false
		}
		candidate = tok
	} else {
		for _, dir := range filepath.SplitList(pathEnv) {
			if dir == "" {
				continue
			}
			p := filepath.Join(dir, tok)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				candidate = p
				break
			}
		}
	}
	if candidate == "" {
		return "", false
	}
	if resolved, err := filepath.EvalSymlinks(candidate); err == nil {
		candidate = resolved
	}
	if abs, err := filepath.Abs(candidate); err == nil {
		candidate = abs
	}
	return candidate, true
}

// SearchPath looks a bare name up in pathEnv and returns its canonical path.
func SearchPath(name, pathEnv string) (string, bool) {
	return resolveToken(name, defaultPath(pathEnv))
}

// wrapperExecTarget inspects a small #! launcher script for an explicit
// `exec .../<binary>` line so shell wrappers (such as onlyoffice-desktopeditors
// or vscodium) can still be associated with the real ELF binary they exec.
func wrapperExecTarget(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()

	st, err := f.Stat()
	if err != nil || st.IsDir() || st.Size() > 64*1024 {
		return ""
	}
	var buf [16 * 1024]byte
	n, _ := f.Read(buf[:])
	if n < 2 || buf[0] != '#' || buf[1] != '!' {
		return ""
	}
	lines := strings.Split(string(buf[:n]), "\n")
	for _, line := range slices.Backward(lines) {
		line := strings.TrimSpace(line)
		if !strings.HasPrefix(line, "exec ") && !strings.HasPrefix(line, "exec\t") {
			continue
		}
		fields := splitExec(line[4:])
		for _, tok := range fields {
			if strings.HasPrefix(tok, "-") || strings.Contains(tok, "=") {
				continue
			}
			base := filepath.Base(tok)
			if base == "" || base == "." || base == "/" || strings.ContainsAny(base, "$`'{}()[]*?;") {
				break
			}
			if isInterpreter(base) || opaque[base] || transparent[base] {
				continue
			}
			return base
		}
	}
	return ""
}

// argvDisambiguate picks the candidate whose required arguments are all present
// in cmdline, preferring the most requirements; a tie yields no candidate.
func argvDisambiguate(cands []DesktopApp, cmdline []string) (DesktopApp, bool) {
	type scored struct {
		app   DesktopApp
		score int
	}
	var best []scored
	bestScore := -1
	for _, c := range cands {
		required := requiredArgs(c.Exec.Args)
		if len(required) == 0 {
			if bestScore < 0 {
				best = []scored{{app: c, score: 0}}
				bestScore = 0
			} else if bestScore == 0 {
				best = append(best, scored{app: c, score: 0})
			}
			continue
		}
		if !containsAll(cmdline, required) {
			continue
		}
		if len(required) > bestScore {
			bestScore = len(required)
			best = []scored{{app: c, score: len(required)}}
		} else if len(required) == bestScore {
			best = append(best, scored{app: c, score: len(required)})
		}
	}
	if len(best) != 1 {
		return DesktopApp{}, false
	}
	return best[0].app, true
}

func requiredArgs(args []string) []string {
	if len(args) <= 1 {
		return nil
	}
	out := make([]string, 0, len(args)-1)
	for _, a := range args[1:] {
		if len(a) == 2 && a[0] == '%' {
			continue
		}
		out = append(out, a)
	}
	return out
}

func containsAll(haystack, needles []string) bool {
	if len(needles) == 0 {
		return true
	}
	for _, n := range needles {
		if !slices.Contains(haystack, n) {
			return false
		}
	}
	return true
}

func sortApps(apps []DesktopApp) {
	sort.Slice(apps, func(i, j int) bool { return apps[i].ID < apps[j].ID })
}
