package cpu

import (
	"bytes"

	"github.com/sk3y04/mcmon/internal/fsutil"
)

// times holds the ten numeric fields of a /proc/stat cpu line.
// Field order per proc(5): user nice system idle iowait irq softirq steal
// guest guest_nice. guest/guest_nice are ignored because the kernel already
// counts them inside user/nice.
type times struct {
	user, nice, system, idle, iowait, irq, softirq, steal, guest, guestNice uint64
}

// statLine is one `cpu`/`cpuN` line of /proc/stat. idx is -1 for the aggregate
// "cpu" line and N >= 0 for "cpuN".
type statLine struct {
	idx int
	t   times
}

// parseStat parses the cpu lines of /proc/stat without per-field string
// allocations.
func parseStat(b []byte) []statLine {
	var out []statLine
	for len(b) > 0 {
		var line []byte
		if i := bytes.IndexByte(b, '\n'); i >= 0 {
			line, b = b[:i], b[i+1:]
		} else {
			line, b = b, nil
		}
		if !bytes.HasPrefix(line, []byte("cpu")) {
			continue
		}
		tok, rest := nextToken(line)
		var idx int
		if len(tok) == 3 {
			idx = -1
		} else {
			n, ok := fsutil.ParseUintBytes(tok[3:])
			if !ok {
				continue
			}
			idx = int(n)
		}
		var vals [10]uint64
		count := 0
		for count < len(vals) {
			var field []byte
			field, rest = nextToken(rest)
			if len(field) == 0 {
				break
			}
			if n, ok := fsutil.ParseUintBytes(field); ok {
				vals[count] = n
			}
			count++
		}
		// A cpu line needs at least the four mandatory fields.
		if count < 4 {
			continue
		}
		out = append(out, statLine{
			idx: idx,
			t: times{
				user: vals[0], nice: vals[1], system: vals[2], idle: vals[3],
				iowait: vals[4], irq: vals[5], softirq: vals[6], steal: vals[7],
				guest: vals[8], guestNice: vals[9],
			},
		})
	}
	return out
}

func nextToken(b []byte) (tok, rest []byte) {
	i := 0
	for i < len(b) && (b[i] == ' ' || b[i] == '\t' || b[i] == '\r') {
		i++
	}
	start := i
	for i < len(b) && b[i] != ' ' && b[i] != '\t' && b[i] != '\r' {
		i++
	}
	return b[start:i], b[i:]
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func sub(cur, prev uint64) uint64 {
	if cur >= prev {
		return cur - prev
	}
	return 0
}

// pct returns (utilization, kernel) percentages for the interval between two
// samples of the same cpu line.
// used = user+nice+steal, kernel = system+irq+softirq, idle = idle+iowait.
func pct(prev, cur times) (util, kernel float64) {
	dUsed := sub(cur.user, prev.user) + sub(cur.nice, prev.nice) + sub(cur.steal, prev.steal)
	dKernel := sub(cur.system, prev.system) + sub(cur.irq, prev.irq) + sub(cur.softirq, prev.softirq)
	dIdle := sub(cur.idle, prev.idle) + sub(cur.iowait, prev.iowait)
	total := dUsed + dKernel + dIdle
	if total == 0 {
		return 0, 0
	}
	return float64(dUsed+dKernel) / float64(total) * 100, float64(dKernel) / float64(total) * 100
}
