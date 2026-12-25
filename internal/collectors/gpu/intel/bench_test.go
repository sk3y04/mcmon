package intel

import (
	"context"
	"testing"
	"time"
)

// BenchmarkSampleDevices measures one steady-state 1s Intel GPU sysfs sample.
func BenchmarkSampleDevices(b *testing.B) {
	c := NewWithOptions(Options{SysRoot: fixtureSys})
	ctx := context.Background()
	if _, err := c.Discover(ctx); err != nil {
		b.Fatal(err)
	}
	t0 := time.Unix(1000, 0)
	if _, err := c.SampleDevices(ctx, t0); err != nil {
		b.Fatal(err)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		if _, err := c.SampleDevices(ctx, t0.Add(time.Duration(i+1)*time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}
