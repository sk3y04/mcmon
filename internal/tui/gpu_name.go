package tui

import (
	"fmt"
	"strings"

	"github.com/sk3y04/mcmon/internal/models"
)

const (
	pciVendorAMD    uint16 = 0x1002
	pciVendorNVIDIA uint16 = 0x10de
	pciVendorIntel  uint16 = 0x8086
)

// intelIGPUNames maps Intel integrated GPU PCI device IDs whose pci.ids entries
// use generic or misleading Xeon/Core controller descriptions without a model name.
var intelIGPUNames = map[uint16]string{
	// Sandy Bridge (2nd Gen)
	0x0102: "Intel HD Graphics 2000",
	0x0106: "Intel HD Graphics 2000",
	0x010a: "Intel HD Graphics P3000",
	0x0112: "Intel HD Graphics 3000",
	0x0116: "Intel HD Graphics 3000",
	0x0122: "Intel HD Graphics 3000",
	0x0126: "Intel HD Graphics 3000",
	// Ivy Bridge (3rd Gen)
	0x0152: "Intel HD Graphics 2500",
	0x0156: "Intel HD Graphics 2500",
	0x015a: "Intel HD Graphics 2500",
	0x0162: "Intel HD Graphics 4000",
	0x0166: "Intel HD Graphics 4000",
	0x016a: "Intel HD Graphics P4000",
	// Haswell (4th Gen)
	0x0402: "Intel HD Graphics",
	0x0406: "Intel HD Graphics",
	0x040a: "Intel HD Graphics",
	0x0412: "Intel HD Graphics 4600",
	0x0416: "Intel HD Graphics 4600",
	0x041a: "Intel HD Graphics P4600/P4700",
	0x041e: "Intel HD Graphics 4400",
	0x0a06: "Intel HD Graphics",
	0x0a16: "Intel HD Graphics 4400",
	0x0a26: "Intel HD Graphics 5000",
	0x0a2e: "Intel Iris Graphics 5100",
	0x0d22: "Intel Iris Pro Graphics 5200",
	0x0d26: "Intel Iris Pro Graphics 5200",
}

var intelBrands = []string{
	"Iris Pro Graphics",
	"Iris Plus Graphics",
	"Iris Xe Graphics",
	"Iris Graphics",
	"UHD Graphics",
	"HD Graphics",
	"Arc ",
}

var intelVerboseSuffixes = []string{
	" core processor family integrated graphics controller",
	" core processor integrated graphics controller",
	" core processor graphics controller",
	" processor family integrated graphics controller",
	" processor integrated graphics controller",
	" integrated graphics controller",
	" graphics controller",
	" integrated graphics",
}

// NormalizeGPUName turns a verbose pci.ids or driver GPU string into a concise
// display name while leaving already-clean names intact. The raw name remains
// preserved on models.GPUStatic.Name for detailed inspection and JSON output.
func NormalizeGPUName(vendorID, deviceID uint16, rawName string) string {
	raw := cleanSpaces(rawName)
	vid := vendorID
	if vid == 0 {
		vid = inferPCIVendor(raw)
	}

	switch vid {
	case pciVendorIntel:
		return normalizeIntelName(deviceID, raw)
	case pciVendorAMD:
		return normalizeBracketVendor("AMD", raw)
	case pciVendorNVIDIA:
		return normalizeBracketVendor("NVIDIA", raw)
	default:
		if raw == "" {
			return ""
		}
		if b, ok := trailingBracket(raw); ok {
			return b
		}
		return raw
	}
}

func gpuDisplayName(s models.GPUStatic) string {
	vid := s.VendorID
	if vid == 0 {
		switch s.Vendor {
		case models.VendorAMD:
			vid = pciVendorAMD
		case models.VendorNVIDIA:
			vid = pciVendorNVIDIA
		case models.VendorIntel:
			vid = pciVendorIntel
		}
	}
	return NormalizeGPUName(vid, s.DeviceID, s.Name)
}

func normalizeBracketVendor(vendor, raw string) string {
	if raw == "" {
		return ""
	}
	if b, ok := trailingBracket(raw); ok {
		return ensureVendorPrefix(vendor, b)
	}
	return ensureVendorPrefix(vendor, raw)
}

func normalizeIntelName(deviceID uint16, raw string) string {
	if deviceID != 0 && !hasIntelBrand(raw) {
		if name, ok := intelIGPUNames[deviceID]; ok {
			return name
		}
	}
	if raw == "" {
		return ""
	}
	if b, ok := trailingBracket(raw); ok {
		return ensureVendorPrefix("Intel", b)
	}
	cleaned := stripIntelXeonPrefix(raw)
	if brand, ok := extractIntelBrand(cleaned); ok {
		return ensureVendorPrefix("Intel", brand)
	}
	if gen, ok := stripIntelVerboseSuffix(cleaned); ok {
		if gen == "" {
			return "Intel Integrated Graphics"
		}
		return fmt.Sprintf("Intel Integrated Graphics (%s)", gen)
	}
	return ensureVendorPrefix("Intel", cleaned)
}

func trailingBracket(s string) (string, bool) {
	if !strings.HasSuffix(s, "]") {
		return "", false
	}
	open := strings.LastIndexByte(s, '[')
	if open < 0 {
		return "", false
	}
	inner := cleanSpaces(s[open+1 : len(s)-1])
	if inner == "" {
		return "", false
	}
	return inner, true
}

func ensureVendorPrefix(vendor, name string) string {
	if name == "" {
		return ""
	}
	if strings.EqualFold(name, vendor) {
		return name
	}
	if len(name) > len(vendor) && strings.EqualFold(name[:len(vendor)], vendor) {
		switch name[len(vendor)] {
		case ' ', '/', '-':
			return name
		}
	}
	return vendor + " " + name
}

func hasIntelBrand(s string) bool {
	low := strings.ToLower(s)
	for _, b := range intelBrands {
		if strings.Contains(low, strings.ToLower(b)) {
			return true
		}
	}
	return false
}

func extractIntelBrand(s string) (string, bool) {
	low := strings.ToLower(s)
	for _, b := range intelBrands {
		if idx := strings.Index(low, strings.ToLower(b)); idx >= 0 {
			return strings.TrimSpace(s[idx:]), true
		}
	}
	return "", false
}

func stripIntelXeonPrefix(s string) string {
	before, after, ok := strings.Cut(s, "/")
	if !ok {
		return s
	}
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(before)), "xeon ") {
		if rest := strings.TrimSpace(after); rest != "" {
			return rest
		}
	}
	return s
}

func stripIntelVerboseSuffix(s string) (string, bool) {
	low := strings.ToLower(s)
	for _, suffix := range intelVerboseSuffixes {
		if !strings.HasSuffix(low, suffix) {
			continue
		}
		stem := strings.TrimSpace(s[:len(s)-len(suffix)])
		stem = replaceGenerationWord(stem)
		lowStem := strings.ToLower(stem)
		if lowStem == "" || lowStem == "core" || lowStem == "core processor" {
			return "", true
		}
		return stem, true
	}
	return "", false
}

func replaceGenerationWord(s string) string {
	low := strings.ToLower(s)
	idx := strings.Index(low, " generation")
	if idx < 0 {
		return s
	}
	return s[:idx] + " Gen" + s[idx+len(" generation"):]
}

func inferPCIVendor(raw string) uint16 {
	low := strings.ToLower(raw)
	switch {
	case strings.Contains(low, "radeon"), strings.Contains(low, "instinct"), strings.HasPrefix(low, "amd "):
		return pciVendorAMD
	case strings.Contains(low, "geforce"), strings.Contains(low, "quadro"),
		strings.Contains(low, "tesla"), strings.Contains(low, "titan"), strings.HasPrefix(low, "nvidia "):
		return pciVendorNVIDIA
	case strings.Contains(low, "intel"), hasIntelBrand(raw),
		strings.Contains(low, "xeon e3-1200"), strings.Contains(low, "haswell"),
		strings.Contains(low, "broadwell"), strings.Contains(low, "skylake"),
		strings.Contains(low, "alder lake"), strings.Contains(low, "raptor lake"),
		strings.Contains(low, "battlemage"):
		return pciVendorIntel
	}
	return 0
}

func cleanSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
