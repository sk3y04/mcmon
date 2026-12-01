package collectors

import (
	"context"
	"strings"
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
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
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
