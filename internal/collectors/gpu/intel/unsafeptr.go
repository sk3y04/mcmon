package intel

import "unsafe"

// unsafePointer returns the address of b's first byte, or nil for an empty
// slice (the kernel answers EFAULT instead of the process panicking).
func unsafePointer(b []byte) unsafe.Pointer {
	if len(b) == 0 {
		return nil
	}
	return unsafe.Pointer(&b[0])
}

func uintptrOf(b []byte) uintptr { return uintptr(unsafePointer(b)) }
