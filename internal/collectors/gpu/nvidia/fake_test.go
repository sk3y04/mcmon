package nvidia

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/collectors/gpu"
	"github.com/sk3y04/mcmon/internal/models"
)

// fakeDevice implements the device interface with configured return values.
type fakeDevice struct {
	info      deviceInfo
	infoRet   ret
	utilG     uint32
	utilRet   ret
	mem       [3]uint64
	memRet    ret
	enc, dec  uint32
	encdecRet ret
	temp      uint32
	tempRet   ret
	draw      uint32
	limit     uint32
	powerRet  ret
	fan       uint32
	fanRet    ret
	clocks    map[clockKind]uint32
	clockRet  map[clockKind]ret
	pcie      [4]int
	pcieRet   ret
	thr       [2]uint32
	thrRet    ret
	mig       bool
	migRet    ret
	graphics  []procInfo
	compute   []procInfo
	mps       []procInfo
	procsRet  ret
	samples   []utilSample
	sampleRet ret
	// lastSeenArgs records every argument passed to ProcUtil.
	lastSeenArgs []uint64
}

func (d *fakeDevice) Info() (deviceInfo, ret) { return d.info, d.infoRet }
func (d *fakeDevice) Utilization() (gpuPct, memPct uint32, r ret) {
	return d.utilG, 0, d.utilRet
}
func (d *fakeDevice) Memory() (total, used, free uint64, r ret) {
	return d.mem[0], d.mem[1], d.mem[2], d.memRet
}
func (d *fakeDevice) EncoderDecoder() (enc, dec uint32, r ret) { return d.enc, d.dec, d.encdecRet }
func (d *fakeDevice) Temperature() (uint32, ret)               { return d.temp, d.tempRet }
func (d *fakeDevice) Power() (draw, limit uint32, r ret)       { return d.draw, d.limit, d.powerRet }
func (d *fakeDevice) Fan() (uint32, ret)                       { return d.fan, d.fanRet }
func (d *fakeDevice) Clock(k clockKind) (uint32, ret) {
	return d.clocks[k], d.clockRet[k]
}
func (d *fakeDevice) PCIe() (gen, width, maxGen, maxWidth int, r ret) {
	return d.pcie[0], d.pcie[1], d.pcie[2], d.pcie[3], d.pcieRet
}
func (d *fakeDevice) PCIeThroughput() (rx, tx uint32, r ret) { return d.thr[0], d.thr[1], d.thrRet }
func (d *fakeDevice) MigEnabled() (bool, ret)                { return d.mig, d.migRet }
func (d *fakeDevice) GraphicsProcs() ([]procInfo, ret)       { return d.graphics, d.procsRet }
func (d *fakeDevice) ComputeProcs() ([]procInfo, ret)        { return d.compute, d.procsRet }
func (d *fakeDevice) MPSProcs() ([]procInfo, ret)            { return d.mps, d.procsRet }
func (d *fakeDevice) ProcUtil(lastSeen uint64) ([]utilSample, ret) {
	d.lastSeenArgs = append(d.lastSeenArgs, lastSeen)
	return d.samples, d.sampleRet
}

type fakeAPI struct {
	initRet ret
	count   int
	devs    []*fakeDevice
}

func (a *fakeAPI) Init() ret                  { return a.initRet }
func (a *fakeAPI) Shutdown() ret              { return retOK }
func (a *fakeAPI) DeviceCount() (int, ret)    { return a.count, retOK }
func (a *fakeAPI) Device(i int) (device, ret) { return a.devs[i], retOK }

func okDevice() *fakeDevice {
	return &fakeDevice{
		info:   deviceInfo{BusID: "00000000:03:00.0", DeviceID: 0x22040000, Name: "NVIDIA GeForce RTX 4090"},
		mem:    [3]uint64{24 << 30, 1 << 30, 23 << 30},
		memRet: retOK,
		temp:   61, tempRet: retOK,
		draw: 120000, limit: 350000, powerRet: retOK,
		fan: 45, fanRet: retOK,
		clocks:   map[clockKind]uint32{clockGraphics: 2500, clockMaxGraphics: 2610, clockMem: 10501, clockMaxMem: 10501},
		clockRet: map[clockKind]ret{},
		pcie:     [4]int{4, 16, 4, 16}, pcieRet: retOK,
		thr: [2]uint32{120, 80}, thrRet: retOK,
		enc: 3, dec: 7, encdecRet: retOK,
		migRet: retOK, procsRet: retOK, sampleRet: retOK,
		utilG: 42, utilRet: retOK,
	}
}

func newFake(devs ...*fakeDevice) *fakeAPI {
	return &fakeAPI{count: len(devs), devs: devs}
}

func TestInitFailuresAreAbsent(t *testing.T) {
	for _, code := range []ret{1, 3, 6} { // LIBRARY_NOT_FOUND, DRIVER_NOT_LOADED, ...
		c := newWith(&fakeAPI{initRet: code}, Options{})
		if _, err := c.Discover(context.Background()); err == nil {
			t.Fatalf("init ret %d must report the vendor absent", int(code))
		}
		r := gpu.NewRegistry(nil, c)
		r.Discover(context.Background())
		if len(r.Warnings) != 0 {
			t.Fatalf("init ret %d must not warn: %v", int(code), r.Warnings)
		}
	}
}

func TestDiscoverStatic(t *testing.T) {
	c := newWith(newFake(okDevice()), Options{})
	devs, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	st := devs[0]
	if st.ID != "0000:03:00.0" || st.Vendor != models.VendorNVIDIA || st.Driver != "nvidia" {
		t.Fatalf("static = %+v", st)
	}
	if st.VendorID != 0x10de || st.DeviceID != 0x2204 {
		t.Errorf("ids = %04x:%04x", st.VendorID, st.DeviceID)
	}
	if st.MaxPCIeGen.V != 4 || st.MaxPCIeLanes.V != 16 {
		t.Errorf("max pcie = %+v", st)
	}
	if st.EncodeDecodeShared {
		t.Error("NVIDIA never shares encode/decode engines here")
	}
}

func TestSampleDevices(t *testing.T) {
	c := newWith(newFake(okDevice()), Options{})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	dyn, err := c.SampleDevices(context.Background(), time.Unix(1000, 0))
	if err != nil {
		t.Fatal(err)
	}
	d := dyn[0]
	if d.UtilizationPct.V != 42 || d.UtilizationSrc != "device" {
		t.Errorf("util = %+v", d)
	}
	if d.VRAMTotal.V != 24<<30 || d.VRAMUsed.V != 1<<30 {
		t.Errorf("mem = %v/%v", d.VRAMUsed, d.VRAMTotal)
	}
	if d.TempC.V != 61 || d.PowerW.V != 120 || d.MaxPowerW.V != 350 || d.FanPct.V != 45 {
		t.Errorf("thermals = %+v", d)
	}
	if d.ClockMHz.V != 2500 || d.MaxClockMHz.V != 2610 || d.MemClockMHz.V != 10501 {
		t.Errorf("clocks = %+v", d)
	}
	if d.PCIeGen.V != 4 || d.PCIeLanes.V != 16 || d.PCIeRxKiBs.V != 120 || d.PCIeTxKiBs.V != 80 {
		t.Errorf("pcie = %+v", d)
	}
	if d.EncoderPct.V != 3 || d.DecoderPct.V != 7 {
		t.Errorf("enc/dec = %+v", d)
	}
}

func TestKindMapping(t *testing.T) {
	dev := okDevice()
	dev.graphics = []procInfo{{PID: 10, Memory: 1 << 20}, {PID: 12, Memory: 3 << 20}}
	dev.compute = []procInfo{{PID: 11, Memory: 2 << 20}, {PID: 12, Memory: 3 << 20}}
	dev.mps = []procInfo{{PID: 13, Memory: 4 << 20}, {PID: 12, Memory: 3 << 20}}
	c := newWith(newFake(dev), Options{})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	procs, err := c.SampleProcesses(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	m := procs["0000:03:00.0"]
	if m[10].Kind != models.KindGraphical {
		t.Errorf("graphics pid kind = %v", m[10].Kind)
	}
	if m[11].Kind != models.KindCompute || m[13].Kind != models.KindCompute {
		t.Errorf("compute/mps pid kinds = %v %v", m[11].Kind, m[13].Kind)
	}
	if m[12].Kind != models.KindGraphicalCompute {
		t.Errorf("graphics+compute pid kind = %v", m[12].Kind)
	}
	if !m[10].Valid || !m[12].Valid {
		t.Error("pids from the process lists are valid even without a utilisation sample")
	}
}

func TestUnavailableMemory(t *testing.T) {
	dev := okDevice()
	dev.graphics = []procInfo{{PID: 10, Memory: unavailable}}
	c := newWith(newFake(dev), Options{})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	procs, _ := c.SampleProcesses(context.Background(), time.Unix(0, 0))
	if procs["0000:03:00.0"][10].MemoryBytes.OK {
		t.Fatal("NVML_VALUE_NOT_AVAILABLE must yield a null memory field")
	}
}

func TestUtilSampleValidation(t *testing.T) {
	dev := okDevice()
	dev.graphics = []procInfo{{PID: 10, Memory: 1}, {PID: 11, Memory: 1}}
	dev.samples = []utilSample{
		{PID: 10, TimeStamp: 100, SM: 55, Enc: 5, Dec: 6}, // accepted
		{PID: 10, TimeStamp: 100, SM: 90},                 // duplicate timestamp: rejected
		{PID: 11, TimeStamp: 100, SM: 101},                // invalid percentage: rejected
		{PID: 99, TimeStamp: 100, SM: 40},                 // unknown pid: rejected
		{PID: 11, TimeStamp: 200, SM: 20, Enc: 1, Dec: 2}, // accepted
	}
	c := newWith(newFake(dev), Options{})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	procs, _ := c.SampleProcesses(context.Background(), time.Unix(0, 0))
	m := procs["0000:03:00.0"]
	if m[10].GPUPct.V != 55 || m[10].EncodePct.V != 5 || m[10].DecodePct.V != 6 {
		t.Errorf("pid 10 = %+v", m[10])
	}
	if m[11].GPUPct.V != 20 {
		t.Errorf("pid 11 = %+v", m[11])
	}
	if len(dev.lastSeenArgs) != 1 || dev.lastSeenArgs[0] != 0 {
		t.Errorf("first lastSeen arg = %v", dev.lastSeenArgs)
	}
}

func TestLastSeenAdvances(t *testing.T) {
	dev := okDevice()
	dev.graphics = []procInfo{{PID: 10, Memory: 1}}
	dev.samples = []utilSample{{PID: 10, TimeStamp: 500, SM: 10}}
	c := newWith(newFake(dev), Options{})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.SampleProcesses(ctx, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	dev.samples = []utilSample{{PID: 10, TimeStamp: 700, SM: 20}}
	if _, err := c.SampleProcesses(ctx, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	if len(dev.lastSeenArgs) != 2 {
		t.Fatalf("calls = %d", len(dev.lastSeenArgs))
	}
	if dev.lastSeenArgs[1] != 500 {
		t.Fatalf("second call lastSeen = %d, want 500", dev.lastSeenArgs[1])
	}
}

func TestMIGSkipsUtilisation(t *testing.T) {
	dev := okDevice()
	dev.mig = true
	dev.graphics = []procInfo{{PID: 10, Memory: 1 << 20}}
	dev.samples = []utilSample{{PID: 10, TimeStamp: 100, SM: 80}}
	c := newWith(newFake(dev), Options{})
	if _, err := c.Discover(context.Background()); err != nil {
		t.Fatal(err)
	}
	procs, _ := c.SampleProcesses(context.Background(), time.Unix(0, 0))
	u := procs["0000:03:00.0"][10]
	if u.GPUPct.OK {
		t.Errorf("MIG mode must skip GetProcessUtilization: %+v", u)
	}
	if !u.MemoryBytes.OK || u.MemoryBytes.V != 1<<20 {
		t.Errorf("memory must still be reported: %+v", u)
	}
}

func TestBusIDNormalisation(t *testing.T) {
	cases := map[string]string{
		"00000000:03:00.0": "0000:03:00.0",
		"00000001:81:00.0": "0001:81:00.0",
		"0000:03:00.0":     "0000:03:00.0",
		"0000:0A:00.0":     "0000:0a:00.0",
	}
	for in, want := range cases {
		if got := normPCI(in); got != want {
			t.Errorf("normPCI(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestUMAFallback(t *testing.T) {
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "meminfo"),
		[]byte("MemTotal: 16000000 kB\nMemAvailable: 9000000 kB\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dev := okDevice()
	dev.memRet = 3 // ERROR_NOT_SUPPORTED
	dev.graphics = []procInfo{{PID: 10, Memory: 1 << 30}, {PID: 11, Memory: 2 << 30}}
	c := newWith(newFake(dev), Options{ProcRoot: proc})
	ctx := context.Background()
	if _, err := c.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	// First tick: process memory sums are unknown, so vram_used starts at 0.
	dyn, _ := c.SampleDevices(ctx, time.Unix(0, 0))
	if dyn[0].VRAMTotal.V != 16000000*1024 {
		t.Fatalf("UMA total = %v", dyn[0].VRAMTotal)
	}
	if _, err := c.SampleProcesses(ctx, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	dyn, _ = c.SampleDevices(ctx, time.Unix(1, 0))
	if dyn[0].VRAMUsed.V != 3<<30 {
		t.Fatalf("UMA used = %v", dyn[0].VRAMUsed)
	}
}

func TestContainerWarning(t *testing.T) {
	proc := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proc, "self"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proc, "self", "cgroup"),
		[]byte("0::/docker/abc123\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := newWith(newFake(okDevice()), Options{ProcRoot: proc})
	ctx := context.Background()
	if _, err := c.Discover(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SampleProcesses(ctx, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SampleProcesses(ctx, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	w := c.TakeWarnings()
	found := 0
	for _, m := range w {
		if m == "nvidia: nvml pids may not match host pids (container detected)" {
			found++
		}
	}
	if found != 1 {
		t.Fatalf("container warning count = %d (%v)", found, w)
	}
}

func TestNilAPIReportsAbsent(t *testing.T) {
	c := newWith(nil, Options{})
	if _, err := c.Discover(context.Background()); err == nil {
		t.Fatal("a nil NVML api must report the vendor absent")
	}
	procs, err := c.SampleProcesses(context.Background(), time.Unix(0, 0))
	if err != nil || len(procs) != 0 {
		t.Fatalf("procs = %v, err = %v", procs, err)
	}
}

func TestDiscoverMatchesDRMCard(t *testing.T) {
	sys := t.TempDir()
	cardDir := filepath.Join(sys, "class", "drm", "card1")
	if err := os.MkdirAll(filepath.Join(cardDir, "device", "drm", "renderD129"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cardDir, "device", "uevent"),
		[]byte("PCI_SLOT_NAME=0000:03:00.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	c := newWith(newFake(okDevice()), Options{SysRoot: sys})
	devs, err := c.Discover(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 {
		t.Fatalf("devices = %d", len(devs))
	}
	if devs[0].CardPath.Or("") != cardDir {
		t.Errorf("CardPath = %+v, want %q", devs[0].CardPath, cardDir)
	}
	if devs[0].RenderNode.Or("") != "/dev/dri/renderD129" {
		t.Errorf("RenderNode = %+v, want /dev/dri/renderD129", devs[0].RenderNode)
	}
}
