package drmfd

import "github.com/sk3y04/mcmon/internal/models"

// Usage turns a tracker Result + the raw record into the unified per-process
// shape. integrated selects the memory key for iGPUs.

func some(v float64) models.Opt[float64] { return models.Some(v) }

// MapAMD converts an amdgpu fdinfo result (nanosecond engines) into GPUProcessUsage.
func MapAMD(r Record, res Result, integrated bool) models.GPUProcessUsage {
	u := models.GPUProcessUsage{Valid: res.Valid}
	mem := r.Mem["drm-memory-vram"]
	if integrated {
		mem += r.Mem["drm-memory-gtt"]
	}
	u.MemoryBytes = models.Some(mem)
	if !res.Valid {
		return u
	}
	gfx, comp := res.Pct["gfx"], res.Pct["compute"]
	u.GPUPct = some(clamp(gfx + comp))
	u.DecodePct = some(res.Pct["dec"])
	u.EncodePct = some(res.Pct["enc"])
	if gfx > 0 {
		u.Kind |= models.KindGraphical
	}
	if comp > 0 {
		u.Kind |= models.KindCompute
	}
	return u
}

// MapI915 converts an i915 fdinfo result (nanosecond engines, shared video class) into GPUProcessUsage.
func MapI915(r Record, res Result, integrated bool) models.GPUProcessUsage {
	u := models.GPUProcessUsage{Valid: res.Valid}
	if m, ok := r.Mem["drm-total-local0"]; ok && !integrated {
		u.MemoryBytes = models.Some(m)
	} else if m, ok := r.Mem["drm-total-system0"]; ok {
		u.MemoryBytes = models.Some(m)
	}
	if !res.Valid {
		return u
	}
	render, comp, video := res.Pct["render"], res.Pct["compute"], res.Pct["video"]
	u.GPUPct = some(clamp(render + comp))
	u.EncodePct, u.DecodePct = some(video), some(video)
	if render > 0 {
		u.Kind |= models.KindGraphical
	}
	if comp > 0 {
		u.Kind |= models.KindCompute
	}
	return u
}

// MapXe converts a capacity-aware xe fdinfo result into GPUProcessUsage.
func MapXe(r Record, res Result, integrated bool) models.GPUProcessUsage {
	u := models.GPUProcessUsage{Valid: res.Valid}
	if m, ok := r.Mem["drm-total-vram0"]; ok && !integrated {
		u.MemoryBytes = models.Some(m)
	} else if m, ok := r.Mem["drm-total-system"]; ok {
		u.MemoryBytes = models.Some(m)
	}
	if !res.Valid {
		return u
	}
	rcs, ccs, vcs := res.Pct["rcs"], res.Pct["ccs"], res.Pct["vcs"]
	u.GPUPct = some(clamp(rcs + ccs))
	u.EncodePct, u.DecodePct = some(vcs), some(vcs)
	if rcs > 0 {
		u.Kind |= models.KindGraphical
	}
	if ccs > 0 {
		u.Kind |= models.KindCompute
	}
	return u
}
