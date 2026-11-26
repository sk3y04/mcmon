package sysfsutil

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// pciIDPaths are probed in order; the first readable file wins.
var pciIDPaths = []string{
	"/usr/share/hwdata/pci.ids",
	"/usr/share/misc/pci.ids",
	"/usr/share/pci.ids",
}

type pciDB struct {
	names   map[uint16]string
	devices map[uint16]map[uint16]string
}

var (
	pciOnce sync.Once
	pciData pciDB
)

func loadPCIIDs() pciDB {
	db := pciDB{names: map[uint16]string{}, devices: map[uint16]map[uint16]string{}}
	for _, p := range pciIDPaths {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var vendor uint16
		for _, line := range strings.Split(string(b), "\n") {
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if line[0] == '\t' {
				// One level of indentation: a device line, two tabs: subsystem.
				if strings.HasPrefix(line, "\t\t") {
					continue
				}
				f := strings.Fields(strings.TrimSpace(line))
				if len(f) < 2 || vendor == 0 {
					continue
				}
				if id, err := ParseHex16(f[0]); err == nil {
					if db.devices[vendor] == nil {
						db.devices[vendor] = map[uint16]string{}
					}
					db.devices[vendor][id] = strings.Join(f[1:], " ")
				}
				continue
			}
			f := strings.Fields(line)
			if len(f) < 2 {
				continue
			}
			if id, err := ParseHex16(f[0]); err == nil {
				vendor = id
				db.names[id] = strings.Join(f[1:], " ")
			}
		}
		break
	}
	return db
}

// LookupName resolves a marketing name from pci.ids, falling back to
// "<Vendor> GPU <device id>".
func LookupName(vendor, device uint16) string {
	pciOnce.Do(func() { pciData = loadPCIIDs() })
	if devs, ok := pciData.devices[vendor]; ok {
		if n, ok := devs[device]; ok {
			return n
		}
	}
	label := fmt.Sprintf("GPU %04x", device)
	switch vendor {
	case 0x10de:
		return "NVIDIA " + label
	case 0x1002:
		return "AMD " + label
	case 0x8086:
		return "Intel " + label
	}
	return fmt.Sprintf("%04x:%04x", vendor, device)
}

// VendorName returns the pci.ids vendor string when known.
func VendorName(vendor uint16) string {
	pciOnce.Do(func() { pciData = loadPCIIDs() })
	if n, ok := pciData.names[vendor]; ok {
		return n
	}
	return ""
}

// PCIFilePath is exported for tests that want to check the probe order.
func PCIFilePath() string {
	for _, p := range pciIDPaths {
		if _, err := os.Stat(p); err == nil {
			return filepath.Clean(p)
		}
	}
	return ""
}
