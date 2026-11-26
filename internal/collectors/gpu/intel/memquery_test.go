package intel

import "testing"

func TestIoctlNumbers(t *testing.T) {
	if ioctlXeDeviceQuery != 0xC0286440 {
		t.Fatalf("xe: %#x", ioctlXeDeviceQuery)
	}
	if ioctlI915Query != 0xC0106479 {
		t.Fatalf("i915: %#x", ioctlI915Query)
	}
}

func region(b []byte, off int, class uint16, a, c uint64) {
	native.PutUint16(b[off:], class)
	native.PutUint64(b[off+8:], a)
	native.PutUint64(b[off+16:], c)
}

func TestParseXe(t *testing.T) {
	b := make([]byte, 8+2*88)
	native.PutUint32(b[0:], 2)
	region(b, 8, 0, 64<<30, 1<<30)    // SYSMEM
	region(b, 8+88, 1, 24<<30, 3<<30) // VRAM
	m, err := ParseXeRegions(b)
	if err != nil || m.Total != 24<<30 || m.Used != 3<<30 || !m.UsedKnown {
		t.Fatalf("%+v %v", m, err)
	}
	region(b, 8+88, 1, 24<<30, 0) // unprivileged: used reads 0
	m, _ = ParseXeRegions(b)
	if m.UsedKnown {
		t.Fatal("used==0 must be unknown")
	}
}

func TestParseI915(t *testing.T) {
	b := make([]byte, 16+2*88)
	native.PutUint32(b[0:], 2)
	region(b, 16, 0, 32<<30, 30<<30)  // SYSTEM
	region(b, 16+88, 1, 8<<30, 6<<30) // DEVICE
	m, err := ParseI915Regions(b)
	if err != nil || m.Total != 8<<30 || m.Used != 2<<30 || !m.UsedKnown {
		t.Fatalf("%+v %v", m, err)
	}
	region(b, 16+88, 1, 8<<30, 8<<30) // unallocated == probed => hidden
	m, _ = ParseI915Regions(b)
	if m.UsedKnown {
		t.Fatal("hidden used must be unknown")
	}
}

func TestTruncated(t *testing.T) {
	b := make([]byte, 8+10)
	native.PutUint32(b[0:], 1)
	if _, err := ParseXeRegions(b); err == nil {
		t.Fatal("want error")
	}
}
