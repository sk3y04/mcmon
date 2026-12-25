// Package sysfsutil holds the shared sysfs helpers used by the AMD and Intel
// GPU collectors: DRM card enumeration, hwmon lookup, PCIe link decoding and
// pci.ids name lookup.
package sysfsutil

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/sk3y04/mcmon/internal/models"
)

// DRMDevice is one /sys/class/drm/cardN entry.
type DRMDevice struct {
	CardPath   string // <SysRoot>/class/drm/cardN
	CardName   string // cardN
	DeviceDir  string // <CardPath>/device (symlink target resolved)
	PDev       string // PCI slot name, lower-case "0000:03:00.0"
	VendorID   uint16
	DeviceID   uint16
	Driver     string // basename of readlink(device/driver)
	RenderNode models.Opt[string]
	Enable     bool
}

// EnumerateDRM lists card nodes. Connectors such as card0-DP-1 are skipped.
func EnumerateDRM(sysRoot string) ([]DRMDevice, error) {
	dir := filepath.Join(sysRoot, "class", "drm")
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []DRMDevice
	for _, e := range ents {
		name := e.Name()
		if !isCardName(name) {
			continue
		}
		cardPath := filepath.Join(dir, name)
		devDir := filepath.Join(cardPath, "device")
		resolved, err := filepath.EvalSymlinks(devDir)
		if err != nil {
			resolved = devDir
		}
		d := DRMDevice{
			CardPath:  cardPath,
			CardName:  name,
			DeviceDir: resolved,
			Driver:    driverName(filepath.Join(devDir, "driver")),
			PDev:      strings.ToLower(filepath.Base(resolved)),
		}
		// A hypervisor or a synthetic tree may not encode the slot in the path;
		// PCI_SLOT_NAME in uevent is authoritative.
		if slot := ueventValue(devDir, "PCI_SLOT_NAME"); slot != "" {
			d.PDev = strings.ToLower(slot)
		}
		if vid, did, ok := pciIDs(devDir); ok {
			d.VendorID, d.DeviceID = vid, did
		}
		d.Enable = true
		if v := ReadString(filepath.Join(devDir, "enable")); v.OK && v.V == "0" {
			d.Enable = false
		}
		if nodes, _ := filepath.Glob(filepath.Join(devDir, "drm", "renderD*")); len(nodes) > 0 {
			d.RenderNode = models.Some("/dev/dri/" + filepath.Base(nodes[0]))
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b DRMDevice) int {
		ai, aok := CardIndex(a.CardName)
		bi, bok := CardIndex(b.CardName)
		if aok && bok {
			if c := cmp.Compare(ai, bi); c != 0 {
				return c
			}
		}
		return cmp.Compare(a.CardName, b.CardName)
	})
	return out, nil
}

// NormalizeCardPath cleans cardPath and strips a trailing "/device" segment
// when it points at a card's device child rather than the card directory.
func NormalizeCardPath(cardPath string) string {
	cardPath = filepath.Clean(cardPath)
	if filepath.Base(cardPath) == "device" {
		parent := filepath.Dir(cardPath)
		if isCardName(filepath.Base(parent)) {
			return parent
		}
	}
	return cardPath
}

// CardIndex parses the numeric DRM card index from a card name or path
// (for example, "/sys/class/drm/card1" -> 1).
func CardIndex(cardPath string) (int, bool) {
	if cardPath == "" {
		return 0, false
	}
	base := filepath.Base(NormalizeCardPath(cardPath))
	if !isCardName(base) {
		return 0, false
	}
	n, err := strconv.Atoi(base[4:])
	if err != nil {
		return 0, false
	}
	return n, true
}

// ConnectedDRMCards returns the set of DRM card names under drmDir (e.g.
// "card0") that have at least one connector whose status file reads "connected".
func ConnectedDRMCards(drmDir string) map[string]bool {
	ents, err := os.ReadDir(drmDir)
	if err != nil {
		return nil
	}
	connected := map[string]bool{}
	for _, e := range ents {
		name := e.Name()
		card, _, ok := strings.Cut(name, "-")
		if !ok || !isCardName(card) || connected[card] {
			continue
		}
		if s := ReadString(filepath.Join(drmDir, name, "status")); s.OK && s.V == "connected" {
			connected[card] = true
		}
	}
	return connected
}

// BootVGA reports whether the GPU's sysfs boot_vga attribute equals 1. It
// checks cardPath/device/boot_vga first and falls back to
// <sysRoot>/bus/pci/devices/<pdev>/boot_vga for devices without a DRM card.
func BootVGA(cardPath, sysRoot, pdev string) bool {
	if cardPath != "" {
		cardPath = NormalizeCardPath(cardPath)
		if v, ok := ReadUint(filepath.Join(cardPath, "device", "boot_vga")); ok {
			return v == 1
		}
	}
	if sysRoot != "" && pdev != "" {
		if v, ok := ReadUint(filepath.Join(sysRoot, "bus", "pci", "devices", strings.ToLower(pdev), "boot_vga")); ok {
			return v == 1
		}
	}
	return false
}

func isCardName(s string) bool {
	if !strings.HasPrefix(s, "card") || len(s) == 4 {
		return false
	}
	for _, c := range s[4:] {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func driverName(link string) string {
	t, err := os.Readlink(link)
	if err != nil {
		return ""
	}
	return filepath.Base(t)
}

func ueventValue(dir, key string) string {
	b, err := os.ReadFile(filepath.Join(dir, "uevent"))
	if err != nil {
		return ""
	}
	for line := range strings.SplitSeq(string(b), "\n") {
		if strings.HasPrefix(line, key+"=") {
			return strings.TrimSpace(line[len(key)+1:])
		}
	}
	return ""
}

// pciIDs reads vendor/device from the device files, falling back to uevent.
func pciIDs(devDir string) (vid, did uint16, ok bool) {
	if v := ReadString(filepath.Join(devDir, "vendor")); v.OK {
		if d := ReadString(filepath.Join(devDir, "device")); d.OK {
			vid, err1 := ParseHex16(v.V)
			did, err2 := ParseHex16(d.V)
			if err1 == nil && err2 == nil {
				return vid, did, true
			}
		}
	}
	ue := ueventValue(devDir, "PCI_ID")
	if i := strings.IndexByte(ue, ':'); i > 0 {
		vid, err1 := ParseHex16(ue[:i])
		did, err2 := ParseHex16(ue[i+1:])
		if err1 == nil && err2 == nil {
			return vid, did, true
		}
	}
	return 0, 0, false
}

// ParseHex16 parses "0x1002" or "1002".
func ParseHex16(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(strings.TrimPrefix(s, "0x"), "0X")
	v, err := strconv.ParseUint(s, 16, 16)
	if err != nil {
		return 0, fmt.Errorf("hex %q: %w", s, err)
	}
	return uint16(v), nil
}

// PCIeLinkInfo holds the negotiated and maximum link parameters.
type PCIeLinkInfo struct {
	CurGen, CurWidth models.Opt[int]
	MaxGen, MaxWidth models.Opt[int]
}

// PCIeLink computes the negotiated and maximum link over the pcieport
// ancestors, which avoids reporting the GPU endpoint's stale link. Values are
// the minimum along the path. An on-card switch that reports 1x gen1 is
// skipped in favour of the first non-trivial link further up (spec 1.8), and
// both maxima are discarded when they contradict the current values.
func PCIeLink(sysRoot, pdev string) PCIeLinkInfo {
	_, info := PCIeResolve(sysRoot, pdev)
	return info
}

// PCIeResolve discovers the pcieport ancestor directories for pdev once and
// returns the filtered port paths alongside the initial link parameters.
// Callers cache the returned ports and pass them to PCIeCurrentLink on
// subsequent 1 Hz ticks to avoid repeating symlink resolution and ancestor walks.
func PCIeResolve(sysRoot, pdev string) ([]string, PCIeLinkInfo) {
	start := filepath.Join(sysRoot, "bus", "pci", "devices", pdev)
	dir := start
	if r, err := filepath.EvalSymlinks(start); err == nil {
		dir = r
	}
	type link struct {
		dir                          string
		gen, width, maxGen, maxWidth int
	}
	var ports []link
	collect := func(d string) {
		l := link{dir: d}
		if g := GenFromSpeed(ReadString(filepath.Join(d, "current_link_speed"))); g.OK {
			l.gen = g.V
		}
		if w, ok := ReadInt(filepath.Join(d, "current_link_width")); ok && w > 0 {
			l.width = int(w)
		}
		if g := GenFromSpeed(ReadString(filepath.Join(d, "max_link_speed"))); g.OK {
			l.maxGen = g.V
		}
		if w, ok := ReadInt(filepath.Join(d, "max_link_width")); ok && w > 0 {
			l.maxWidth = int(w)
		}
		ports = append(ports, l)
	}
	root := filepath.Clean(sysRoot)
	for d := dir; strings.HasPrefix(d, root) && d != root; d = filepath.Dir(d) {
		if d == dir {
			continue // the endpoint itself is only a fallback
		}
		if driverName(filepath.Join(d, "driver")) == "pcieport" {
			collect(d)
		}
	}
	if len(ports) == 0 {
		collect(dir) // no bridge known: use the endpoint's own files
	}
	nontrivial := make([]link, 0, len(ports))
	for _, p := range ports {
		if p.width > 1 || p.maxWidth > 1 {
			nontrivial = append(nontrivial, p)
		}
	}
	if len(nontrivial) > 0 {
		ports = nontrivial
	}
	paths := make([]string, 0, len(ports))
	var curGen, curWidth, maxGen, maxWidth []int
	for _, p := range ports {
		paths = append(paths, p.dir)
		if p.gen > 0 {
			curGen = append(curGen, p.gen)
		}
		if p.width > 0 {
			curWidth = append(curWidth, p.width)
		}
		if p.maxGen > 0 {
			maxGen = append(maxGen, p.maxGen)
		}
		if p.maxWidth > 0 {
			maxWidth = append(maxWidth, p.maxWidth)
		}
	}
	var out PCIeLinkInfo
	if v, ok := minOf(curGen); ok {
		out.CurGen = models.Some(v)
	}
	if v, ok := minOf(curWidth); ok {
		out.CurWidth = models.Some(v)
	}
	if v, ok := minOf(maxGen); ok {
		out.MaxGen = models.Some(v)
	}
	if v, ok := minOf(maxWidth); ok {
		out.MaxWidth = models.Some(v)
	}
	// Broken reporting on bridges: a maximum below the current value is
	// meaningless, so drop both maxima rather than show a contradiction.
	if (out.MaxGen.OK && out.CurGen.OK && out.MaxGen.V < out.CurGen.V) ||
		(out.MaxWidth.OK && out.CurWidth.OK && out.MaxWidth.V < out.CurWidth.V) {
		out.MaxGen, out.MaxWidth = models.None[int](), models.None[int]()
	}
	return paths, out
}

// PCIeCurrentLink reads only the dynamic current_link_speed and
// current_link_width files on pre-resolved port directories from PCIeResolve.
func PCIeCurrentLink(ports []string) (gen, width models.Opt[int]) {
	for _, d := range ports {
		if g := GenFromSpeed(ReadString(filepath.Join(d, "current_link_speed"))); g.OK {
			if !gen.OK || g.V < gen.V {
				gen = g
			}
		}
		if w, ok := ReadInt(filepath.Join(d, "current_link_width")); ok && w > 0 {
			if !width.OK || int(w) < width.V {
				width = models.Some(int(w))
			}
		}
	}
	return gen, width
}

func minOf(v []int) (int, bool) {
	if len(v) == 0 {
		return 0, false
	}
	m := v[0]
	for _, x := range v[1:] {
		if x < m {
			m = x
		}
	}
	return m, true
}

// GenFromSpeed decodes "8.0 GT/s PCIe" to a PCIe generation (1..6).
func GenFromSpeed(s models.Opt[string]) models.Opt[int] {
	if !s.OK {
		return models.None[int]()
	}
	f := strings.Fields(s.V)
	if len(f) == 0 {
		return models.None[int]()
	}
	v, err := strconv.ParseFloat(strings.TrimSuffix(f[0], "GT/s"), 64)
	if err != nil {
		return models.None[int]()
	}
	switch {
	case v >= 64:
		return models.Some(6)
	case v >= 32:
		return models.Some(5)
	case v >= 16:
		return models.Some(4)
	case v >= 8:
		return models.Some(3)
	case v >= 5:
		return models.Some(2)
	case v >= 2.5:
		return models.Some(1)
	}
	return models.None[int]()
}
