// Package process implements the /proc process collector of spec 1.10: stat,
// status (hybrid PSS), io, cmdline, exe, task counts and the children map.
package process

import (
	"strconv"

	"github.com/example/mcmon/internal/models"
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
// spaces and parentheses.
func parseStat(b []byte) (statInfo, bool) {
	open := indexByte(b, '(')
	close := lastIndexByte(b, ')')
	if open < 0 || close < open {
		return statInfo{}, false
	}
	pid, err := strconv.ParseUint(string(trimSpace(b[:open])), 10, 32)
	if err != nil {
		return statInfo{}, false
	}
	s := statInfo{pid: uint32(pid), comm: string(b[open+1 : close])}
	f := fields(b[close+1:])
	// f[0]=state(3) f[1]=ppid(4) f[11]=utime(14) f[12]=stime(15) f[19]=starttime(22)
	if len(f) < 20 || len(f[0]) == 0 {
		return statInfo{}, false
	}
	s.state = stateFromLetter(f[0][0])
	if v, err := strconv.ParseUint(f[1], 10, 32); err == nil {
		s.ppid = uint32(v)
	}
	if v, err := strconv.ParseUint(f[11], 10, 64); err == nil {
		s.utime = v
	}
	if v, err := strconv.ParseUint(f[12], 10, 64); err == nil {
		s.stime = v
	}
	if v, err := strconv.ParseUint(f[19], 10, 64); err == nil {
		s.starttime = v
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

func indexByte(b []byte, c byte) int {
	for i := range b {
		if b[i] == c {
			return i
		}
	}
	return -1
}

func lastIndexByte(b []byte, c byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == c {
			return i
		}
	}
	return -1
}

func trimSpace(b []byte) []byte {
	start, end := 0, len(b)
	for start < end && (b[start] == ' ' || b[start] == '\t' || b[start] == '\n') {
		start++
	}
	for end > start && (b[end-1] == ' ' || b[end-1] == '\t' || b[end-1] == '\n') {
		end--
	}
	return b[start:end]
}

// fields splits on ASCII whitespace without allocating a []string header per
// call site (still allocates the slice, which is fine at this frequency).
func fields(b []byte) []string {
	var out []string
	i := 0
	for i < len(b) {
		for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\n') {
			i++
		}
		start := i
		for i < len(b) && b[i] != ' ' && b[i] != '\t' && b[i] != '\n' {
			i++
		}
		if start < i {
			out = append(out, string(b[start:i]))
		}
	}
	return out
}
