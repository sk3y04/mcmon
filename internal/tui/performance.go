package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sk3y04/mcmon/internal/models"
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

// devices returns the device list in display order: CPU, memory, GPUs (mixed
// vendors listed together, never merged), disks, network interfaces. GPUs sit
// directly below memory so they are visible without scrolling past storage
// and network rows. The list is deliberately free of presentation prefixes:
// the renderer groups rows under section headers instead.
//
// The list is cached per data generation: it is rebuilt on data messages and
// the ZFS expand toggle, NOT on every cursor move, filter check or render.
func (m *Model) devices() []perfDevice {
	if m.cache != nil && m.cache.devCache != nil &&
		m.cache.devGen == m.dataGen && m.cache.devExpandZFS == m.expandZFS {
		return m.cache.devCache
	}
	out := []perfDevice{
		{key: "cpu", label: "CPU", kind: "cpu", value: FormatPct(m.cpu.UtilizationPct) + "%", raw: m.cpu.UtilizationPct},
	}
	if m.mem.Total > 0 {
		pct := float64(m.mem.Used) / float64(m.mem.Total) * 100
		out = append(out, perfDevice{key: "mem", label: "Memory", kind: "mem",
			value: FormatPct(pct) + "%", raw: pct})
	}
	for i, g := range m.gpus {
		label := fmt.Sprintf("GPU %d  %s  %s  %s", i, gpuDisplayName(g.Static), g.Static.Driver, g.Static.ID)
		out = append(out, perfDevice{key: "gpu:" + g.Static.ID, label: label, kind: "gpu",
			value: OptPct(g.Dynamic.UtilizationPct) + "%", raw: g.Dynamic.UtilizationPct.Or(0), id: g.Static.ID})
	}
	// ZFS pools collapse their member disks into one selectable pool row;
	// `z` expands the members beneath it. Non-member disks stay individual.
	memberOf := m.zfsMemberOf()
	emitted := map[string]bool{}
	for _, d := range m.disks {
		if pool, ok := memberOf[d.ID]; ok {
			if !emitted[pool] {
				emitted[pool] = true
				out = append(out, m.zfsDevice(pool))
			}
			if m.expandZFS {
				out = append(out, perfDevice{key: "disk:" + d.ID, label: "  " + d.ID, kind: "disk",
					value: FormatPct(d.BusyPct) + "%", raw: d.BusyPct, id: d.ID})
			}
			continue
		}
		out = append(out, perfDevice{key: "disk:" + d.ID, label: d.ID, kind: "disk",
			value: FormatPct(d.BusyPct) + "%", raw: d.BusyPct, id: d.ID})
	}
	for _, n := range m.nets {
		out = append(out, perfDevice{key: "net:" + n.Name, label: n.Name, kind: "net",
			value: FormatRate(n.RxBps + n.TxBps), raw: n.RxBps + n.TxBps, id: n.Name})
	}
	if m.cache != nil {
		m.cache.devCache, m.cache.devGen, m.cache.devExpandZFS = out, m.dataGen, m.expandZFS
	}
	return out
}

// zfsMemberOf maps each whole-disk kernel name to the ZFS pool that owns it.
func (m Model) zfsMemberOf() map[string]string {
	out := map[string]string{}
	for _, p := range m.zpools {
		for _, id := range p.Members {
			out[id] = p.Name
		}
	}
	return out
}

// poolByName returns the named pool.
func (m Model) poolByName(name string) (models.ZFSPool, bool) {
	for _, p := range m.zpools {
		if p.Name == name {
			return p, true
		}
	}
	return models.ZFSPool{}, false
}

// poolStats aggregates the member disks of a pool present in the latest disk
// snapshot: total read/write rate, busiest member, and summed raw capacity.
func (m Model) poolStats(name string) (readBps, writeBps, maxBusy float64, capacity uint64, present int) {
	memberOf := m.zfsMemberOf()
	for _, d := range m.disks {
		if memberOf[d.ID] != name {
			continue
		}
		present++
		readBps += d.ReadBps
		writeBps += d.WriteBps
		if d.BusyPct > maxBusy {
			maxBusy = d.BusyPct
		}
		if d.CapacityBytes.OK {
			capacity += d.CapacityBytes.V
		}
	}
	return
}

// zfsDevice builds the selectable pool row. Its value is the aggregate
// read+write rate across member disks; the ▸/▾ marker shows whether the
// members are expanded beneath it.
func (m Model) zfsDevice(name string) perfDevice {
	p, _ := m.poolByName(name)
	readBps, writeBps, _, _, present := m.poolStats(name)
	total := readBps + writeBps
	marker := "▸"
	if m.expandZFS {
		marker = "▾"
	}
	layout := p.Layout
	if layout == "" {
		layout = "pool"
	}
	label := fmt.Sprintf("%s ZFS %s  %s  %d disks", marker, name, layout, present)
	return perfDevice{key: "zfs:" + name, label: label, kind: "zfs",
		value: FormatRate(total), raw: total, id: name}
}

// virtualPrefixes names the container/VM interfaces that are collapsed into one
// summary row. Physical NICs and primary tunnels (tailscale*, wg*, en*, eth*,
// wl*) are never matched. Loopback is absent: the network collector skips lo
// entirely, so it never reaches this list.
var virtualPrefixes = []string{
	"veth", "br", "docker", "virbr", "vnet", "tap", "tun", "lxc", "cni",
	"cali", "flannel", "vxlan", "podman",
}

// isVirtualIface reports whether a network interface is virtual or a
// container/bridge device.
func isVirtualIface(name string) bool {
	for _, p := range virtualPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// devIdle reports whether a disk or NIC has shown no activity at all.
func (m Model) devIdle(d perfDevice) bool {
	switch d.kind {
	case "disk":
		for _, s := range m.disks {
			if s.ID == d.id {
				return s.BusyPct == 0 && s.ReadBps == 0 && s.WriteBps == 0
			}
		}
	case "net":
		return d.raw == 0
	case "zfs":
		return d.raw == 0
	}
	return false
}

// devNavigable reports whether the cursor may land on devices[i] under the
// current filter, idle filter and virtual-collapse state.
func (m Model) devNavigable(i int) bool {
	devs := m.devices()
	if i < 0 || i >= len(devs) {
		return false
	}
	d := devs[i]
	if m.filter != "" && !m.filtered(d.label) && !m.filtered(d.id) {
		return false
	}
	if d.kind == "net" && isVirtualIface(d.id) && !m.showVirtual {
		return false
	}
	if m.hideIdle && m.devIdle(d) {
		return false
	}
	return true
}

// moveDevSelection moves the Performance cursor, skipping rows the current
// filters or the virtual-collapse hide.
func (m *Model) moveDevSelection(delta int) {
	devs := m.devices()
	if len(devs) == 0 {
		return
	}
	if m.devSel < 0 || m.devSel >= len(devs) {
		m.devSel = 0
	}
	step := 1
	if delta < 0 {
		step, delta = -1, -delta
	}
	if delta > len(devs) {
		delta = len(devs)
	}
	cur := m.devSel
	for n := 0; n < delta; n++ {
		next := cur
		for {
			next += step
			if next < 0 || next >= len(devs) {
				next = cur
				break
			}
			if m.devNavigable(next) {
				break
			}
		}
		if next == cur {
			break
		}
		cur = next
	}
	m.devSel = cur
}

// ensureDevVisible moves the cursor off a row that the latest toggle hid.
func (m *Model) ensureDevVisible() {
	devs := m.devices()
	if len(devs) == 0 || m.devNavigable(m.devSel) {
		return
	}
	for i := m.devSel + 1; i < len(devs); i++ {
		if m.devNavigable(i) {
			m.devSel = i
			return
		}
	}
	for i := m.devSel - 1; i >= 0; i-- {
		if m.devNavigable(i) {
			m.devSel = i
			return
		}
	}
}

// toggleVirtual expands or collapses the virtual/container interface group.
func (m Model) toggleVirtual() Model {
	m.showVirtual = !m.showVirtual
	m.ensureDevVisible()
	return m
}

// toggleIdleFilter hides or shows devices with no activity.
func (m Model) toggleIdleFilter() Model {
	m.hideIdle = !m.hideIdle
	m.ensureDevVisible()
	return m
}

// toggleZFS expands or collapses the member disks beneath their ZFS pool row.
// The pool row stays selectable either way, so its inspector is always
// reachable. The cursor follows the same logical device across the toggle: a
// member disk maps to its pool row when collapsing, and a pool row maps to its
// first present member when expanding.
func (m Model) toggleZFS() Model {
	key := m.selKey()
	m.expandZFS = !m.expandZFS
	m.dataGen++ // the device list itself changes (pool members appear/hide)
	target := key
	found := false
	for _, d := range m.devices() {
		if d.key == key {
			found = true
			break
		}
	}
	if !found {
		memberOf := m.zfsMemberOf()
		if after, ok := strings.CutPrefix(key, "disk:"); ok {
			if pool, ok := memberOf[after]; ok {
				target = "zfs:" + pool
			}
		} else if after, ok := strings.CutPrefix(key, "zfs:"); ok {
			name := after
			for _, d := range m.disks {
				if memberOf[d.ID] == name {
					target = "disk:" + d.ID
					break
				}
			}
		}
	}
	m.setSelKey(target)
	m.ensureDevVisible()
	return m
}

// virtualNets returns the indices of the virtual interfaces, in collector order.
func (m Model) virtualNets() []int {
	var out []int
	for i, n := range m.nets {
		if isVirtualIface(n.Name) {
			out = append(out, i)
		}
	}
	return out
}

// rowKind distinguishes selectable rows from list chrome.
type rowKind int

const (
	rowHeader rowKind = iota
	rowDevice
	rowVirtual
)

// perfRow is one rendered line of the resource list.
type perfRow struct {
	kind  rowKind
	title string
	dev   int // index into devices(); -1 for headers and the summary
	count int
	rate  float64
}

// perfRows groups the device list into SYSTEM / GPUS / DISKS / NETWORK
// sections, collapsing virtual interfaces behind one summary row unless the
// user expanded them.
func (m Model) perfRows() []perfRow {
	devs := m.devices()
	virt := m.virtualNets()
	showSummary := len(virt) > 0
	if m.filter != "" {
		showSummary = slices.ContainsFunc(virt, m.devVisibleNet)
	}
	var rate float64
	for _, i := range virt {
		rate += m.nets[i].RxBps + m.nets[i].TxBps
	}

	var sys, gpus, disks, phys, exp []int
	for i, d := range devs {
		switch d.kind {
		case "cpu", "mem":
			if m.devVisible(i) {
				sys = append(sys, i)
			}
		case "gpu":
			if m.devVisible(i) {
				gpus = append(gpus, i)
			}
		case "disk", "zfs":
			if m.devVisible(i) {
				disks = append(disks, i)
			}
		case "net":
			if !isVirtualIface(d.id) {
				if m.devVisible(i) {
					phys = append(phys, i)
				}
				continue
			}
			if m.showVirtual && m.devVisible(i) {
				exp = append(exp, i)
			}
		}
	}

	var rows []perfRow
	add := func(title string, idxs []int) {
		if len(idxs) == 0 {
			return
		}
		rows = append(rows, perfRow{kind: rowHeader, title: title, dev: -1})
		for _, i := range idxs {
			rows = append(rows, perfRow{kind: rowDevice, dev: i})
		}
	}
	add("SYSTEM", sys)
	add("GPUS", gpus)
	add("DISKS", disks)

	if len(phys) > 0 || len(virt) > 0 {
		rows = append(rows, perfRow{kind: rowHeader, title: "NETWORK", dev: -1})
		for _, i := range phys {
			rows = append(rows, perfRow{kind: rowDevice, dev: i})
		}
		if showSummary && (!m.hideIdle || rate > 0 || m.selectionIsVirtual(virt)) {
			rows = append(rows, perfRow{kind: rowVirtual, dev: -1, count: len(virt), rate: rate})
		}
		for _, i := range exp {
			rows = append(rows, perfRow{kind: rowDevice, dev: i})
		}
	}
	return rows
}

// devVisible reports whether devices[i] renders under the active filters,
// keeping the selected row visible even when it would otherwise be hidden.
func (m Model) devVisible(i int) bool {
	devs := m.devices()
	if i < 0 || i >= len(devs) {
		return false
	}
	if i == m.devSel {
		if m.filter != "" && !m.filtered(devs[i].label) && !m.filtered(devs[i].id) {
			return false
		}
		return true
	}
	return m.devNavigable(i)
}

// devVisibleNet is devVisible without the "selected stays visible" rule (the
// virtual summary must not appear just because a virtual row is selected).
func (m Model) devVisibleNet(i int) bool {
	if i < 0 || i >= len(m.nets) {
		return false
	}
	n := m.nets[i]
	if m.filter != "" && !m.filtered(n.Name) {
		return false
	}
	if m.hideIdle && n.RxBps+n.TxBps == 0 {
		return false
	}
	return true
}

// selectionIsVirtual reports whether the cursor sits on one of the virtual
// interfaces in virt (indices into m.nets).
func (m Model) selectionIsVirtual(virt []int) bool {
	if m.devSel < 0 || m.devSel >= len(m.devices()) {
		return false
	}
	id := m.devices()[m.devSel].id
	for _, i := range virt {
		if m.nets[i].Name == id {
			return true
		}
	}
	return false
}

// renderPerformance lays the Performance tab out for the current terminal:
// side-by-side when the terminal is wide and landscape, stacked vertically
// (inspector on top) on narrow or portrait screens.
func (m Model) renderPerformance() string {
	if m.overview {
		return m.renderOverview()
	}
	totalH := max(m.bodyHeight(), 6)
	if m.stackedLayout() {
		innerW := m.width - 2
		// One stable inspector height for every resource, so switching devices
		// (h/l) does not resize the pane. Size it to the taller of the CPU/Memory
		// inspectors — the tall system views, independent of the selection — so
		// the top-process list fits; other resources render into the same height,
		// padding with blank rows or trimming their optional tail. The device list
		// keeps a usable minimum and scrolls to the selection.
		const minBot = 14
		cpuLines := m.cpuDetail(innerW, totalH)
		memLines := m.memDetail(innerW, totalH)
		topH := max(len(cpuLines), len(memLines))
		topH += 2
		if topH > totalH-minBot {
			topH = totalH - minBot
		}
		if topH < 12 {
			topH = 12
		}
		if topH > totalH-5 {
			topH = totalH - 5
		}
		if topH < 5 {
			topH = totalH / 2
		}
		botH := totalH - topH
		// Reuse cpuLines/memLines directly when they already fit topH-2 so
		// stacked layout does not build the selected detail pane twice.
		var detail []string
		devs := m.devices()
		if len(devs) > 0 {
			idx := m.devSel
			if idx < 0 || idx >= len(devs) {
				idx = 0
			}
			switch devs[idx].kind {
			case "cpu":
				if len(cpuLines) <= topH-2 {
					detail = cpuLines
				}
			case "mem":
				if len(memLines) <= topH-2 {
					detail = memLines
				}
			}
		}
		if detail == nil {
			detail = m.renderDetail(innerW, topH-2)
		}
		top := m.pane(m.inspectorTitle(), detail, m.width, topH, false)
		bottom := m.pane("Devices", m.renderDeviceList(innerW, botH-2), m.width, botH, true)
		return clampLines(append(top, bottom...), m.width, totalH)
	}

	// The device list needs room for a clean GPU label, a 12-cell value column
	// ("1023.9 KiB/s") and a 30-cell sparkline.
	leftW := min(max(m.width*2/3, 46), 80)
	rightW := m.width - leftW - 1
	if rightW < 12 {
		rightW = 12
		leftW = m.width - rightW - 1
	}
	left := m.pane("Devices", m.renderDeviceList(leftW-2, totalH-2), leftW, totalH, true)
	right := m.pane(m.inspectorTitle(), m.renderDetail(rightW-2, totalH-2), rightW, totalH, false)
	lines := make([]string, 0, totalH)
	for i := range totalH {
		var l, r string
		if i < len(left) {
			l = left[i]
		}
		if i < len(right) {
			r = right[i]
		}
		lines = append(lines, PadRight(l, leftW)+" "+PadRight(r, rightW))
	}
	return clampLines(lines, m.width, totalH)
}

// stackedLayout reports whether the Performance tab uses the vertical layout.
func (m Model) stackedLayout() bool {
	return m.width < 110 || m.height > m.width
}

// renderDeviceList renders the visible slice of the grouped resource list,
// keeping the selected device on screen. height is the content height inside
// the pane border.
func (m Model) renderDeviceList(width, height int) []string {
	if height < 1 {
		return nil
	}
	rows := m.perfRows()
	if len(rows) == 0 {
		return []string{m.pal.dim.Render("no matching devices")}
	}
	devs := m.devices()
	selKey := m.selKey()
	selIdx := 0
	for i, r := range rows {
		if r.kind == rowDevice && devs[r.dev].key == selKey {
			selIdx = i
			break
		}
	}
	start := 0
	if selIdx >= height {
		start = selIdx - height + 1
	}
	if start > len(rows)-height {
		start = len(rows) - height
	}
	if start < 0 {
		start = 0
	}
	end := min(start+height, len(rows))

	const valueW = 12
	sparkW := 30
	if width < 60 {
		sparkW = 14
	}
	// marker(2) + label + space + value(12) + space + sparkline + trailing
	// space, so the sparkline never touches the pane border.
	labelW := max(width-sparkW-valueW-5, 6)

	out := make([]string, 0, end-start)
	for _, r := range rows[start:end] {
		switch r.kind {
		case rowHeader:
			out = append(out, PadRight(m.pal.heading.Render(Truncate(" "+r.title, width)), width))
		case rowVirtual:
			marker := "▸"
			if m.showVirtual {
				marker = "▾"
			}
			label := fmt.Sprintf("%s Virtual / Docker (%d)", marker, r.count)
			rate := m.pal.rateStyle(r.rate).Render(PadLeft(FormatRate(r.rate), valueW))
			line := "  " + PadRight(Truncate(label, labelW), labelW) + " " +
				rate + " " + strings.Repeat(" ", sparkW+1)
			out = append(out, PadRight(line, width))
		default:
			d := devs[r.dev]
			isSel := d.key == selKey
			cursor := "  "
			if isSel {
				cursor = "> "
			}
			// Nested SGR resets would cut a reversed selection in half, so the
			// selected row keeps its semantic colours off and relies on the
			// reverse-video highlight (and the "> " gutter under NO_COLOR).
			vals := m.ringValues(d.key)
			var value, spark string
			if isSel {
				value = PadLeft(d.value, valueW)
				spark = Spark(vals, sparkW, sparkMax(d.kind))
			} else {
				value = m.deviceValue(d, valueW)
				spark = m.pal.spark(vals, sparkW, sparkMax(d.kind), d.kind)
			}
			line := cursor + PadRight(m.deviceRowLabel(d, labelW), labelW) + " " +
				value + " " + spark + " "
			if isSel {
				line = m.pal.sel.Render(PadRight(line, width))
			} else {
				line = PadRight(line, width)
			}
			out = append(out, line)
		}
	}
	return out
}

// deviceRowLabel formats a device row label for labelW cells. GPU rows keep
// their normalized model name intact and append driver and PCI address only
// when each fits completely, avoiding half-truncated suffixes like "RTX 309…".
func (m Model) deviceRowLabel(d perfDevice, labelW int) string {
	if d.kind != "gpu" {
		return Truncate(d.label, labelW)
	}
	for i, g := range m.gpus {
		if g.Static.ID != d.id {
			continue
		}
		out := fmt.Sprintf("GPU %d", i)
		if name := gpuDisplayName(g.Static); name != "" {
			out += "  " + name
		}
		if g.Static.Driver != "" {
			if withDriver := out + "  " + g.Static.Driver; displayWidth(withDriver) <= labelW {
				out = withDriver
				if g.Static.ID != "" {
					if withPCI := out + "  " + g.Static.ID; displayWidth(withPCI) <= labelW {
						out = withPCI
					}
				}
			}
		}
		return Truncate(out, labelW)
	}
	return Truncate(d.label, labelW)
}

// deviceValue pads and colours a list row value by semantics: load colours for
// percentages, cyan for live transfer rates, muted gray when idle.
func (m Model) deviceValue(d perfDevice, width int) string {
	padded := PadLeft(d.value, width)
	if d.kind == "net" || d.kind == "zfs" {
		return m.pal.rateStyle(d.raw).Render(padded)
	}
	return m.pal.loadStyle(d.raw).Render(padded)
}

func (m Model) ringValues(key string) []float64 {
	if r := m.rings[key]; r != nil {
		return r.Values()
	}
	return nil
}

func (m Model) ringLen(key string) int {
	if r := m.rings[key]; r != nil {
		return r.n
	}
	return 0
}

// sparkMax scales the sparkline: percentages are fixed at 100, rates auto-scale.
func sparkMax(kind string) float64 {
	switch kind {
	case "net", "zfs":
		return 0
	default:
		return 100
	}
}

// inspectorTitle is the title of the detail pane: the selected device, with
// its identifying attributes.
func (m Model) inspectorTitle() string {
	devs := m.devices()
	if len(devs) == 0 {
		return "Inspector"
	}
	idx := m.devSel
	if idx < 0 || idx >= len(devs) {
		idx = 0
	}
	d := devs[idx]
	switch d.kind {
	case "cpu":
		if m.cpu.Name != "" {
			return "CPU  " + m.cpu.Name
		}
		return "CPU"
	case "mem":
		return "Memory"
	case "disk":
		return "Disk  " + d.id
	case "net":
		return "Network  " + d.id
	case "zfs":
		return "ZFS  " + d.id
	}
	for i, g := range m.gpus {
		if g.Static.ID == d.id {
			return fmt.Sprintf("GPU %d  %s  %s  %s", i, gpuDisplayName(g.Static), g.Static.Driver, g.Static.ID)
		}
	}
	return d.label
}

// renderDetail renders the pane for the selected device. height is the content
// height available; details that would overflow trim their optional tail
// (top processes) instead of being cut mid-row.
func (m Model) renderDetail(width, height int) []string {
	devs := m.devices()
	if len(devs) == 0 {
		return []string{m.pal.dim.Render("no devices")}
	}
	idx := m.devSel
	if idx < 0 || idx >= len(devs) {
		idx = 0
	}
	d := devs[idx]
	switch d.kind {
	case "cpu":
		return m.cpuDetail(width, height)
	case "mem":
		return m.memDetail(width, height)
	case "disk":
		return m.diskDetail(width, d.id)
	case "net":
		return m.netDetail(width, d.id)
	case "zfs":
		return m.zfsDetail(width, height, d.id)
	default:
		return m.gpuDetail(width, height, d.id)
	}
}

// detailSparkWidth leaves room for the 14-cell label column and a margin.
func detailSparkWidth(width, reserved int) int {
	w := max(width-reserved, 4)
	return w
}

func (m Model) cpuDetail(width, height int) []string {
	c := m.cpu
	tempStyle := m.pal.value
	if c.TempC.OK {
		tempStyle = m.pal.tempStyle(c.TempC.V)
	}
	freq := OptPct(c.FreqMHz) + " MHz"
	if c.FreqMHz.OK && c.FreqSource != "" {
		freq += " (" + c.FreqSource + ")"
	}
	left := []kvCell{
		{label: "utilization", value: m.pal.pctText(c.UtilizationPct) + " %", style: m.pal.value},
		{label: "kernel", value: m.pal.pctText(c.KernelPct) + " %", style: m.pal.value},
		{label: "frequency", value: freq, style: m.pal.value},
		{label: "base", value: OptPct(c.BaseFreqMHz) + " MHz", style: m.pal.value},
		{label: "governor", value: OptString(c.Governor), style: m.pal.value},
		{label: "driver", value: OptString(c.ScalingDriver), style: m.pal.value},
	}
	right := []kvCell{
		{label: "epp", value: OptString(c.EPP), style: m.pal.value},
		{label: "temp", value: withUnit(c.TempC, "°C"), style: tempStyle},
		{label: "power", value: withUnit(c.PowerW, "W"), style: m.pal.value},
		{label: "sockets", value: fmt.Sprintf("%d (%d logical)", c.Sockets, c.LogicalCPUs), style: m.pal.value},
		{label: "processes", value: fmt.Sprintf("%d / %d threads", c.Processes, c.Threads), style: m.pal.value},
		{label: "uptime", value: formatUptime(c.UptimeSeconds), style: m.pal.value},
		{label: "load", value: fmt.Sprintf("%s %s %s",
			OptPct(c.LoadAvg[0]), OptPct(c.LoadAvg[1]), OptPct(c.LoadAvg[2])), style: m.pal.value},
	}
	lines := m.gridParts(left, right, width)
	if lines == nil {
		for _, cell := range append(append([]kvCell{}, left...), right...) {
			lines = append(lines, m.pal.label.Render(PadRight(cell.label, 14))+cell.style.Render(cell.value))
		}
	}
	lines = append(lines,
		m.pal.kv("caches", fmt.Sprintf("L1 %s  L2 %s  L3 %s", OptBytes(c.L1Bytes), OptBytes(c.L2Bytes), OptBytes(c.L3Bytes))),
		m.pal.kv("spark", m.pal.sparkLeft(m.ringValues("cpu"), detailSparkWidth(width, 16), 100, "cpu")),
		m.pal.kv("virt", OptString(c.Virtualization)),
	)
	lines = m.appendTopProcs(lines, width, height, true, "top processes by CPU")
	if height > 0 && len(lines)+2 > height {
		if len(lines) > height {
			lines = lines[:height]
		}
		return lines
	}
	lines = append(lines, "", m.pal.heading.Render("per-thread"))
	// Four columns of per-thread utilisation.
	cols := 4
	if width < 60 {
		cols = 2
	}
	per := (len(c.PerThreadPct) + cols - 1) / cols
	for row := range per {
		var parts []string
		for col := 0; col < cols; col++ {
			i := col*per + row
			if i >= len(c.PerThreadPct) {
				continue
			}
			parts = append(parts, PadRight(fmt.Sprintf("cpu%d %s%%", i, m.pal.pctText(c.PerThreadPct[i])), width/cols))
		}
		if height > 0 && len(lines) >= height {
			break
		}
		lines = append(lines, strings.Join(parts, ""))
	}
	return lines
}

func (m Model) memDetail(width, height int) []string {
	s := m.mem
	lines := []string{
		m.pal.kv("used", fmt.Sprintf("%s / %s (%s %%)", FormatBytes(s.Used), FormatBytes(s.Total),
			m.pal.pctText(pctOf(s.Used, s.Total)))),
		m.pal.kv("spark", m.pal.sparkLeft(m.ringValues("mem"), detailSparkWidth(width, 16), 100, "mem")),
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
	return m.appendTopProcs(lines, width, height, false, "top processes by memory")
}

func (m Model) diskDetail(width int, id string) []string {
	for _, d := range m.disks {
		if d.ID != id {
			continue
		}
		mounts := "—"
		if len(d.Mounts) > 0 {
			mounts = strings.Join(d.Mounts, ", ")
		}
		return []string{
			m.pal.kv("busy", m.pal.pctText(d.BusyPct)+" %"),
			m.pal.kv("spark", m.pal.sparkLeft(m.ringValues("disk:"+id), detailSparkWidth(width, 16), 100, "disk")),
			m.pal.kvStyle("read", FormatRate(d.ReadBps), m.pal.rateStyle(d.ReadBps)),
			m.pal.kv("read graph", m.pal.sparkLeft(m.ringValues("disk:"+id+":read"), detailSparkWidth(width, 20), 0, "disk")),
			m.pal.kvStyle("write", FormatRate(d.WriteBps), m.pal.rateStyle(d.WriteBps)),
			m.pal.kv("write graph", m.pal.sparkLeft(m.ringValues("disk:"+id+":write"), detailSparkWidth(width, 20), 0, "disk")),
			m.pal.kv("response", fmt.Sprintf("%.2f ms", d.ResponseMs)),
			m.pal.kv("model", OptString(d.Model)),
			m.pal.kv("kind", d.Kind),
			m.pal.kv("capacity", OptBytes(d.CapacityBytes)),
			m.pal.kv("read total", FormatBytes(d.ReadTotal)),
			m.pal.kv("write total", FormatBytes(d.WriteTotal)),
			m.pal.kv("mounts", mounts),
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
			m.pal.kvStyle("rx", FormatRate(n.RxBps), m.pal.rateStyle(n.RxBps)),
			m.pal.kv("rx graph", m.pal.sparkLeft(m.ringValues("net:"+name+":rx"), detailSparkWidth(width, 20), 0, "net")),
			m.pal.kvStyle("tx", FormatRate(n.TxBps), m.pal.rateStyle(n.TxBps)),
			m.pal.kv("tx graph", m.pal.sparkLeft(m.ringValues("net:"+name+":tx"), detailSparkWidth(width, 20), 0, "net")),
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

// zfsDetail renders the ZFS pool inspector: topology, aggregate member-disk
// activity, and the processes doing the most disk I/O. The kernel exposes no
// per-process per-pool attribution (/proc/<pid>/io is device-agnostic and the
// objset kstats are per-dataset), so the process list ranks system-wide disk
// I/O and is labelled as such rather than implying pool-specific accounting.
func (m Model) zfsDetail(width, height int, name string) []string {
	p, ok := m.poolByName(name)
	if !ok {
		return []string{"ZFS pool " + name + " disappeared"}
	}
	readBps, writeBps, maxBusy, capacity, present := m.poolStats(name)
	lines := []string{
		m.pal.kv("state", p.State),
		m.pal.kv("layout", p.Layout),
		m.pal.kv("disks", fmt.Sprintf("%d", present)),
		m.pal.kv("busy", m.pal.pctText(maxBusy)+" %"),
		m.pal.kv("spark", m.pal.sparkLeft(m.ringValues("zfs:"+name), detailSparkWidth(width, 16), 0, "zfs")),
		m.pal.kvStyle("read", FormatRate(readBps), m.pal.rateStyle(readBps)),
		m.pal.kv("read graph", m.pal.sparkLeft(m.ringValues("zfs:"+name+":read"), detailSparkWidth(width, 20), 0, "zfs")),
		m.pal.kvStyle("write", FormatRate(writeBps), m.pal.rateStyle(writeBps)),
		m.pal.kv("write graph", m.pal.sparkLeft(m.ringValues("zfs:"+name+":write"), detailSparkWidth(width, 20), 0, "zfs")),
		m.pal.kv("raw size", FormatBytes(capacity)),
		m.pal.kv("members", strings.Join(p.Members, ", ")),
	}
	procs := diskProcList(m.table)
	// Keep the tail whole: blank + heading + caveat + column header + at least
	// one process row, otherwise leave it out instead of cutting it mid-row.
	if height <= 0 || height-len(lines) >= 5 {
		lines = append(lines, "",
			m.pal.heading.Render("top processes by disk I/O"),
			m.pal.dim.Render("  (system-wide disk I/O; no per-pool attribution)"),
		)
		if len(procs) == 0 {
			lines = append(lines, m.pal.dim.Render("  (no processes)"))
			return lines
		}
		if height > 0 {
			avail := height - len(lines) - 1 // the column-header row
			if avail <= 0 {
				return lines
			}
			if avail < len(procs) {
				procs = procs[:avail]
			}
		}
		lines = append(lines, m.diskProcHeader())
		for _, pr := range procs {
			lines = append(lines, m.diskProcRow(pr, width))
		}
	}
	return lines
}

// diskProc is one process entry of the ZFS inspector.
type diskProc struct {
	pid  uint32
	bps  float64
	name string
}

// topK rearranges list so the k best elements (per the strict order better)
// come first, in order. Partial selection is O(k·n): these lists feed the
// top-5/top-12 tails of a 1000-process table on EVERY frame, and a full
// O(n²) sort to extract five rows is how a monitor eats the CPU it claims
// to save.
func topK[T any](list []T, k int, better func(a, b T) bool) {
	if k > len(list) {
		k = len(list)
	}
	for i := 0; i < k; i++ {
		best := i
		for j := i + 1; j < len(list); j++ {
			if better(list[j], list[best]) {
				best = j
			}
		}
		list[i], list[best] = list[best], list[i]
	}
}

// diskProcList ranks the process table by disk I/O, highest first (top 5).
// Processes whose deltas are not yet known (Valid=false) are skipped.
func diskProcList(table models.ProcessTable) []diskProc {
	list := make([]diskProc, 0, len(table.Procs))
	for pid, proc := range table.Procs {
		if proc == nil || !proc.Valid || proc.Usage.DiskBps <= 0 {
			continue
		}
		list = append(list, diskProc{pid: pid, bps: proc.Usage.DiskBps, name: DisplayName(proc)})
	}
	// Stable order: by rate desc, then pid asc.
	topK(list, 5, func(a, b diskProc) bool {
		return a.bps > b.bps || (a.bps == b.bps && a.pid < b.pid)
	})
	if len(list) > 5 {
		list = list[:5]
	}
	return list
}

func (m Model) diskProcHeader() string {
	return m.pal.label.Render(fmt.Sprintf("  %7s  %10s  %s", "PID", "DISK", "NAME"))
}

func (m Model) diskProcRow(p diskProc, width int) string {
	nameW := max(width-23, 4)
	return fmt.Sprintf("  %7d  %s  %s",
		p.pid,
		m.pal.rateStyle(p.bps).Render(PadLeft(FormatRate(p.bps), 10)),
		Truncate(p.name, nameW))
}

// usageProc is one system-wide process entry of the CPU/Memory inspectors.
type usageProc struct {
	pid uint32
	cpu float64
	mem uint64
}

// topUsageProcs returns the top five processes by CPU (byCPU) or by resident
// memory — the detail inspectors' budget.
func topUsageProcs(table models.ProcessTable, byCPU bool) []usageProc {
	return topUsageProcsN(table, byCPU, 5)
}

// topUsageProcsN returns the top n processes by CPU (byCPU) or by resident
// memory, highest first with a pid-ascending tiebreak. Only processes with a
// non-zero value of the ranked metric are listed, so an idle machine shows
// "(no processes)" rather than a wall of zeroes. The Overview cards ask for
// more rows than a detail pane does.
func topUsageProcsN(table models.ProcessTable, byCPU bool, n int) []usageProc {
	list := make([]usageProc, 0, len(table.Procs))
	for _, p := range table.Procs {
		if p == nil {
			continue
		}
		cpu, mem := p.Usage.CPUPct, p.Usage.MemoryBytes
		if (byCPU && cpu <= 0) || (!byCPU && mem == 0) {
			continue
		}
		list = append(list, usageProc{pid: p.PID, cpu: cpu, mem: mem})
	}
	topK(list, n, func(a, b usageProc) bool {
		if byCPU {
			return a.cpu > b.cpu || (a.cpu == b.cpu && a.pid < b.pid)
		}
		return a.mem > b.mem || (a.mem == b.mem && a.pid < b.pid)
	})
	if n < 0 {
		n = 0
	}
	if len(list) > n {
		list = list[:n]
	}
	return list
}

func (m Model) usageProcHeader(byCPU bool) string {
	if byCPU {
		return m.pal.label.Render(fmt.Sprintf("  %7s  %6s  %9s  %s", "PID", "CPU %", "MEM", "NAME"))
	}
	return m.pal.label.Render(fmt.Sprintf("  %7s  %9s  %6s  %s", "PID", "MEM", "CPU %", "NAME"))
}

func (m Model) usageProcRow(p usageProc, width int, byCPU bool) string {
	name := ""
	if proc, ok := m.table.Procs[p.pid]; ok {
		name = DisplayName(proc)
	}
	nameW := max(width-30, 4)
	cpu := PadLeft(m.pal.pctText(p.cpu)+"%", 6)
	mem := FormatBytes(p.mem)
	if byCPU {
		return fmt.Sprintf("  %7d  %s  %9s  %s", p.pid, cpu, mem, Truncate(name, nameW))
	}
	return fmt.Sprintf("  %7d  %9s  %s  %s", p.pid, mem, cpu, Truncate(name, nameW))
}

// appendTopProcs adds a budgeted top-process section to an inspector. The tail
// is kept whole (blank + heading + column header + at least one row); when the
// pane is too short it is omitted rather than cut mid-row, matching gpuDetail.
func (m Model) appendTopProcs(lines []string, width, height int, byCPU bool, heading string) []string {
	if height > 0 && height-len(lines) < 4 {
		return lines
	}
	procs := topUsageProcs(m.table, byCPU)
	lines = append(lines, "", m.pal.heading.Render(heading))
	if len(procs) == 0 {
		return append(lines, m.pal.dim.Render("  (no processes)"))
	}
	if height > 0 {
		avail := height - len(lines) - 1 // the column-header row
		if avail <= 0 {
			return lines
		}
		if avail < len(procs) {
			procs = procs[:avail]
		}
	}
	lines = append(lines, m.usageProcHeader(byCPU))
	for _, p := range procs {
		lines = append(lines, m.usageProcRow(p, width, byCPU))
	}
	return lines
}

func optLinkSpeed(v models.Opt[uint64]) string {
	if !v.OK {
		return "—"
	}
	return fmt.Sprintf("%.1f Gbit/s", float64(v.V)*8/1e9)
}

// gpuDetail renders the GPU inspector: metrics in a two-column grid when the
// pane is wide, unavailable sensors omitted, and the top processes by GPU %
// with their names.
func (m Model) gpuDetail(width, height int, id string) []string {
	for _, g := range m.gpus {
		if g.Static.ID != id {
			continue
		}
		s, d := g.Static, g.Dynamic
		left := []kvCell{{
			label: "util",
			value: OptPct(d.UtilizationPct) + " % " + d.UtilizationSrc,
			style: m.pal.loadStyle(d.UtilizationPct.Or(0)),
		}}
		hasVRAM := d.VRAMUsed.OK || d.VRAMTotal.OK
		if hasVRAM {
			left = append(left, kvCell{label: "vram",
				value: OptBytes(d.VRAMUsed) + " / " + OptBytes(d.VRAMTotal), style: m.pal.value})
		}
		// Sparklines fill the metric column exactly, so the grid never
		// truncates a graph into a row of ellipses.
		graphW := 24
		if colW := (width - 1) / 2; colW >= 32 {
			graphW = min(colW-12, 24)
		} else if width-14 > 4 {
			graphW = width - 14
		}
		if vals := m.ringValues("gpu:" + id); len(vals) > 0 {
			left = append(left, kvCell{label: "util graph",
				value: m.pal.sparkLeft(vals, graphW, 100, "gpu"), style: m.pal.value})
		}
		if hasVRAM {
			if vals := m.ringValues("gpu:" + id + ":vram"); len(vals) > 0 {
				left = append(left, kvCell{label: "vram graph",
					value: m.pal.sparkLeft(vals, graphW, 100, "gpu"), style: m.pal.value})
			}
		}
		if d.EncoderPct.OK || d.DecoderPct.OK {
			left = append(left, kvCell{label: "enc/dec",
				value: OptPct(d.EncoderPct) + " / " + OptPct(d.DecoderPct) + " %", style: m.pal.value})
		}

		var right []kvCell
		if d.ClockMHz.OK || d.MaxClockMHz.OK {
			right = append(right, kvCell{label: "clock",
				value: fmt.Sprintf("%s / %s MHz", OptPct(d.ClockMHz), OptPct(d.MaxClockMHz)), style: m.pal.value})
		}
		if d.MemClockMHz.OK || d.MaxMemClockMHz.OK {
			right = append(right, kvCell{label: "mem clock",
				value: fmt.Sprintf("%s / %s MHz", OptPct(d.MemClockMHz), OptPct(d.MaxMemClockMHz)), style: m.pal.value})
		}
		if d.TempC.OK {
			right = append(right, kvCell{label: "temp",
				value: withUnit(d.TempC, "°C"), style: m.pal.tempStyle(d.TempC.V)})
		}
		if d.PowerW.OK || d.MaxPowerW.OK {
			right = append(right, kvCell{label: "power",
				value: withUnit(d.PowerW, "W") + " / " + withUnit(d.MaxPowerW, "W"), style: m.pal.value})
		}
		if d.FanPct.OK || d.FanRPM.OK {
			right = append(right, kvCell{label: "fan",
				value: withUnit(d.FanPct, "%") + " / " + withUnit(d.FanRPM, "rpm"), style: m.pal.value})
		}
		if d.PCIeGen.OK || d.PCIeLanes.OK || s.MaxPCIeGen.OK || s.MaxPCIeLanes.OK {
			right = append(right, kvCell{label: "pcie",
				value: fmt.Sprintf("gen %s × %s (max %s × %s)",
					optInt(d.PCIeGen), optInt(d.PCIeLanes), optInt(s.MaxPCIeGen), optInt(s.MaxPCIeLanes)),
				style: m.pal.value})
		}
		if d.PCIeRxKiBs.OK || d.PCIeTxKiBs.OK {
			right = append(right, kvCell{label: "pcie i/o",
				value: optRate(d.PCIeRxKiBs) + " / " + optRate(d.PCIeTxKiBs), style: m.pal.value})
		}
		if s.Name != "" && gpuDisplayName(s) != s.Name {
			right = append(right, kvCell{label: "device", value: s.Name, style: m.pal.value})
		}

		lines := m.gridParts(left, right, width)
		if lines == nil {
			for _, c := range append(append([]kvCell{}, left...), right...) {
				lines = append(lines, m.pal.label.Render(PadRight(c.label, 12))+c.style.Render(c.value))
			}
		}

		procs := gpuProcList(g)
		// Keep the tail whole: blank + heading + column header + at least one
		// process row, otherwise leave it out instead of cutting it mid-row.
		if height <= 0 || height-len(lines) >= 4 {
			lines = append(lines, "", m.pal.heading.Render("top processes by GPU %"))
			if len(procs) == 0 {
				lines = append(lines, m.pal.dim.Render("  (no processes)"))
				return lines
			}
			if height > 0 {
				avail := height - len(lines) - 1 // the column-header row
				if avail <= 0 {
					return lines
				}
				if avail < len(procs) {
					procs = procs[:avail]
				}
			}
			lines = append(lines, m.gpuProcHeader())
			for _, p := range procs {
				lines = append(lines, m.gpuProcRow(p, width))
			}
		}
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

// gpuProc is one process entry of the GPU inspector.
type gpuProc struct {
	pid uint32
	pct float64
	mem uint64
}

// gpuProcList returns the top five processes of a GPU by usage, highest first.
func gpuProcList(g models.GPUSnapshot) []gpuProc {
	return gpuProcListN(g, 5)
}

// gpuProcListN returns up to n processes of a GPU by usage, highest first.
func gpuProcListN(g models.GPUSnapshot, n int) []gpuProc {
	if n <= 0 {
		return nil
	}
	list := make([]gpuProc, 0, len(g.Procs))
	for pid, u := range g.Procs {
		list = append(list, gpuProc{pid: pid, pct: u.GPUPct.Or(0), mem: u.MemoryBytes.Or(0)})
	}
	// Stable order: by percentage desc, then pid asc.
	topK(list, n, func(a, b gpuProc) bool {
		return a.pct > b.pct || (a.pct == b.pct && a.pid < b.pid)
	})
	if len(list) > n {
		list = list[:n]
	}
	return list
}

func (m Model) gpuProcHeader() string {
	return m.pal.label.Render(fmt.Sprintf("  %7s  %6s  %9s  %s", "PID", "GPU %", "VRAM", "NAME"))
}

func (m Model) gpuProcRow(p gpuProc, width int) string {
	name := ""
	if proc, ok := m.table.Procs[p.pid]; ok {
		name = DisplayName(proc)
	}
	nameW := max(width-30, 4)
	return fmt.Sprintf("  %7d  %s  %9s  %s",
		p.pid,
		PadLeft(m.pal.pctText(p.pct)+"%", 6),
		FormatBytes(p.mem),
		Truncate(name, nameW))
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
