package collectors

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type panicCollector struct{}

func (panicCollector) Name() string { return "boom" }
func (panicCollector) Collect(context.Context, time.Time) (int, error) {
	panic("kaboom")
}

// TestRunContainsPanic pins the degradation policy: a panicking collector
// publishes an error on its feed instead of taking the whole monitor down.
func TestRunContainsPanic(t *testing.T) {
	out := make(chan Update[int], 1)
	ctx := t.Context()
	go Run(ctx, panicCollector{}, time.Hour, out)
	select {
	case u := <-out:
		if u.Err == nil || !strings.Contains(u.Err.Error(), "kaboom") {
			t.Fatalf("panic not contained as an error: %+v", u)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("runner published nothing after the panic")
	}
}

type countCollector struct {
	n atomic.Int64
}

func (*countCollector) Name() string { return "counter" }
func (c *countCollector) Collect(context.Context, time.Time) (int64, error) {
	return c.n.Add(1), nil
}

// TestRunWithCadenceLiveIntervalUpdate verifies that switching from a slow
// cadence to a fast one resets the ticker immediately without waiting for the
// old tick to expire.
func TestRunWithCadenceLiveIntervalUpdate(t *testing.T) {
	cad := NewCadence(0)
	if cad.Interval() != time.Second {
		t.Fatalf("NewCadence(0) = %v, want 1s", cad.Interval())
	}
	cad.Set(-time.Second)
	if cad.Interval() != time.Second {
		t.Fatalf("non-positive Set mutated interval to %v", cad.Interval())
	}

	cad = NewCadence(10 * time.Second)
	out := make(chan Update[int64], 1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go RunWithCadence(ctx, &countCollector{}, cad, out)

	// Immediate first sample.
	select {
	case u := <-out:
		if u.Snap != 1 {
			t.Fatalf("first snap = %d, want 1", u.Snap)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for immediate first sample")
	}

	// Switch live from 10s to 15ms; subsequent samples must arrive promptly.
	cad.Set(15 * time.Millisecond)
	if cad.Interval() != 15*time.Millisecond {
		t.Fatalf("Interval() = %v, want 15ms", cad.Interval())
	}
	got := 0
	deadline := time.After(time.Second)
	for got < 3 {
		select {
		case u := <-out:
			if u.Snap > 1 {
				got++
			}
		case <-deadline:
			t.Fatalf("received only %d samples after live cadence switch to 15ms", got)
		}
	}

	// Switch back to a slow cadence cleanly (exercises another channel rotation).
	cad.Set(5 * time.Second)
	if cad.Interval() != 5*time.Second {
		t.Fatalf("Interval() = %v, want 5s", cad.Interval())
	}
}
