// Package collectors defines the generic collector contract and the runner
// that drives every domain on its own goroutine.
package collectors

import (
	"context"
	"fmt"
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

// Run ticks c every interval until ctx is cancelled and sends Updates on out
// WITHOUT blocking: if the consumer is slow the previous undelivered update is
// replaced (latest-wins). out MUST have capacity 1.
func Run[T any](ctx context.Context, c Collector[T], interval time.Duration, out chan Update[T]) {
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
