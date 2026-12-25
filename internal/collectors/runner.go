// Package collectors defines the generic collector contract and the runner
// that drives every domain on its own goroutine.
package collectors

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// Collector produces one immutable snapshot of type T per call. It keeps its
// own previous-sample state; Collect is never called concurrently on the same
// instance. The first call returns a snapshot with all rates at zero.
type Collector[T any] interface {
	Name() string
	Collect(ctx context.Context, now time.Time) (T, error)
}

// Update is what the runner publishes. Err is non-nil only for hard failures;
// partial data is returned in Snap together with Warnings.
type Update[T any] struct {
	Name     string
	Snap     T
	Warnings []string
	Err      error
	Seq      uint64
	At       time.Time
}

// Warner is optionally implemented by a Collector to expose non-fatal issues
// accumulated during the last Collect (EACCES, parse errors, ...).
type Warner interface{ TakeWarnings() []string }

// Cadence holds a live-updatable polling interval shared by collector runners.
// Calling Set wakes every subscribed RunWithCadence loop immediately so shorter
// intervals take effect without waiting for the previous tick to expire.
type Cadence struct {
	mu       sync.Mutex
	interval time.Duration
	changed  chan struct{}
}

// NewCadence creates a Cadence initialised to interval (defaulting to 1s if
// interval is non-positive).
func NewCadence(interval time.Duration) *Cadence {
	if interval <= 0 {
		interval = time.Second
	}
	return &Cadence{
		interval: interval,
		changed:  make(chan struct{}),
	}
}

// Interval returns the active polling interval.
func (c *Cadence) Interval() time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.interval
}

// Set updates the polling interval and notifies all subscribed runners.
// Non-positive durations are ignored.
func (c *Cadence) Set(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	if c.interval == d {
		c.mu.Unlock()
		return
	}
	c.interval = d
	close(c.changed)
	c.changed = make(chan struct{})
	c.mu.Unlock()
}

func (c *Cadence) snapshot() (interval time.Duration, changed <-chan struct{}) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.interval, c.changed
}

// Run ticks c every interval until ctx is cancelled and sends Updates on out
// WITHOUT blocking: if the consumer is slow the previous undelivered update is
// replaced (latest-wins). out MUST have capacity 1.
func Run[T any](ctx context.Context, c Collector[T], interval time.Duration, out chan Update[T]) {
	runLoop(ctx, c, interval, nil, out)
}

// RunWithCadence ticks c at cadence.Interval() until ctx is cancelled, resetting
// its ticker immediately whenever cadence.Set updates the interval. A nil
// cadence falls back to a 1s fixed interval.
func RunWithCadence[T any](ctx context.Context, c Collector[T], cadence *Cadence, out chan Update[T]) {
	if cadence == nil {
		runLoop(ctx, c, time.Second, nil, out)
		return
	}
	runLoop(ctx, c, cadence.Interval(), cadence, out)
}

func runLoop[T any](ctx context.Context, c Collector[T], interval time.Duration, cadence *Cadence, out chan Update[T]) {
	var changed <-chan struct{}
	if cadence != nil {
		interval, changed = cadence.snapshot()
	}
	t := time.NewTicker(interval)
	defer t.Stop()
	var seq uint64
	emit := func() {
		now := time.Now()
		snap, err := safeCollect(ctx, c, now)
		if ctx.Err() != nil {
			return
		}
		seq++
		u := Update[T]{Name: c.Name(), Snap: snap, Err: err, Seq: seq, At: now}
		if w, ok := c.(Warner); ok {
			u.Warnings = w.TakeWarnings()
		}
		select {
		case out <- u:
		default: // consumer behind: drop the stale update, keep the newest
			select {
			case <-out:
			default:
			}
			select {
			case out <- u:
			default:
			}
		}
	}
	emit() // immediate first sample so the UI is not empty for one interval
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			emit()
		case <-changed:
			var next time.Duration
			next, changed = cadence.snapshot()
			t.Reset(next)
		}
	}
}

// safeCollect contains a panicking collector. A monitor parses kernel data
// owned by other users' processes; one bad snapshot must degrade to an error
// on the feed, never take the whole process down.
func safeCollect[T any](ctx context.Context, c Collector[T], now time.Time) (snap T, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("collector %s panicked: %v", c.Name(), r)
		}
	}()
	return c.Collect(ctx, now)
}
