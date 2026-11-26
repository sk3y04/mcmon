package tui

import (
	"fmt"
	"strings"

	"github.com/example/mcmon/internal/models"
)

// perfDevice is one row of the Performance device list.
type perfDevice struct {
	key   string
	label string
	kind  string // cpu|mem|disk|net|gpu
	value string
	raw   float64 // numeric value used for the sparkline
	id    string  // device identifier inside the kind
}

// devices returns the device list in display order: CPU, memory, disks, network
// interfaces, GPUs (mixed vendors listed together, never merged).
func (m *Model) devices() []perfDevice {
	out := []perfDevice{
		{key: "cpu", label: "CPU", kind: "cpu", value: FormatPct(m.cpu.UtilizationPct) + "%", raw: m.cpu.UtilizationPct},
	}
	if m.mem.Total > 0 {
		pct := float64(m.mem.Used) / float64(m.mem.Total) * 100
		out = append(out, perfDevice{key: "mem", label: "Memory", kind: "mem",
			value: FormatPct(pct) + "%", raw: pct})
	}
	for _, d := range m.disks {
		out = append(out, perfDevice{key: "disk:" + d.ID, label: "Disk " + d.ID, kind: "disk",
			value: FormatPct(d.BusyPct) + "%", raw: d.BusyPct, id: d.ID})
	}
	for _, n := range m.nets {
		out = append(out, perfDevice{key: "net:" + n.Name, label: "Net " + n.Name, kind: "net",
			value: FormatRate(n.RxBps + n.TxBps), raw: n.RxBps + n.TxBps, id: n.Name})
	}
	for i, g := range m.gpus {
		// Spec layout: GPU <n>  <name>  <driver>  <pci>.
		label := fmt.Sprintf("GPU %d  %s  %s  %s", i+1, g.Static.Name, g.Static.Driver, g.Static.ID)
		out = append(out, perfDevice{key: "gpu:" + g.Static.ID, label: label, kind: "gpu",
			value: OptPct(g.Dynamic.UtilizationPct) + "%", raw: g.Dynamic.UtilizationPct.Or(0), id: g.Static.ID})
	}
	return out
}

func (m Model) renderPerformance() string {
	// The device list needs room for "GPU <n>  <name>  <driver>  <pci>" plus a
	// 30-cell sparkline; two thirds of a wide terminal is the right split.
	leftW := m.width * 2 / 3
	if leftW < 46 {
		leftW = 46
	}
	if leftW > 78 {
		leftW = 78
	}
	rightW := m.width - leftW - 1
	if rightW < 10 {
		rightW = 10
	}
	left := m.renderDeviceList(leftW)
	right := m.renderDetail(rightW)

	height := m.height - 3
	if height < 1 {
		height = 1
	}
	lines := make([]string, 0, height)
	for i := 0; i < height; i++ {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		lines = append(lines, PadRight(l, leftW)+" "+PadRight(r, rightW))
	}
	return clampLines(lines, m.width, height)
}

// renderDeviceList renders the selectable device rows with a 30-cell sparkline.
func (m Model) renderDeviceList(width int) []string {
	devs := m.devices()
	sparkW := 30
	if width < 58 {
		sparkW = 14
	}
	// cursor(2) + label + space + value(11) + space + spark.
	labelW := width - sparkW - 15
	if labelW < 6 {
		labelW = 6
	}
	out := make([]string, 0, len(devs)+1)
	for i, d := range devs {
		if !m.filtered(d.label) && !m.filtered(d.id) && m.filter != "" {
			continue
		}
		cursor := "  "
		if i == m.devSel {
			cursor = "> "
		}
		line := cursor + PadRight(Truncate(d.label, labelW), labelW) + " " +
			PadLeft(d.value, 11) + " " + Spark(m.ringValues(d.key), sparkW, sparkMax(d.kind))
		if i == m.devSel {
			line = m.pal.sel.Render(PadRight(line, width))
		}
		out = append(out, line)
	}
	if len(out) == 0 {
		out = append(out, m.pal.dim.Render("no devices"))
	}
	return out
}

func (m Model) ringValues(key string) []float64 {
	if r := m.rings[key]; r != nil {
		return r.Values()
	}
	return nil
}

// sparkMax scales the sparkline: percentages are fixed at 100, rates auto-scale.
func sparkMax(kind string) float64 {
	switch kind {
	case "net":
		return 0
	default:
		return 100
	}
}

// renderDetail renders the pane for the selected device.
func (m Model) renderDetail(width int) []string {
	devs := m.devices()
	if len(devs) == 0 {
		return []string{"no devices"}
	}
	idx := m.devSel
	if idx < 0 || idx >= len(devs) {
		idx = 0
	}
	d := devs[idx]
	switch d.kind {
	case "cpu":
		return m.cpuDetail(width)
	case "mem":
		return m.memDetail(width)
	case "disk":
		return m.diskDetail(width, d.id)
	case "net":
		return m.netDetail(width, d.id)
	default:
		return m.gpuDetail(width, d.id)
	}
}

func (p palette) kv(k, v string) string {
	return p.dim.Render(PadRight(k, 14)) + v
}

func (m Model) cpuDetail(width int) []string {
	c := m.cpu
	lines := []string{
		m.pal.heading.Render("CPU " + c.Name),
		m.pal.kv("utilization", m.pal.pctText(c.UtilizationPct)+" %"),
		m.pal.kv("kernel", m.pal.pctText(c.KernelPct)+" %"),
		m.pal.kv("spark", Spark(m.ringValues("cpu"), width-16, 100)),
		m.pal.kv("frequency", OptPct(c.FreqMHz)+" MHz ("+c.FreqSource+")"),
		m.pal.kv("base", OptPct(c.BaseFreqMHz)+" MHz"),
		m.pal.kv("governor", OptString(c.Governor)),
		m.pal.kv("driver", OptString(c.ScalingDriver)),
		m.pal.kv("epp", OptString(c.EPP)),
		m.pal.kv("temp", withUnit(c.TempC, "°C")),
		m.pal.kv("power", withUnit(c.PowerW, "W")),
		m.pal.kv("caches", fmt.Sprintf("L1 %s  L2 %s  L3 %s", OptBytes(c.L1Bytes), OptBytes(c.L2Bytes), OptBytes(c.L3Bytes))),
		m.pal.kv("sockets", fmt.Sprintf("%d (%d logical)", c.Sockets, c.LogicalCPUs)),
		m.pal.kv("processes", fmt.Sprintf("%d / %d threads", c.Processes, c.Threads)),
		m.pal.kv("uptime", formatUptime(c.UptimeSeconds)),
		m.pal.kv("load", fmt.Sprintf("%s %s %s",
			OptPct(c.LoadAvg[0]), OptPct(c.LoadAvg[1]), OptPct(c.LoadAvg[2]))),
		m.pal.kv("virt", OptString(c.Virtualization)),
		"",
		m.pal.heading.Render("per-thread"),
	}
	// Four columns of per-thread utilisation.
	cols := 4
	if width < 60 {
		cols = 2
	}
	per := (len(c.PerThreadPct) + cols - 1) / cols
	for row := 0; row < per; row++ {
		var parts []string
		for col := 0; col < cols; col++ {
			i := col*per + row
			if i >= len(c.PerThreadPct) {
				continue
			}
			parts = append(parts, PadRight(fmt.Sprintf("cpu%d %s%%", i, m.pal.pctText(c.PerThreadPct[i])), width/cols))
		}
		lines = append(lines, strings.Join(parts, ""))
	}
	return lines
}

func (m Model) memDetail(width int) []string {
	s := m.mem
	return []string{
		m.pal.heading.Render("Memory"),
		m.pal.kv("used", fmt.Sprintf("%s / %s (%s %%)", FormatBytes(s.Used), FormatBytes(s.Total), FormatPct(pctOf(s.Used, s.Total)))),
		m.pal.kv("spark", Spark(m.ringValues("mem"), width-16, 100)),
		m.pal.kv("available", FormatBytes(s.Available)),
		m.pal.kv("free", FormatBytes(s.Free)),
		m.pal.kv("modified", FormatBytes(s.Modified)),
		m.pal.kv("standby", FormatBytes(s.Standby)),
		m.pal.kv("buffers", FormatBytes(s.Buffers)),
		m.pal.kv("cached", FormatBytes(s.Cached)),
		m.pal.kv("dirty", FormatBytes(s.Dirty)),
		m.pal.kv("swap", fmt.Sprintf("%s / %s", FormatBytes(s.SwapUsed), FormatBytes(s.SwapTotal))),
		m.pal.kv("zram", fmt.Sprintf("orig %s  compr %s", FormatBytes(s.ZramOrig), FormatBytes(s.ZramCompr))),
		m.pal.kv("zswap", fmt.Sprintf("%s (swapped %s)", FormatBytes(s.Zswap), FormatBytes(s.Zswapped))),
		m.pal.kv("arc", OptBytes(s.ARCUsed)),
		m.pal.kv("hugepages", fmt.Sprintf("%d free / %d", s.HugePagesFree, s.HugePagesTotal)),
	}
}

func (m Model) diskDetail(width int, id string) []string {
	for _, d := range m.disks {
		if d.ID != id {
			continue
		}
		return []string{
			m.pal.heading.Render("Disk " + d.ID),
			m.pal.kv("busy", m.pal.pctText(d.BusyPct)+" %"),
			m.pal.kv("spark", Spark(m.ringValues("disk:"+id), width-16, 100)),
			m.pal.kv("read", FormatRate(d.ReadBps)),
			m.pal.kv("read graph", Spark(m.ringValues("disk:"+id+":read"), width-20, 0)),
			m.pal.kv("write", FormatRate(d.WriteBps)),
			m.pal.kv("write graph", Spark(m.ringValues("disk:"+id+":write"), width-20, 0)),
			m.pal.kv("response", fmt.Sprintf("%.2f ms", d.ResponseMs)),
			m.pal.kv("model", OptString(d.Model)),
			m.pal.kv("kind", d.Kind),
			m.pal.kv("capacity", OptBytes(d.CapacityBytes)),
			m.pal.kv("read total", FormatBytes(d.ReadTotal)),
			m.pal.kv("write total", FormatBytes(d.WriteTotal)),
			m.pal.kv("mounts", strings.Join(d.Mounts, ", ")),
		}
	}
	return []string{"disk " + id + " disappeared"}
}

func (m Model) netDetail(width int, name string) []string {
	for _, n := range m.nets {
		if n.Name != name {
			continue
		}
		lines := []string{
			m.pal.heading.Render("Network " + n.Name),
			m.pal.kv("rx", FormatRate(n.RxBps)),
			m.pal.kv("rx graph", Spark(m.ringValues("net:"+name+":rx"), width-20, 0)),
			m.pal.kv("tx", FormatRate(n.TxBps)),
			m.pal.kv("tx graph", Spark(m.ringValues("net:"+name+":tx"), width-20, 0)),
			m.pal.kv("kind", n.Kind),
			m.pal.kv("link", optLinkSpeed(n.LinkSpeedBps)),
			m.pal.kv("rx total", FormatBytes(n.RxTotal)),
			m.pal.kv("tx total", FormatBytes(n.TxTotal)),
		}
		if len(n.Addrs) > 0 {
			lines = append(lines, m.pal.kv("addresses", strings.Join(n.Addrs, " ")))
		}
		return lines
	}
	return []string{"interface " + name + " disappeared"}
}

func optLinkSpeed(v models.Opt[uint64]) string {
	if !v.OK {
		return "—"
	}
	return fmt.Sprintf("%.1f Gbit/s", float64(v.V)*8/1e9)
}

func (m Model) gpuDetail(width int, id string) []string {
	for _, g := range m.gpus {
		if g.Static.ID != id {
			continue
		}
		s, d := g.Static, g.Dynamic
		lines := []string{
			m.pal.heading.Render(fmt.Sprintf("GPU %s (%s)", s.Name, s.Driver)),
			m.pal.kv("pci", s.ID+"  "+string(s.Vendor)),
			m.pal.kv("utilization", OptPct(d.UtilizationPct)+" % "+d.UtilizationSrc),
			m.pal.kv("spark", Spark(m.ringValues("gpu:"+id), width-16, 100)),
			m.pal.kv("vram", fmt.Sprintf("%s / %s", OptBytes(d.VRAMUsed), OptBytes(d.VRAMTotal))),
			m.pal.kv("vram graph", Spark(m.ringValues("gpu:"+id+":vram"), width-20, 100)),
			m.pal.kv("gtt", fmt.Sprintf("%s / %s", OptBytes(d.GTTUsed), OptBytes(d.GTTTotal))),
			m.pal.kv("gtt graph", Spark(m.ringValues("gpu:"+id+":gtt"), width-20, 100)),
			m.pal.kv("clock", fmt.Sprintf("%s / %s MHz", OptPct(d.ClockMHz), OptPct(d.MaxClockMHz))),
			m.pal.kv("mem clock", fmt.Sprintf("%s / %s MHz", OptPct(d.MemClockMHz), OptPct(d.MaxMemClockMHz))),
			m.pal.kv("temperature", withUnit(d.TempC, "°C")),
			m.pal.kv("power", withUnit(d.PowerW, "W")+" / "+withUnit(d.MaxPowerW, "W")),
			m.pal.kv("fan", withUnit(d.FanPct, "%")+" / "+withUnit(d.FanRPM, "rpm")),
			m.pal.kv("pcie", fmt.Sprintf("gen %s × %s (max %s × %s)",
				optInt(d.PCIeGen), optInt(d.PCIeLanes), optInt(s.MaxPCIeGen), optInt(s.MaxPCIeLanes))),
			m.pal.kv("encode/decode", OptPct(d.EncoderPct)+" / "+OptPct(d.DecoderPct)+" %"),
			m.pal.kv("pcie i/o", fmt.Sprintf("%s / %s", optRate(d.PCIeRxKiBs), optRate(d.PCIeTxKiBs))),
			"",
			m.pal.heading.Render("top processes by GPU %"),
		}
		lines = append(lines, m.topGPUProcs(g, 5)...)
		return lines
	}
	return []string{"GPU " + id + " disappeared"}
}

func optInt(v models.Opt[int]) string {
	if !v.OK {
		return "—"
	}
	return fmt.Sprintf("%d", v.V)
}

func optRate(v models.Opt[float64]) string {
	if !v.OK {
		return "—"
	}
	return FormatBytes(uint64(v.V*1024)) + "/s"
}

func (m Model) topGPUProcs(g models.GPUSnapshot, n int) []string {
	type entry struct {
		pid uint32
		pct float64
		mem uint64
	}
	var list []entry
	for pid, u := range g.Procs {
		list = append(list, entry{pid: pid, pct: u.GPUPct.Or(0), mem: u.MemoryBytes.Or(0)})
	}
	// Stable order: by percentage desc, then pid asc.
	for i := 0; i < len(list); i++ {
		for j := i + 1; j < len(list); j++ {
			if list[j].pct > list[i].pct || (list[j].pct == list[i].pct && list[j].pid < list[i].pid) {
				list[i], list[j] = list[j], list[i]
			}
		}
	}
	if len(list) > n {
		list = list[:n]
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		name := ""
		if p, ok := m.table.Procs[e.pid]; ok {
			name = DisplayName(p)
		}
		out = append(out, fmt.Sprintf("  %-7d %6s%%  %8s  %s",
			e.pid, FormatPct(e.pct), FormatBytes(e.mem), Truncate(name, 20)))
	}
	if len(out) == 0 {
		out = append(out, "  (no processes)")
	}
	return out
}

// withUnit renders "12.3 unit" or a bare dash when the value is absent.
func withUnit(v models.Opt[float64], unit string) string {
	if !v.OK {
		return "—"
	}
	return FormatPct(v.V) + " " + unit
}

func pctOf(a, b uint64) float64 {
	if b == 0 {
		return 0
	}
	return float64(a) / float64(b) * 100
}
