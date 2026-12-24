package cpu

import (
	"bytes"
	"strconv"
	"strings"
)

// cpuInfo is the subset of /proc/cpuinfo this collector needs.
type cpuInfo struct {
	model    string
	maxMHz   float64
	hasMHz   bool
	bogoMIPS float64
	hasBogo  bool
	flags    map[string]bool
}

// parseCPUInfo parses /proc/cpuinfo. Only the first `model name` is kept
// (all logical CPUs of a package report the same string in practice).
func parseCPUInfo(b []byte) cpuInfo {
	ci := cpuInfo{flags: map[string]bool{}}
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		c := bytes.IndexByte(line, ':')
		if c < 0 {
			continue
		}
		key := string(bytes.TrimSpace(line[:c]))
		val := string(bytes.TrimSpace(line[c+1:]))
		switch key {
		case "model name":
			if ci.model == "" {
				ci.model = val
			}
		case "cpu MHz":
			if v, err := strconv.ParseFloat(val, 64); err == nil && v > 0 {
				if v > ci.maxMHz {
					ci.maxMHz = v
				}
				ci.hasMHz = true
			}
		case "BogoMIPS":
			if v, err := strconv.ParseFloat(val, 64); err == nil && v > 0 {
				if v > ci.bogoMIPS {
					ci.bogoMIPS = v
				}
				ci.hasBogo = true
			}
		case "flags", "Features":
			for f := range bytes.FieldsSeq([]byte(val)) {
				ci.flags[string(f)] = true
			}
		}
	}
	return ci
}

// prettyModel applies the two substitutions Mission Center performs.
func prettyModel(s string) string {
	s = strings.ReplaceAll(s, "(R)", "®")
	return strings.ReplaceAll(s, "(TM)", "™")
}
