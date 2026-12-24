// Package process implements the /proc process collector of spec 1.10: stat,
// status (hybrid PSS), io, cmdline, exe, task counts and the children map.
package process

import (
	"slices"

	"github.com/sk3y04/mcmon/internal/models"
)

// statInfo is the subset of /proc/<pid>/stat the collector needs.
type statInfo struct {
	pid       uint32
	comm      string
	state     models.ProcState
	ppid      uint32
	utime     uint64
	stime     uint64
	starttime uint64 // field 22, the PID-reuse guard
}

// parseStat anchors on the first '(' and the LAST ')' because comm may contain
// spaces and parentheses, then walks the remaining fields by position without
// allocating a slice.
func parseStat(b []byte) (statInfo, bool) {
	openIdx := indexByte(b, '(')
	closeIdx := lastIndexByte(b, ')')
	if openIdx < 0 || closeIdx < openIdx {
		return statInfo{}, false
	}
	pid, ok := parseUint(trimSpace(b[:openIdx]))
	if !ok {
		return statInfo{}, false
	}
	s := statInfo{pid: uint32(pid), comm: string(b[openIdx+1 : closeIdx])}
	rest := b[closeIdx+1:]
	field := 0
	for i := 0; i < len(rest); {
		for i < len(rest) && isSpace(rest[i]) {
			i++
		}
		start := i
		for i < len(rest) && !isSpace(rest[i]) {
			i++
		}
		if start == i {
			break
		}
		tok := rest[start:i]
		switch field {
		case 0: // state (field 3)
			s.state = stateFromLetter(tok[0])
		case 1: // ppid (field 4)
			if v, ok := parseUint(tok); ok {
				s.ppid = uint32(v)
			}
		case 11: // utime (field 14)
			if v, ok := parseUint(tok); ok {
				s.utime = v
			}
		case 12: // stime (field 15)
			if v, ok := parseUint(tok); ok {
				s.stime = v
			}
		case 19: // starttime (field 22)
			if v, ok := parseUint(tok); ok {
				s.starttime = v
			}
		}
		field++
	}
	if field < 20 {
		return statInfo{}, false
	}
	return s, true
}

// stateFromLetter decodes the /proc/<pid>/stat state letter.
func stateFromLetter(c byte) models.ProcState {
	switch c {
	case 'R':
		return models.StateRunning
	case 'S':
		return models.StateSleeping
	case 'D':
		return models.StateDiskSleep
	case 'Z':
		return models.StateZombie
	case 'T':
		return models.StateStopped
	case 't':
		return models.StateTracing
	case 'X', 'x':
		return models.StateDead
	case 'K':
		return models.StateWakeKill
	case 'W':
		return models.StateWaking
	case 'P':
		return models.StateParked
	}
	return models.StateUnknown
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}

func lastIndexByte(b []byte, c byte) int {
	for i, v := range slices.Backward(b) {
		if v == c {
			return i
		}
	}
	return -1
}

func trimSpace(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && isSpace(b[start]) {
		start++
	}
	for end > start && isSpace(b[end-1]) {
		end--
	}
	return b[start:end]
}

// parseUint parses ASCII digits without allocating.
func parseUint(b []byte) (uint64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var v uint64
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		v = v*10 + uint64(c-'0')
	}
	return v, true
}

// fields splits on ASCII whitespace. Only used on the cold paths (maps parsing).
func fields(b []byte) []string {
	var out []string
	i := 0
	for i < len(b) {
		for i < len(b) && isSpace(b[i]) {
			i++
		}
		start := i
		for i < len(b) && !isSpace(b[i]) {
			i++
		}
		if start < i {
			out = append(out, string(b[start:i]))
		}
	}
	return out
}
