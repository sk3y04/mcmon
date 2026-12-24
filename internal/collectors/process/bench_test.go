package process

import (
	"context"
	"os"
	"testing"
	"time"
)

// BenchmarkLiveCollect measures one live /proc sweep. It is skipped on hosts
// without /proc.
func BenchmarkLiveCollect(b *testing.B) {
	if _, err := osStat("/proc/self/stat"); err != nil {
		b.Skip("no /proc")
	}
	c := New(Options{})
	ctx := context.Background()
	if _, err := c.Collect(ctx, time.Now()); err != nil { // prime maps + previous counters
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := c.Collect(ctx, time.Now().Add(time.Duration(i)*time.Second)); err != nil {
			b.Fatal(err)
		}
	}
}
func osStat(p string) (any, error) { return os.Stat(p) }
