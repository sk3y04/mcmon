package gpu

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu/sysfsutil"
	"github.com/sk3y04/mcmon/internal/models"
)

const integratedVRAMThreshold = 2 << 30

// rankConnInterval bounds how often DRM connector status files are re-read for
// multi-GPU ordering in Registry.Sample.
const rankConnInterval = 5 * time.Second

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

// staticRankMeta caches immutable per-device sysfs signals (resolved DRM card
// path, card index, and boot_vga) across 1 Hz samples between Discover cycles.
type staticRankMeta struct {
	cardPath     string
	drmDir       string
	cardName     string
	hasCardIndex bool
	cardIndex    int
	bootVGA      bool
}

type rankCache struct {
	meta           map[string]staticRankMeta
	connectedByDir map[string]map[string]bool
	connectedAt    time.Time
}

func (rc *rankCache) reset(statics map[string]models.GPUStatic, sysRoot string) {
	rc.meta = make(map[string]staticRankMeta, len(statics))
	rc.connectedByDir = nil
	rc.connectedAt = time.Time{}
	if len(statics) < 2 {
		return
	}
	var drmByPDev map[string]sysfsutil.DRMDevice
	drmLoaded := false
	for id, st := range statics {
		pciBDF := strings.ToLower(strings.TrimSpace(st.ID))
		cardPath := ""
		if st.CardPath.OK && st.CardPath.V != "" {
			cardPath = sysfsutil.NormalizeCardPath(st.CardPath.V)
		} else if pciBDF != "" && sysRoot != "" {
			if !drmLoaded {
				drmLoaded = true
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
			if drm, ok := drmByPDev[pciBDF]; ok {
				cardPath = sysfsutil.NormalizeCardPath(drm.CardPath)
			}
		}
		m := staticRankMeta{
			cardPath: cardPath,
			bootVGA:  sysfsutil.BootVGA(cardPath, sysRoot, pciBDF),
		}
		if cardPath != "" {
			m.drmDir = filepath.Dir(cardPath)
			m.cardName = filepath.Base(cardPath)
			if idx, ok := sysfsutil.CardIndex(cardPath); ok {
				m.hasCardIndex = true
				m.cardIndex = idx
			}
		}
		rc.meta[id] = m
	}
}

func (rc *rankCache) sortSnapshots(snaps []models.GPUSnapshot, sysRoot string, now time.Time) {
	if len(snaps) < 2 {
		return
	}
	if len(rc.meta) == 0 {
		SortSnapshots(snaps, sysRoot)
		return
	}
	if rc.connectedByDir == nil || now.Sub(rc.connectedAt) >= rankConnInterval {
		rc.connectedByDir = map[string]map[string]bool{}
		for _, m := range rc.meta {
			if m.drmDir == "" {
				continue
			}
			if _, ok := rc.connectedByDir[m.drmDir]; !ok {
				rc.connectedByDir[m.drmDir] = sysfsutil.ConnectedDRMCards(m.drmDir)
			}
		}
		rc.connectedAt = now
	}
	ranked := make([]rankedSnapshot, len(snaps))
	for i, s := range snaps {
		m, ok := rc.meta[s.Static.ID]
		if !ok {
			SortSnapshots(snaps, sysRoot)
			return
		}
		r := deviceRank{
			discrete:     isDiscrete(s),
			bootVGA:      m.bootVGA,
			hasCardIndex: m.hasCardIndex,
			cardIndex:    m.cardIndex,
			pciBDF:       strings.ToLower(strings.TrimSpace(s.Static.ID)),
		}
		if m.drmDir != "" {
			r.connectedDisplay = rc.connectedByDir[m.drmDir][m.cardName]
		}
		ranked[i] = rankedSnapshot{snap: s, rank: r}
	}
	slices.SortFunc(ranked, func(a, b rankedSnapshot) int {
		return compareRank(a.rank, b.rank)
	})
	for i := range ranked {
		snaps[i] = ranked[i].snap
	}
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
