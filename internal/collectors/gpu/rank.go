package gpu

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

const integratedVRAMThreshold = 2 << 30

type deviceRank struct {
	connectedDisplay bool
	discrete         bool
	bootVGA          bool
	hasCardIndex     bool
	cardIndex        int
	pciBDF           string
}

type rankedSnapshot struct {
	snap models.GPUSnapshot
	rank deviceRank
}

// SortSnapshots orders GPU snapshots deterministically so the primary GPU is
// placed at index 0. Ranking priority:
//  1. Active connected display outputs (/sys/class/drm/card*-*/status == "connected").
//  2. Discrete GPU preferred over integrated GPU.
//  3. Primary boot VGA device (boot_vga == 1).
//  4. Stable tie-breaker by PCI BDF address, then DRM card index.
func SortSnapshots(snaps []models.GPUSnapshot, sysRoot string) {
	if len(snaps) < 2 {
		return
	}
	connectedByDir := map[string]map[string]bool{}
	var drmByPDev map[string]sysfsutil.DRMDevice
	drmLoaded := false
	lookupDRM := func(pdev string) (sysfsutil.DRMDevice, bool) {
		if !drmLoaded {
			drmLoaded = true
			if sysRoot != "" {
				if devs, err := sysfsutil.EnumerateDRM(sysRoot); err == nil {
					drmByPDev = make(map[string]sysfsutil.DRMDevice, len(devs))
					for _, d := range devs {
						if d.PDev == "" || !d.Enable {
							continue
						}
						if _, exists := drmByPDev[d.PDev]; !exists {
							drmByPDev[d.PDev] = d
						}
					}
				}
			}
		}
		d, ok := drmByPDev[pdev]
		return d, ok
	}

	ranked := make([]rankedSnapshot, len(snaps))
	for i, s := range snaps {
		ranked[i] = rankedSnapshot{
			snap: s,
			rank: rankOf(s, sysRoot, connectedByDir, lookupDRM),
		}
	}
	slices.SortFunc(ranked, func(a, b rankedSnapshot) int {
		return compareRank(a.rank, b.rank)
	})
	for i := range ranked {
		snaps[i] = ranked[i].snap
	}
}

func rankOf(
	s models.GPUSnapshot,
	sysRoot string,
	connectedByDir map[string]map[string]bool,
	lookupDRM func(string) (sysfsutil.DRMDevice, bool),
) deviceRank {
	r := deviceRank{
		discrete: isDiscrete(s),
		pciBDF:   strings.ToLower(strings.TrimSpace(s.Static.ID)),
	}
	cardPath := ""
	if s.Static.CardPath.OK && s.Static.CardPath.V != "" {
		cardPath = sysfsutil.NormalizeCardPath(s.Static.CardPath.V)
	} else if r.pciBDF != "" && lookupDRM != nil {
		if drm, ok := lookupDRM(r.pciBDF); ok {
			cardPath = sysfsutil.NormalizeCardPath(drm.CardPath)
		}
	}
	if cardPath != "" {
		drmDir := filepath.Dir(cardPath)
		cardName := filepath.Base(cardPath)
		conn, ok := connectedByDir[drmDir]
		if !ok {
			conn = sysfsutil.ConnectedDRMCards(drmDir)
			connectedByDir[drmDir] = conn
		}
		r.connectedDisplay = conn[cardName]
		if idx, ok := sysfsutil.CardIndex(cardPath); ok {
			r.hasCardIndex = true
			r.cardIndex = idx
		}
	}
	r.bootVGA = sysfsutil.BootVGA(cardPath, sysRoot, r.pciBDF)
	return r
}

func isDiscrete(s models.GPUSnapshot) bool {
	if s.Static.Integrated {
		return false
	}
	if s.Dynamic.VRAMTotal.OK && s.Dynamic.GTTTotal.OK &&
		s.Dynamic.VRAMTotal.V < integratedVRAMThreshold &&
		s.Dynamic.GTTTotal.V >= integratedVRAMThreshold {
		return false
	}
	return true
}

func compareRank(a, b deviceRank) int {
	if c := compareBoolDesc(a.connectedDisplay, b.connectedDisplay); c != 0 {
		return c
	}
	if c := compareBoolDesc(a.discrete, b.discrete); c != 0 {
		return c
	}
	if c := compareBoolDesc(a.bootVGA, b.bootVGA); c != 0 {
		return c
	}
	if c := cmp.Compare(a.pciBDF, b.pciBDF); c != 0 {
		return c
	}
	if c := compareBoolDesc(a.hasCardIndex, b.hasCardIndex); c != 0 {
		return c
	}
	return cmp.Compare(a.cardIndex, b.cardIndex)
}

func compareBoolDesc(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	default:
		return 1
	}
}
