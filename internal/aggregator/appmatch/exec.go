package appmatch

import (
	"os"
	"path/filepath"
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

// ResolveExec implements the exec-resolution rules of spec 1.11 step 0b.
func ResolveExec(execLine, pathEnv string) Exec {
	if pathEnv == "" {
		pathEnv = DefaultPathEnv
	}
	tokens := splitExec(execLine)
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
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

// splitExec splits on ASCII whitespace and trims double quotes (never single
// quotes), dropping empty tokens.
func splitExec(s string) []string {
	var out []string
	for _, f := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '\n' || r == '\r'
	}) {
		f = strings.Trim(f, `"`)
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

// resolveToken returns the canonical path of an executable token.
func resolveToken(tok, pathEnv string) (string, bool) {
	var candidate string
	if filepath.IsAbs(tok) {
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
	if pathEnv == "" {
		pathEnv = DefaultPathEnv
	}
	return resolveToken(name, pathEnv)
}

// argvDisambiguate picks the candidate whose required arguments are all present
// in cmdline, preferring the most requirements; a tie yields no candidate
// (spec 1.11 step 2.6).
func argvDisambiguate(cands []DesktopApp, cmdline []string) (DesktopApp, bool) {
	type scored struct {
		app   DesktopApp
		score int
	}
	var best []scored
	max := -1
	for _, c := range cands {
		required := requiredArgs(c.Exec.Args)
		if len(required) == 0 {
			// No distinguishing arguments: everything ties at 0, so this
			// candidate cannot win on its own unless it is the only one.
			if max < 0 {
				best = []scored{{app: c, score: 0}}
				max = 0
			} else if max == 0 {
				best = append(best, scored{app: c, score: 0})
			}
			continue
		}
		if !containsAll(cmdline, required) {
			continue
		}
		if len(required) > max {
			max = len(required)
			best = []scored{{app: c, score: len(required)}}
		} else if len(required) == max {
			best = append(best, scored{app: c, score: len(required)})
		}
	}
	if len(best) != 1 {
		return DesktopApp{}, false
	}
	return best[0].app, true
}

// requiredArgs drops the binary itself and any field code (`%U`, `%F`, `%i`).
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
	have := make(map[string]bool, len(haystack))
	for _, h := range haystack {
		have[h] = true
	}
	for _, n := range needles {
		if !have[n] {
			return false
		}
	}
	return true
}

// sortApps orders apps by id for deterministic output.
func sortApps(apps []DesktopApp) {
	sort.Slice(apps, func(i, j int) bool { return apps[i].ID < apps[j].ID })
}
