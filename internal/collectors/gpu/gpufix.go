package gpu

import "github.com/example/mcmon/internal/models"

func minF(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// FixDevice implements the device-level fix-up (spec 1.5.4). It mutates d.
// procs is the per-PID usage of THIS device only. It lives in the gpu package
// (not the aggregator) so the collector layer does not depend on the
// aggregation layer above it.
func FixDevice(d *models.GPUDynamic, procs map[uint32]models.GPUProcessUsage) {
	var sumGPU, sumEnc, sumDec float64
	var sumMem uint64
	for _, p := range procs {
		if !p.Valid {
			continue
		}
		sumGPU += p.GPUPct.Or(0)
		sumEnc += p.EncodePct.Or(0)
		sumDec += p.DecodePct.Or(0)
		sumMem += p.MemoryBytes.Or(0)
	}
	sumGPU = minF(100, sumGPU)
	switch {
	case d.UtilizationPct.OK:
		if sumGPU > d.UtilizationPct.V {
			d.UtilizationPct = models.Some(sumGPU)
			d.UtilizationSrc = "max(device,process_sum)"
		} else if d.UtilizationSrc == "" {
			d.UtilizationSrc = "device"
		}
	case len(procs) > 0:
		d.UtilizationPct = models.Some(sumGPU)
		d.UtilizationSrc = "process_sum"
	}
	if !d.EncoderPct.OK && len(procs) > 0 {
		d.EncoderPct = models.Some(minF(100, sumEnc))
	}
	if !d.DecoderPct.OK && len(procs) > 0 {
		d.DecoderPct = models.Some(minF(100, sumDec))
	}
	if !d.VRAMUsed.OK && len(procs) > 0 {
		if !d.VRAMTotal.OK || sumMem <= d.VRAMTotal.V {
			d.VRAMUsed = models.Some(sumMem)
		}
	}
}
