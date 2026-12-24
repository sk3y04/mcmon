package tui

import (
	"fmt"
	"path/filepath"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/sk3y04/mcmon/internal/models"
)

// FormatBytes renders a byte count in IEC units.
func FormatBytes(b uint64) string {
	const unit = 1024
	if b < unit {
		return fmt.Sprintf("%d B", b)
	}
	div, exp := uint64(unit), 0
	for n := b / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(b)/float64(div), "KMGTPE"[exp])
}

// FormatRate renders a byte-per-second rate.
func FormatRate(bps float64) string {
	if bps < 0 {
		bps = 0
	}
	return FormatBytes(uint64(bps)) + "/s"
}

// FormatPct renders a percentage with one decimal.
func FormatPct(v float64) string {
	if v < 0 {
		v = 0
	}
	return fmt.Sprintf("%.1f", v)
}

// OptPct renders an optional percentage, or an em dash when absent.
func OptPct(v models.Opt[float64]) string {
	if !v.OK {
		return "—"
	}
	return FormatPct(v.V)
}

// OptBytes renders an optional byte count, or an em dash when absent.
func OptBytes(v models.Opt[uint64]) string {
	if !v.OK {
		return "—"
	}
	return FormatBytes(v.V)
}

// OptString renders an optional string, or an em dash when absent.
func OptString(v models.Opt[string]) string {
	if !v.OK || v.V == "" {
		return "—"
	}
	return v.V
}

// Truncate shortens s to at most width display cells, adding an ellipsis.
func Truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	if width == 1 {
		return "…"
	}
	out := make([]rune, 0, width)
	cells := 0
	for _, r := range s {
		w := lipgloss.Width(string(r))
		if cells+w > width-1 {
			break
		}
		out = append(out, r)
		cells += w
	}
	return string(out) + "…"
}

// PadRight pads s with spaces to width display cells (truncating if needed).
func PadRight(s string, width int) string {
	s = Truncate(s, width)
	gap := width - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	return s + strings.Repeat(" ", gap)
}

// PadLeft right-aligns s within width display cells.
func PadLeft(s string, width int) string {
	s = Truncate(s, width)
	gap := width - lipgloss.Width(s)
	if gap <= 0 {
		return s
	}
	return strings.Repeat(" ", gap) + s
}

// fit truncates s to width display cells without padding.
func fit(s string, width int) string {
	if lipgloss.Width(s) <= width {
		return s
	}
	return Truncate(s, width)
}

// clampLines renders exactly height lines of exactly width cells.
func clampLines(lines []string, width, height int) string {
	if height < 1 {
		height = 1
	}
	if width < 1 {
		width = 1
	}
	out := make([]string, 0, height)
	for i := 0; i < height; i++ {
		if i < len(lines) {
			out = append(out, PadRight(lines[i], width))
			continue
		}
		out = append(out, strings.Repeat(" ", width))
	}
	return strings.Join(out, "\n")
}

// DisplayName implements the process row naming rule of spec 1.10.
func DisplayName(p *models.Process) string {
	if p == nil {
		return ""
	}
	if p.Exe == "" {
		if len(p.Cmd) > 0 {
			f := strings.Fields(p.Cmd[0])
			if len(f) > 0 {
				tok := f[0]
				if i := strings.LastIndexByte(tok, '/'); i >= 0 {
					tok = tok[i+1:]
				}
				tok = strings.TrimSuffix(tok, ":")
				if tok != "" {
					return tok
				}
			}
		}
		return p.Name
	}
	exe := strings.TrimSuffix(p.Exe, " (deleted)")
	base := filepath.Base(exe)
	if strings.HasPrefix(base, "wine") {
		src := p.Name
		if len(p.Cmd) > 0 {
			src = p.Cmd[0]
		}
		src = strings.ReplaceAll(src, "\\", "/")
		if i := strings.LastIndexByte(src, '/'); i >= 0 && i+1 < len(src) {
			return src[i+1:]
		}
		return src
	}
	return base
}
