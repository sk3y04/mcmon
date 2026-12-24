// Package intel implements the Intel (xe + i915) collector. This file holds the
// device-memory ioctl layer. Structures are encoded by hand (no unsafe struct
// casts) using the UAPI layouts verified against the kernel headers
// (amd64): see spec section 1.8.
package intel

import (
	"encoding/binary"
	"errors"
	"os"
	"runtime"

	"golang.org/x/sys/unix"
)

// ioctl request numbers, _IOWR('d', 0x40+nr, size). Computed, not hard-coded.
const (
	iocWrite = 1
	iocRead  = 2
)

func iowr(typ, nr, size uintptr) uintptr {
	return (iocRead|iocWrite)<<30 | size<<16 | typ<<8 | nr
}

var (
	// struct drm_xe_device_query = 40 bytes, DRM_XE_DEVICE_QUERY = 0x00.
	ioctlXeDeviceQuery = iowr('d', 0x40+0x00, 40) // 0xC0286440
	// struct drm_i915_query = 16 bytes, DRM_I915_QUERY = 0x39.
	ioctlI915Query = iowr('d', 0x40+0x39, 16) // 0xC0106479
)

const (
	xeQueryMemRegions   = 1 // DRM_XE_DEVICE_QUERY_MEM_REGIONS
	i915QueryMemRegions = 4 // DRM_I915_QUERY_MEMORY_REGIONS
)

var native = binary.NativeEndian

// MemInfo is the device-local memory reported by the kernel.
type MemInfo struct {
	Total     uint64
	Used      uint64
	UsedKnown bool // false when the caller lacks CAP_PERFMON/CAP_SYS_ADMIN
}

// heapBuf allocates a buffer that MUST live on the heap: its address is passed
// to the kernel as an integer (embedded in another buffer), where the GC cannot
// see it as a reference. Returning the slice from a //go:noinline function
// forces escape analysis to heap-allocate it; a stack buffer could move under
// the kernel's feet. Every caller must additionally runtime.KeepAlive the
// buffer until the ioctl that consumes its address has returned.
//
//go:noinline
func heapBuf(n int) []byte { return make([]byte, n) }

func ioctl(fd, req uintptr, p []byte) error {
	_, _, e := unix.Syscall(unix.SYS_IOCTL, fd, req, uintptr(unsafePointer(p)))
	if e != 0 {
		return e
	}
	return nil
}

// QueryXe reads the xe VRAM (or only) memory region. cardPath is /dev/dri/cardN.
func QueryXe(cardPath string) (MemInfo, error) {
	f, err := os.OpenFile(cardPath, os.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return MemInfo{}, err
	}
	defer func() { _ = f.Close() }()
	fd := f.Fd()
	q := heapBuf(40)
	native.PutUint32(q[8:], xeQueryMemRegions) // query
	if err := ioctl(fd, ioctlXeDeviceQuery, q); err != nil {
		return MemInfo{}, err
	}
	runtime.KeepAlive(q)
	size := native.Uint32(q[12:]) // kernel wrote the required size
	if size < 8 {
		return MemInfo{}, errors.New("xe: empty mem_regions reply")
	}
	data := heapBuf(int(size))
	native.PutUint64(q[16:], uint64(uintptrOf(data))) // data pointer
	if err := ioctl(fd, ioctlXeDeviceQuery, q); err != nil {
		return MemInfo{}, err
	}
	// q holds data's address as an integer the GC cannot trace: keep both
	// alive until the kernel is done with them.
	runtime.KeepAlive(q)
	runtime.KeepAlive(data)
	return ParseXeRegions(data)
}

// ParseXeRegions decodes drm_xe_query_mem_regions (header 8 B, region 88 B).
func ParseXeRegions(b []byte) (MemInfo, error) {
	if len(b) < 8 {
		return MemInfo{}, errors.New("xe: short reply")
	}
	n := int(native.Uint32(b[0:]))
	var pick = -1
	for i := range n {
		off := 8 + i*88
		if off+88 > len(b) {
			return MemInfo{}, errors.New("xe: truncated regions")
		}
		class := native.Uint16(b[off:])
		if class == 1 || n == 1 { // 1 = DRM_XE_MEM_REGION_CLASS_VRAM; iGPU: only region
			pick = off
			break
		}
	}
	if pick < 0 {
		return MemInfo{}, errors.New("xe: no VRAM region")
	}
	total := native.Uint64(b[pick+8:])
	used := native.Uint64(b[pick+16:])
	return MemInfo{Total: total, Used: used, UsedKnown: used != 0}, nil
}

// QueryI915 reads the i915 device-local memory region.
func QueryI915(cardPath string) (MemInfo, error) {
	f, err := os.OpenFile(cardPath, os.O_RDWR|unix.O_CLOEXEC, 0)
	if err != nil {
		return MemInfo{}, err
	}
	defer func() { _ = f.Close() }()
	fd := f.Fd()
	item := heapBuf(24)
	native.PutUint64(item[0:], i915QueryMemRegions)
	q := heapBuf(16)
	native.PutUint32(q[0:], 1) // num_items
	native.PutUint64(q[8:], uint64(uintptrOf(item)))
	if err := ioctl(fd, ioctlI915Query, q); err != nil {
		return MemInfo{}, err
	}
	runtime.KeepAlive(q)
	runtime.KeepAlive(item)
	length := int32(native.Uint32(item[8:]))
	if length < 16 {
		return MemInfo{}, errors.New("i915: query unsupported or empty")
	}
	data := heapBuf(int(length))
	native.PutUint64(item[16:], uint64(uintptrOf(data)))
	if err := ioctl(fd, ioctlI915Query, q); err != nil {
		return MemInfo{}, err
	}
	runtime.KeepAlive(q)
	runtime.KeepAlive(item)
	runtime.KeepAlive(data)
	return ParseI915Regions(data)
}

// ParseI915Regions decodes drm_i915_query_memory_regions (header 16 B, region 88 B).
func ParseI915Regions(b []byte) (MemInfo, error) {
	if len(b) < 16 {
		return MemInfo{}, errors.New("i915: short reply")
	}
	n := int(native.Uint32(b[0:]))
	pick := -1
	for i := range n {
		off := 16 + i*88
		if off+88 > len(b) {
			return MemInfo{}, errors.New("i915: truncated regions")
		}
		class := native.Uint16(b[off:])
		if class == 1 || n == 1 { // I915_MEMORY_CLASS_DEVICE (1) or sole region on iGPU
			pick = off
			break
		}
	}
	if pick < 0 {
		return MemInfo{}, errors.New("i915: no device region")
	}
	probed := native.Uint64(b[pick+8:])
	unalloc := native.Uint64(b[pick+16:])
	m := MemInfo{Total: probed}
	if unalloc != probed { // equal means the kernel hid the value (no CAP_PERFMON)
		m.Used, m.UsedKnown = probed-unalloc, true
	}
	return m, nil
}
