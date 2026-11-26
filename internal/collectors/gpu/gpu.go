// Package gpu defines the vendor-adapter contract and the registry that runs
// every present vendor in parallel.
package gpu

import (
	"context"
	"errors"
	"time"

	"github.com/example/mcmon/internal/collectors/gpu/drmfd"
	"github.com/example/mcmon/internal/models"
)

// ErrVendorAbsent is returned by Discover when the vendor stack is not present
// (no NVML library, no amdgpu/xe/i915 device). The registry treats it as
// "vendor not available", NOT as a failure.
var ErrVendorAbsent = errors.New("gpu vendor absent")

// GPUCollector is implemented once per vendor: nvidia, amd, intel.
// Implementations own their file descriptors / library handles.
// All methods MUST honour ctx cancellation and MUST NOT panic when a sysfs file
// is missing: absent data is models.None().
type GPUCollector interface {
	// Vendor identifies the implementation.
	Vendor() models.Vendor
	// Discover enumerates devices owned by this vendor. Called once at start and
	// again on SIGHUP / hot-plug. Return ErrVendorAbsent when nothing is present.
	Discover(ctx context.Context) ([]models.GPUStatic, error)
	// SampleDevices returns one dynamic sample per discovered device. now is the
	// monotonic timestamp taken by the registry before any collector runs.
	SampleDevices(ctx context.Context, now time.Time) ([]models.GPUDynamic, error)
	// Close releases handles (NVML shutdown, ioctl fds).
	Close() error
}

// ProcessSampler is implemented by collectors that have their OWN per-process
// source (NVIDIA via NVML). The returned map is keyed by device ID, then PID.
type ProcessSampler interface {
	SampleProcesses(ctx context.Context, now time.Time) (map[string]map[uint32]models.GPUProcessUsage, error)
}

// DRMBackend is implemented by DRM-based collectors (amd, intel). The
// registry owns ONE shared fdinfo sweep per cycle and hands each record to the
// backend whose Drivers() contains rec.Driver.
type DRMBackend interface {
	// Drivers returns the fdinfo drm-driver values handled, e.g. {"amdgpu"} or {"xe","i915"}.
	Drivers() []string
	// DeviceByPDev resolves a drm-pdev value to a device ID and its integrated flag.
	DeviceByPDev(pdev string) (id string, integrated bool, ok bool)
	// Map converts a tracker result into the unified per-process shape.
	Map(rec drmfd.Record, res drmfd.Result, integrated bool) models.GPUProcessUsage
}
