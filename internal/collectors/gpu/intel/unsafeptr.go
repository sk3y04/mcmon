package intel

import "unsafe"

func unsafePointer(b []byte) unsafe.Pointer { return unsafe.Pointer(&b[0]) }
func uintptrOf(b []byte) uintptr            { return uintptr(unsafe.Pointer(&b[0])) }
