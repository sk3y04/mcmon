package cpu

import (
	"bytes"
	"strconv"
)

// times holds the ten numeric fields of a /proc/stat cpu line.
// Field order per proc(5): user nice system idle iowait irq softirq steal
// guest guest_nice. guest/guest_nice are ignored because the kernel already
// counts them inside user/nice.
type times struct {
	user, nice, system, idle, iowait, irq, softirq, steal, guest, guestNice uint64
}

// statLine is one `cpu`/`cpuN` line of /proc/stat.
type statLine struct {
	name string
	t    times
}

// parseStat parses the cpu lines of /proc/stat. The aggregate line is named
// "cpu"; per-thread lines are "cpu0", "cpu1", ...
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
		f := bytes.Fields(line)
		// A cpu line needs the label plus at least the four mandatory fields.
		if len(f) < 5 {
			continue
		}
		name := string(f[0])
		// Reject labels such as "cpufreq" that merely start with "cpu".
		if name != "cpu" && !allDigits(name[3:]) {
			continue
		}
		var t times
		vals := []*uint64{&t.user, &t.nice, &t.system, &t.idle, &t.iowait,
			&t.irq, &t.softirq, &t.steal, &t.guest, &t.guestNice}
		for i := 0; i < len(vals) && i+1 < len(f); i++ {
			if n, err := strconv.ParseUint(string(f[i+1]), 10, 64); err == nil {
				*vals[i] = n
			}
		}
		out = append(out, statLine{name: name, t: t})
	}
	return out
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
