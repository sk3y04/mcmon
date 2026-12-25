package tui

import (
	"testing"

	"github.com/sk3y04/mcmon/internal/models"
)

func TestNormalizeGPUName(t *testing.T) {
	cases := []struct {
		name     string
		vendorID uint16
		deviceID uint16
		raw      string
		want     string
	}{
		// Intel Haswell (4th Gen) iGPUs
		{
			name:     "Intel Haswell desktop 0x0412 mapped to HD Graphics 4600",
			vendorID: 0x8086, deviceID: 0x0412,
			raw:  "Xeon E3-1200 v3/4th Gen Core Processor Integrated Graphics Controller",
			want: "Intel HD Graphics 4600",
		},
		{
			name:     "Intel Haswell mobile 0x0416 mapped to HD Graphics 4600",
			vendorID: 0x8086, deviceID: 0x0416,
			raw:  "4th Gen Core Processor Integrated Graphics Controller",
			want: "Intel HD Graphics 4600",
		},
		{
			name:     "Intel Haswell ULT 0x0a16 mapped to HD Graphics 4400",
			vendorID: 0x8086, deviceID: 0x0a16,
			raw:  "Haswell-ULT Integrated Graphics Controller",
			want: "Intel HD Graphics 4400",
		},
		{
			name:     "Intel Haswell unmapped PCI ID falls back to 4th Gen",
			vendorID: 0x8086, deviceID: 0x04ff,
			raw:  "Xeon E3-1200 v3/4th Gen Core Processor Integrated Graphics Controller",
			want: "Intel Integrated Graphics (4th Gen)",
		},
		{
			name:     "Intel 4th Generation verbose family fallback",
			vendorID: 0x8086, deviceID: 0x0000,
			raw:  "4th Generation Core Processor Family Integrated Graphics Controller",
			want: "Intel Integrated Graphics (4th Gen)",
		},
		{
			name:     "Intel Ivy Bridge unmapped fallback strips Xeon prefix",
			vendorID: 0x8086, deviceID: 0x0000,
			raw:  "Xeon E3-1200 v2/3rd Gen Core processor Graphics Controller",
			want: "Intel Integrated Graphics (3rd Gen)",
		},
		{
			name:     "Intel Crystal Well embedded Iris Pro brand",
			vendorID: 0x8086, deviceID: 0x0000,
			raw:  "Crystal Well Integrated Iris Pro Graphics 5200",
			want: "Intel Iris Pro Graphics 5200",
		},
		{
			name:     "Intel generic Core Processor Integrated Graphics Controller",
			vendorID: 0x8086, deviceID: 0x0042,
			raw:  "Core Processor Integrated Graphics Controller",
			want: "Intel Integrated Graphics",
		},

		// Intel Skylake / Alder Lake / Raptor Lake / Meteor Lake iGPUs
		{
			name:     "Intel Skylake HD Graphics 530 without brackets",
			vendorID: 0x8086, deviceID: 0x1912,
			raw:  "HD Graphics 530",
			want: "Intel HD Graphics 530",
		},
		{
			name:     "Intel Skylake GT2 bracketed HD Graphics 520",
			vendorID: 0x8086, deviceID: 0x1916,
			raw:  "Skylake GT2 [HD Graphics 520]",
			want: "Intel HD Graphics 520",
		},
		{
			name:     "Intel Alder Lake-S GT1 UHD Graphics 770",
			vendorID: 0x8086, deviceID: 0x4680,
			raw:  "Alder Lake-S GT1 [UHD Graphics 770]",
			want: "Intel UHD Graphics 770",
		},
		{
			name:     "Intel Alder Lake-P GT2 Iris Xe Graphics",
			vendorID: 0x8086, deviceID: 0x46a6,
			raw:  "Alder Lake-P GT2 [Iris Xe Graphics]",
			want: "Intel Iris Xe Graphics",
		},
		{
			name:     "Intel Meteor Lake bracket already carries Intel prefix",
			vendorID: 0x8086, deviceID: 0x7d55,
			raw:  "Meteor Lake-P [Intel Arc Graphics]",
			want: "Intel Arc Graphics",
		},
		{
			name:     "Intel Lunar Lake bracket already carries Intel prefix",
			vendorID: 0x8086, deviceID: 0x64a0,
			raw:  "Lunar Lake [Intel Arc Graphics 130V / 140V]",
			want: "Intel Arc Graphics 130V / 140V",
		},
		{
			name:     "Intel Raptor Lake unbracketed UHD Graphics",
			vendorID: 0x8086, deviceID: 0xa781,
			raw:  "Raptor Lake-S UHD Graphics",
			want: "Intel UHD Graphics",
		},

		// Intel Arc discrete GPUs (Alchemist & Battlemage)
		{
			name:     "Intel Arc A770 Alchemist DG2",
			vendorID: 0x8086, deviceID: 0x56a0,
			raw:  "DG2 [Arc A770]",
			want: "Intel Arc A770",
		},
		{
			name:     "Intel Arc B580 Battlemage G21",
			vendorID: 0x8086, deviceID: 0xe20b,
			raw:  "Battlemage G21 [Arc B580]",
			want: "Intel Arc B580",
		},
		{
			name:     "Intel Arc Pro B60 Battlemage G21",
			vendorID: 0x8086, deviceID: 0xe211,
			raw:  "Battlemage G21 [Arc Pro B60]",
			want: "Intel Arc Pro B60",
		},
		{
			name:     "Intel Arc B580 already clean",
			vendorID: 0x8086, deviceID: 0xe20b,
			raw:  "Intel Arc B580",
			want: "Intel Arc B580",
		},
		{
			name:     "Intel Battlemage generic bracket does not duplicate Intel",
			vendorID: 0x8086, deviceID: 0xe202,
			raw:  "Battlemage G21 [Intel Graphics]",
			want: "Intel Graphics",
		},

		// AMD Vega / RDNA 2 / RDNA 3 / RDNA 4
		{
			name:     "AMD Vega 10 RX Vega 56/64",
			vendorID: 0x1002, deviceID: 0x687f,
			raw:  "Vega 10 XL/XT [Radeon RX Vega 56/64]",
			want: "AMD Radeon RX Vega 56/64",
		},
		{
			name:     "AMD Vega 20 Radeon VII",
			vendorID: 0x1002, deviceID: 0x66af,
			raw:  "Vega 20 [Radeon VII]",
			want: "AMD Radeon VII",
		},
		{
			name:     "AMD RDNA 2 Navi 24 RX 6400/6500 XT/6500M",
			vendorID: 0x1002, deviceID: 0x743f,
			raw:  "Navi 24 [Radeon RX 6400/6500 XT/6500M]",
			want: "AMD Radeon RX 6400/6500 XT/6500M",
		},
		{
			name:     "AMD RDNA 3 Navi 31 RX 7900 series",
			vendorID: 0x1002, deviceID: 0x744c,
			raw:  "Navi 31 [Radeon RX 7900 XT/7900 XTX/7900 GRE/7900M]",
			want: "AMD Radeon RX 7900 XT/7900 XTX/7900 GRE/7900M",
		},
		{
			name:     "AMD RDNA 3 Navi 32 with AMD already inside brackets",
			vendorID: 0x1002, deviceID: 0x7461,
			raw:  "Navi 32 [AMD Radeon PRO V710]",
			want: "AMD Radeon PRO V710",
		},
		{
			name:     "AMD RDNA 4 Navi 48 RX 9070 series",
			vendorID: 0x1002, deviceID: 0x7550,
			raw:  "Navi 48 [Radeon RX 9070/9070 XT/9070 GRE]",
			want: "AMD Radeon RX 9070/9070 XT/9070 GRE",
		},
		{
			name:     "AMD RDNA 4 Navi 44 RX 9060 XT",
			vendorID: 0x1002, deviceID: 0x7590,
			raw:  "Navi 44 [Radeon RX 9060 XT]",
			want: "AMD Radeon RX 9060 XT",
		},
		{
			name:     "AMD APU Granite Ridge Radeon Graphics",
			vendorID: 0x1002, deviceID: 0x13c0,
			raw:  "Granite Ridge [Radeon Graphics]",
			want: "AMD Radeon Graphics",
		},
		{
			name:     "AMD already clean name without duplication",
			vendorID: 0x1002, deviceID: 0x744c,
			raw:  "AMD Radeon RX 7900 XTX",
			want: "AMD Radeon RX 7900 XTX",
		},

		// NVIDIA Turing / Ampere / Ada / Blackwell & NVML clean names
		{
			name:     "NVIDIA Ampere GA102 RTX 3090 from pci.ids",
			vendorID: 0x10de, deviceID: 0x2204,
			raw:  "GA102 [GeForce RTX 3090]",
			want: "NVIDIA GeForce RTX 3090",
		},
		{
			name:     "NVIDIA Ada AD102 RTX 4090 from pci.ids",
			vendorID: 0x10de, deviceID: 0x2684,
			raw:  "AD102 [GeForce RTX 4090]",
			want: "NVIDIA GeForce RTX 4090",
		},
		{
			name:     "NVIDIA Blackwell GB202 RTX 5090 from pci.ids",
			vendorID: 0x10de, deviceID: 0x2b85,
			raw:  "GB202 [GeForce RTX 5090]",
			want: "NVIDIA GeForce RTX 5090",
		},
		{
			name:     "NVIDIA Workstation GA102GL RTX A6000",
			vendorID: 0x10de, deviceID: 0x2230,
			raw:  "GA102GL [RTX A6000]",
			want: "NVIDIA RTX A6000",
		},
		{
			name:     "NVIDIA NVML clean name remains intact without duplication",
			vendorID: 0x10de, deviceID: 0x2204,
			raw:  "NVIDIA GeForce RTX 3090",
			want: "NVIDIA GeForce RTX 3090",
		},
		{
			name:     "NVIDIA bracket already carrying vendor prefix",
			vendorID: 0x10de, deviceID: 0x2204,
			raw:  "GA102 [NVIDIA GeForce RTX 3090]",
			want: "NVIDIA GeForce RTX 3090",
		},

		// Fallbacks & zero vendorID inference
		{
			name:     "fallback vendor string stays intact",
			vendorID: 0x1002, deviceID: 0xffff,
			raw:  "AMD GPU ffff",
			want: "AMD GPU ffff",
		},
		{
			name:     "zero vendorID infers AMD from Radeon bracket",
			vendorID: 0, deviceID: 0,
			raw:  "Navi 24 [Radeon RX 6400/6500 XT/6500M]",
			want: "AMD Radeon RX 6400/6500 XT/6500M",
		},
		{
			name:     "zero vendorID infers Intel from Battlemage bracket",
			vendorID: 0, deviceID: 0,
			raw:  "Battlemage G21 [Arc Pro B60]",
			want: "Intel Arc Pro B60",
		},
		{
			name:     "empty input with unknown ID stays empty",
			vendorID: 0, deviceID: 0,
			raw:  "   ",
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeGPUName(tc.vendorID, tc.deviceID, tc.raw); got != tc.want {
				t.Fatalf("NormalizeGPUName(0x%04x, 0x%04x, %q) = %q, want %q",
					tc.vendorID, tc.deviceID, tc.raw, got, tc.want)
			}
		})
	}
}

func TestGPUDisplayNameFallsBackToStaticVendor(t *testing.T) {
	got := gpuDisplayName(models.GPUStatic{
		Vendor: models.VendorIntel,
		Name:   "Battlemage G21 [Arc Pro B60]",
	})
	if got != "Intel Arc Pro B60" {
		t.Fatalf("gpuDisplayName = %q, want %q", got, "Intel Arc Pro B60")
	}
}
