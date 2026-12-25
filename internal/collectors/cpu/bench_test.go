package cpu

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func putBench(b *testing.B, path string, data []byte) {
	b.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		b.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		b.Fatal(err)
	}
}

// BenchmarkCollect measures one steady-state 1s tick across an 8-thread CPU
// fixture with cpufreq policies, coretemp per-core sensors, and RAPL energy.
func BenchmarkCollect(b *testing.B) {
	proc := b.TempDir()
	sys := b.TempDir()

	var stat, cpuinfo []byte
	stat = append(stat, "cpu  10000 100 3000 80000 500 0 200 0 0 0\n"...)
	for i := range 8 {
		stat = fmt.Appendf(stat, "cpu%d 1250 12 375 10000 62 0 25 0 0 0\n", i)
		cpuinfo = fmt.Appendf(cpuinfo, "processor\t: %d\nmodel name\t: Intel(R) Core(TM) i7-4770 CPU @ 3.40GHz\ncpu MHz\t\t: 3400.000\nflags\t\t: vmx lm\n\n", i)
		putBench(b, filepath.Join(sys, "devices", "system", "cpu", "cpufreq", fmt.Sprintf("policy%d", i), "scaling_cur_freq"), []byte("3400000\n"))
		putBench(b, filepath.Join(sys, "devices", "system", "cpu", "cpufreq", fmt.Sprintf("policy%d", i), "scaling_governor"), []byte("schedutil\n"))
		putBench(b, filepath.Join(sys, "devices", "system", "cpu", "cpufreq", fmt.Sprintf("policy%d", i), "scaling_driver"), []byte("intel_pstate\n"))
		putBench(b, filepath.Join(sys, "devices", "system", "cpu", "cpufreq", fmt.Sprintf("policy%d", i), "base_frequency"), []byte("3400000\n"))
		putBench(b, filepath.Join(sys, "devices", "system", "cpu", fmt.Sprintf("cpu%d", i), "topology", "physical_package_id"), []byte("0\n"))
		putBench(b, filepath.Join(sys, "devices", "system", "cpu", fmt.Sprintf("cpu%d", i), "topology", "core_id"), fmt.Appendf(nil, "%d\n", i%4))
	}
	putBench(b, filepath.Join(proc, "stat"), stat)
	putBench(b, filepath.Join(proc, "cpuinfo"), cpuinfo)
	putBench(b, filepath.Join(proc, "loadavg"), []byte("0.42 0.38 0.35 1/412 5120\n"))
	putBench(b, filepath.Join(proc, "uptime"), []byte("12345.67 89012.34\n"))
	putBench(b, filepath.Join(proc, "sys", "fs", "file-nr"), []byte("4096\t0\t9223372036854775807\n"))

	// Unrelated hwmon entries plus coretemp with package + 4 core channels.
	putBench(b, filepath.Join(sys, "class", "hwmon", "hwmon0", "name"), []byte("nvme\n"))
	putBench(b, filepath.Join(sys, "class", "hwmon", "hwmon1", "name"), []byte("acpitz\n"))
	hw := filepath.Join(sys, "class", "hwmon", "hwmon2")
	putBench(b, filepath.Join(hw, "name"), []byte("coretemp\n"))
	putBench(b, filepath.Join(hw, "temp1_label"), []byte("Package id 0\n"))
	putBench(b, filepath.Join(hw, "temp1_input"), []byte("52000\n"))
	for core := range 4 {
		idx := core + 2
		putBench(b, filepath.Join(hw, fmt.Sprintf("temp%d_label", idx)), fmt.Appendf(nil, "Core %d\n", core))
		putBench(b, filepath.Join(hw, fmt.Sprintf("temp%d_input", idx)), fmt.Appendf(nil, "%d\n", 48000+core*1000))
	}

	// RAPL package domain + sub-domain.
	rapl := filepath.Join(sys, "class", "powercap", "intel-rapl:0")
	putBench(b, filepath.Join(rapl, "name"), []byte("package-0\n"))
	putBench(b, filepath.Join(rapl, "energy_uj"), []byte("1000000000\n"))
	putBench(b, filepath.Join(rapl, "max_energy_range_uj"), []byte("262143328850\n"))
	putBench(b, filepath.Join(sys, "class", "powercap", "intel-rapl:0:0", "name"), []byte("core\n"))

	c := New(Options{ProcRoot: proc, SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(ctx, t0); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := c.Collect(ctx, t0.Add(time.Duration(i+1)*time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}
