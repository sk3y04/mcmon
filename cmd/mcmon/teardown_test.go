package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/example/mcmon/internal/collectors"
)

// slowCollector counts in-flight samples so the test can prove the runner has
// really stopped before the device handles are closed.
type slowCollector struct {
	inflight atomic.Int32
	started  atomic.Int32
}

func (s *slowCollector) Name() string { return "slow" }

func (s *slowCollector) Collect(ctx context.Context, now time.Time) (int, error) {
	s.inflight.Add(1)
	defer s.inflight.Add(-1)
	s.started.Add(1)
	time.Sleep(40 * time.Millisecond)
	return 0, nil
}

// TestFeedGroupWaitsForRunners is the regression test for teardown racing the
// samplers: cancellation alone is not enough, the callers must be waited for.
func TestFeedGroupWaitsForRunners(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	g := &feedGroup{}
	c := &slowCollector{}
	out := make(chan collectors.Update[int], 1)
	g.start(func() { collectors.Run[int](ctx, c, 10*time.Millisecond, out) })

	deadline := time.Now().Add(2 * time.Second)
	for c.started.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("runner never started")
		}
		time.Sleep(time.Millisecond)
	}

	cancel()
	if !g.wait(2 * time.Second) {
		t.Fatal("runners did not stop within the timeout")
	}
	if n := c.inflight.Load(); n != 0 {
		t.Fatalf("%d samples still in flight after wait returned", n)
	}

	after := c.started.Load()
	time.Sleep(60 * time.Millisecond)
	if got := c.started.Load(); got != after {
		t.Fatalf("runner kept sampling after cancellation: %d -> %d", after, got)
	}
}

// TestFeedGroupWaitTimesOut covers a collector that ignores cancellation: the
// teardown must not hang forever.
func TestFeedGroupWaitTimesOut(t *testing.T) {
	g := &feedGroup{}
	release := make(chan struct{})
	g.start(func() { <-release })
	if g.wait(50 * time.Millisecond) {
		t.Fatal("wait returned true for a stuck runner")
	}
	close(release)
	if !g.wait(time.Second) {
		t.Fatal("wait did not return after the runner finished")
	}
}
