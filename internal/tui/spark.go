package tui

// Ring is a fixed-capacity history buffer.
type Ring struct {
	buf  []float64
	next int
	n    int
}

// NewRing creates a ring with the given capacity (>=1).
func NewRing(capacity int) *Ring {
	if capacity < 1 {
		capacity = 1
	}
	return &Ring{buf: make([]float64, capacity)}
}

// Push appends v, evicting the oldest value when full.
func (r *Ring) Push(v float64) {
	r.buf[r.next] = v
	r.next = (r.next + 1) % len(r.buf)
	if r.n < len(r.buf) {
		r.n++
	}
}

// Values returns the samples oldest-first.
func (r *Ring) Values() []float64 {
	out := make([]float64, 0, r.n)
	start := (r.next - r.n + len(r.buf)) % len(r.buf)
	for i := 0; i < r.n; i++ {
		out = append(out, r.buf[(start+i)%len(r.buf)])
	}
	return out
}

var blocks = []rune("▁▂▃▄▅▆▇█")

// Spark renders vals as a width-cell sparkline. Values are scaled against max
// (pass 100 for percentages; pass 0 to auto-scale to the window maximum).
// Fewer samples than width are right-aligned and left-padded with spaces; more
// samples than width keep the newest.
func Spark(vals []float64, width int, max float64) string {
	if width <= 0 {
		return ""
	}
	if len(vals) > width {
		vals = vals[len(vals)-width:]
	}
	if max <= 0 {
		for _, v := range vals {
			if v > max {
				max = v
			}
		}
	}
	out := make([]rune, 0, width)
	for i := 0; i < width-len(vals); i++ {
		out = append(out, ' ')
	}
	for _, v := range vals {
		if max <= 0 || v <= 0 {
			out = append(out, blocks[0])
			continue
		}
		idx := int(v/max*float64(len(blocks)-1) + 0.5)
		if idx > len(blocks)-1 {
			idx = len(blocks) - 1
		}
		out = append(out, blocks[idx])
	}
	return string(out)
}
