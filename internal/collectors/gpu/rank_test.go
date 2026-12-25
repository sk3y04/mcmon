package gpu_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/amd"
	"github.com/sk3y04/mcmon/internal/collectors/gpu/intel"
	"github.com/sk3y04/mcmon/internal/models"
)

func putFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

type mockDRMCard struct {
	id         string
	cardName   string
	vendor     models.Vendor
	driver     string
	integrated bool
	bootVGA    *int
	pciBootVGA *int
	connectors map[string]string
	vramTotal  uint64
	gttTotal   uint64
	omitCard   bool
}

func buildRankFixture(t *testing.T, cards []mockDRMCard) (string, []models.GPUSnapshot) {
	t.Helper()
	sysRoot := t.TempDir()
	snaps := make([]models.GPUSnapshot, 0, len(cards))
	for _, c := range cards {
		var cardPath models.Opt[string]
		if c.cardName != "" {
			cp := filepath.Join(sysRoot, "class", "drm", c.cardName)
			putFile(t, filepath.Join(cp, "device", "uevent"), "PCI_SLOT_NAME="+c.id+"\n")
			if c.bootVGA != nil {
				putFile(t, filepath.Join(cp, "device", "boot_vga"), strconv.Itoa(*c.bootVGA)+"\n")
			}
			for conn, status := range c.connectors {
				putFile(t, filepath.Join(sysRoot, "class", "drm", c.cardName+"-"+conn, "status"), status+"\n")
			}
			if !c.omitCard {
				cardPath = models.Some(cp)
			}
		}
		if c.pciBootVGA != nil {
			putFile(t, filepath.Join(sysRoot, "bus", "pci", "devices", c.id, "boot_vga"), strconv.Itoa(*c.pciBootVGA)+"\n")
		}
		dyn := models.GPUDynamic{ID: c.id}
		if c.vramTotal > 0 {
			dyn.VRAMTotal = models.Some(c.vramTotal)
		}
		if c.gttTotal > 0 {
			dyn.GTTTotal = models.Some(c.gttTotal)
		}
		snaps = append(snaps, models.GPUSnapshot{
			Static: models.GPUStatic{
				ID:         c.id,
				Vendor:     c.vendor,
				Driver:     c.driver,
				Integrated: c.integrated,
				CardPath:   cardPath,
			},
			Dynamic: dyn,
		})
	}
	return sysRoot, snaps
}

func TestSortSnapshots(t *testing.T) {
	cases := []struct {
		name  string
		cards []mockDRMCard
		want  []string
	}{
		{
			name: "single iGPU",
			cards: []mockDRMCard{
				{
					id: "0000:00:02.0", cardName: "card0", vendor: models.VendorIntel, driver: "i915",
					integrated: true, bootVGA: new(1),
					connectors: map[string]string{"eDP-1": "connected"},
				},
			},
			want: []string{"0000:00:02.0"},
		},
		{
			name: "single dGPU",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", cardName: "card0", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA: new(1),
					connectors: map[string]string{
						"DP-1": "connected",
					},
				},
			},
			want: []string{"0000:01:00.0"},
		},
		{
			name: "idle iGPU with boot_vga and active dGPU",
			cards: []mockDRMCard{
				{
					id: "0000:00:02.0", cardName: "card0", vendor: models.VendorIntel, driver: "xe",
					integrated: true, bootVGA: new(1),
					connectors: map[string]string{"HDMI-A-1": "disconnected"},
				},
				{
					id: "0000:01:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA: new(0),
					connectors: map[string]string{
						"DP-1": "disconnected",
						"DP-2": "connected",
					},
				},
			},
			want: []string{"0000:01:00.0", "0000:00:02.0"},
		},
		{
			name: "idle iGPU and active dGPU with boot_vga on dGPU",
			cards: []mockDRMCard{
				{
					id: "0000:00:02.0", cardName: "card0", vendor: models.VendorIntel, driver: "i915",
					integrated: true, bootVGA: new(0),
					connectors: map[string]string{"HDMI-A-1": "disconnected"},
				},
				{
					id: "0000:03:00.0", cardName: "card1", vendor: models.VendorAMD, driver: "amdgpu",
					bootVGA: new(1),
					connectors: map[string]string{
						"DP-1": "connected",
					},
				},
			},
			want: []string{"0000:03:00.0", "0000:00:02.0"},
		},
		{
			name: "idle iGPU with boot_vga and headless dGPU prefers discrete",
			cards: []mockDRMCard{
				{
					id: "0000:00:02.0", cardName: "card0", vendor: models.VendorIntel, driver: "xe",
					integrated: true, bootVGA: new(1),
					connectors: map[string]string{"HDMI-A-1": "disconnected"},
				},
				{
					id: "0000:01:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA: new(0),
					connectors: map[string]string{
						"DP-1": "disconnected",
					},
				},
			},
			want: []string{"0000:01:00.0", "0000:00:02.0"},
		},
		{
			name: "both iGPU and dGPU connected prefers discrete even with boot_vga on iGPU",
			cards: []mockDRMCard{
				{
					id: "0000:00:02.0", cardName: "card0", vendor: models.VendorIntel, driver: "i915",
					integrated: true, bootVGA: new(1),
					connectors: map[string]string{"eDP-1": "connected"},
				},
				{
					id: "0000:01:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA:    new(0),
					connectors: map[string]string{"DP-1": "connected"},
				},
			},
			want: []string{"0000:01:00.0", "0000:00:02.0"},
		},
		{
			name: "active display iGPU beats headless offload dGPU",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA: new(0),
					connectors: map[string]string{
						"DP-1": "disconnected",
					},
				},
				{
					id: "0000:00:02.0", cardName: "card0", vendor: models.VendorIntel, driver: "i915",
					integrated: true, bootVGA: new(1),
					connectors: map[string]string{"eDP-1": "connected"},
				},
			},
			want: []string{"0000:00:02.0", "0000:01:00.0"},
		},
		{
			name: "multi-dGPU active display card beats lower PCI headless cards",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", cardName: "card0", vendor: models.VendorIntel, driver: "xe",
					bootVGA: new(1),
					connectors: map[string]string{
						"DP-1": "disconnected",
					},
				},
				{
					id: "0000:63:00.0", cardName: "card2", vendor: models.VendorIntel, driver: "xe",
					bootVGA: new(0),
					connectors: map[string]string{
						"DP-1": "disconnected",
					},
				},
				{
					id: "0000:43:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA: new(0),
					connectors: map[string]string{
						"DP-1": "connected",
					},
				},
			},
			want: []string{"0000:43:00.0", "0000:01:00.0", "0000:63:00.0"},
		},
		{
			name: "multi-dGPU headless uses boot_vga then PCI BDF tie-breaker",
			cards: []mockDRMCard{
				{
					id: "0000:63:00.0", cardName: "card0", vendor: models.VendorIntel, driver: "xe",
					bootVGA: new(0),
				},
				{
					id: "0000:43:00.0", cardName: "card2", vendor: models.VendorIntel, driver: "xe",
					bootVGA: new(1),
				},
				{
					id: "0000:01:00.0", cardName: "card1", vendor: models.VendorAMD, driver: "amdgpu",
					bootVGA: new(0),
				},
			},
			want: []string{"0000:43:00.0", "0000:01:00.0", "0000:63:00.0"},
		},
		{
			name: "multi-dGPU both connected prefers boot_vga",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", cardName: "card0", vendor: models.VendorAMD, driver: "amdgpu",
					bootVGA: new(0),
					connectors: map[string]string{
						"DP-1": "connected",
					},
				},
				{
					id: "0000:0a:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					bootVGA: new(1),
					connectors: map[string]string{
						"DP-1": "connected",
					},
				},
			},
			want: []string{"0000:0a:00.0", "0000:01:00.0"},
		},
		{
			name: "dynamic VRAM and GTT signal classifies APU as integrated",
			cards: []mockDRMCard{
				{
					id: "0000:04:00.0", cardName: "card0", vendor: models.VendorAMD, driver: "amdgpu",
					bootVGA: new(1), vramTotal: 512 << 20, gttTotal: 16 << 30,
				},
				{
					id: "0000:0a:00.0", cardName: "card1", vendor: models.VendorAMD, driver: "amdgpu",
					bootVGA: new(0), vramTotal: 16 << 30, gttTotal: 32 << 30,
				},
			},
			want: []string{"0000:0a:00.0", "0000:04:00.0"},
		},
		{
			name: "PCI boot_vga fallback works without DRM card path",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", vendor: models.VendorNVIDIA, driver: "nvidia",
					pciBootVGA: new(0),
				},
				{
					id: "0000:43:00.0", vendor: models.VendorNVIDIA, driver: "nvidia",
					pciBootVGA: new(1),
				},
			},
			want: []string{"0000:43:00.0", "0000:01:00.0"},
		},
		{
			name: "sysRoot DRM lookup matches snapshot missing CardPath",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", cardName: "card0", vendor: models.VendorIntel, driver: "xe",
					connectors: map[string]string{"DP-1": "disconnected"},
				},
				{
					id: "0000:43:00.0", cardName: "card1", vendor: models.VendorNVIDIA, driver: "nvidia",
					omitCard:   true,
					connectors: map[string]string{"DP-1": "connected"},
				},
			},
			want: []string{"0000:43:00.0", "0000:01:00.0"},
		},
		{
			name: "connector matching does not confuse card1 with card10",
			cards: []mockDRMCard{
				{
					id: "0000:01:00.0", cardName: "card1", vendor: models.VendorAMD, driver: "amdgpu",
					connectors: map[string]string{"DP-1": "disconnected"},
				},
				{
					id: "0000:0a:00.0", cardName: "card10", vendor: models.VendorAMD, driver: "amdgpu",
					connectors: map[string]string{"DP-1": "connected"},
				},
			},
			want: []string{"0000:0a:00.0", "0000:01:00.0"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sysRoot, snaps := buildRankFixture(t, tc.cards)
			gpu.SortSnapshots(snaps, sysRoot)
			got := ids(snaps)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("order = %v, want %v", got, tc.want)
			}

			rev := slices.Clone(tc.cards)
			slices.Reverse(rev)
			sysRootRev, snapsRev := buildRankFixture(t, rev)
			gpu.SortSnapshots(snapsRev, sysRootRev)
			if gotRev := ids(snapsRev); !slices.Equal(gotRev, tc.want) {
				t.Fatalf("reversed input order = %v, want %v", gotRev, tc.want)
			}
		})
	}
}

func TestRegistryRanksActiveDiscreteBeforeIdleIntegrated(t *testing.T) {
	setupDriver := func(sysRoot, card, drv string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(sysRoot, "bus", "pci", "drivers", drv), 0o755); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(sysRoot, "class", "drm", card, "device", "driver")
		if err := os.Symlink("../../../../bus/pci/drivers/"+drv, link); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("Intel iGPU boot_vga=1 idle + AMD dGPU active", func(t *testing.T) {
		sysRoot := t.TempDir()
		// card0: idle Intel iGPU at 0000:00:02.0 with boot_vga=1.
		c0 := filepath.Join(sysRoot, "class", "drm", "card0", "device")
		putFile(t, filepath.Join(c0, "uevent"), "PCI_SLOT_NAME=0000:00:02.0\nPCI_ID=8086:A780\n")
		putFile(t, filepath.Join(c0, "vendor"), "0x8086\n")
		putFile(t, filepath.Join(c0, "device"), "0xa780\n")
		putFile(t, filepath.Join(c0, "enable"), "1\n")
		putFile(t, filepath.Join(c0, "boot_vga"), "1\n")
		putFile(t, filepath.Join(sysRoot, "class", "drm", "card0-HDMI-A-1", "status"), "disconnected\n")
		setupDriver(sysRoot, "card0", "i915")

		// card1: active AMD dGPU at 0000:0a:00.0 with connected DisplayPort output.
		c1 := filepath.Join(sysRoot, "class", "drm", "card1", "device")
		putFile(t, filepath.Join(c1, "uevent"), "PCI_SLOT_NAME=0000:0a:00.0\nPCI_ID=1002:744C\n")
		putFile(t, filepath.Join(c1, "vendor"), "0x1002\n")
		putFile(t, filepath.Join(c1, "device"), "0x744c\n")
		putFile(t, filepath.Join(c1, "boot_vga"), "0\n")
		putFile(t, filepath.Join(c1, "mem_info_vram_total"), strconv.FormatUint(24<<30, 10)+"\n")
		putFile(t, filepath.Join(c1, "mem_info_gtt_total"), strconv.FormatUint(32<<30, 10)+"\n")
		putFile(t, filepath.Join(c1, "pp_dpm_mclk"), "0: 1000Mhz *\n")
		putFile(t, filepath.Join(sysRoot, "class", "drm", "card1-DP-1", "status"), "connected\n")
		setupDriver(sysRoot, "card1", "amdgpu")

		r := gpu.NewRegistry(nil,
			amd.NewWithOptions(amd.Options{SysRoot: sysRoot}),
			intel.NewWithOptions(intel.Options{SysRoot: sysRoot}),
		)
		r.SetSysRoot(sysRoot)
		r.Discover(context.Background())
		snaps := r.Sample(context.Background(), time.Unix(1000, 0))
		if got := ids(snaps); !slices.Equal(got, []string{"0000:0a:00.0", "0000:00:02.0"}) {
			t.Fatalf("order = %v, want AMD dGPU first then Intel iGPU", got)
		}
		if snaps[0].Static.Integrated || !snaps[1].Static.Integrated {
			t.Fatalf("integrated flags = [%v %v], want [false true]", snaps[0].Static.Integrated, snaps[1].Static.Integrated)
		}
	})

	t.Run("AMD APU idle + Intel Arc dGPU active", func(t *testing.T) {
		sysRoot := t.TempDir()
		// card0: idle AMD APU (512 MiB VRAM, 16 GiB GTT) with boot_vga=1.
		c0 := filepath.Join(sysRoot, "class", "drm", "card0", "device")
		putFile(t, filepath.Join(c0, "uevent"), "PCI_SLOT_NAME=0000:0e:00.0\nPCI_ID=1002:164E\n")
		putFile(t, filepath.Join(c0, "vendor"), "0x1002\n")
		putFile(t, filepath.Join(c0, "device"), "0x164e\n")
		putFile(t, filepath.Join(c0, "boot_vga"), "1\n")
		putFile(t, filepath.Join(c0, "mem_info_vram_total"), strconv.FormatUint(512<<20, 10)+"\n")
		putFile(t, filepath.Join(c0, "mem_info_gtt_total"), strconv.FormatUint(16<<30, 10)+"\n")
		putFile(t, filepath.Join(sysRoot, "class", "drm", "card0-HDMI-A-1", "status"), "disconnected\n")
		setupDriver(sysRoot, "card0", "amdgpu")

		// card1: active Intel Arc dGPU at 0000:43:00.0.
		c1 := filepath.Join(sysRoot, "class", "drm", "card1", "device")
		putFile(t, filepath.Join(c1, "uevent"), "PCI_SLOT_NAME=0000:43:00.0\nPCI_ID=8086:E211\n")
		putFile(t, filepath.Join(c1, "vendor"), "0x8086\n")
		putFile(t, filepath.Join(c1, "device"), "0xe211\n")
		putFile(t, filepath.Join(c1, "enable"), "1\n")
		putFile(t, filepath.Join(c1, "boot_vga"), "0\n")
		putFile(t, filepath.Join(sysRoot, "class", "drm", "card1-DP-1", "status"), "connected\n")
		setupDriver(sysRoot, "card1", "xe")

		r := gpu.NewRegistry(nil,
			amd.NewWithOptions(amd.Options{SysRoot: sysRoot}),
			intel.NewWithOptions(intel.Options{SysRoot: sysRoot}),
		)
		r.SetSysRoot(sysRoot)
		r.Discover(context.Background())
		snaps := r.Sample(context.Background(), time.Unix(1000, 0))
		if got := ids(snaps); !slices.Equal(got, []string{"0000:43:00.0", "0000:0e:00.0"}) {
			t.Fatalf("order = %v, want Arc dGPU first then AMD APU", got)
		}
		if snaps[0].Static.Integrated || !snaps[1].Static.Integrated {
			t.Fatalf("integrated flags = [%v %v], want [false true]", snaps[0].Static.Integrated, snaps[1].Static.Integrated)
		}
	})
}
