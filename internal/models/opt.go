// Package models holds the snapshot types shared by collectors, the
// aggregator, the JSON dumper and the TUI. No package under internal/models
// may import any other internal package.
//
// Snapshots are published read-only with ONE documented exception:
// Process.Usage.GPUPct and GPUMemBytes are OWNED by aggregator.Build, which
// recomputes them from zero on every call (the GPU merge lives there, not in
// the process collector). Build is idempotent, but a process map must never be
// shared across goroutines while Build runs, and consumers must treat every
// other field as immutable after publication.
package models

import "encoding/json"

// Opt is an optional value. Absent means "the kernel/driver did not tell us",
// which is NOT the same as zero.
type Opt[T any] struct {
	V  T
	OK bool
}

// Some returns a present value.
func Some[T any](v T) Opt[T] { return Opt[T]{V: v, OK: true} }

// None returns an absent value.
func None[T any]() Opt[T] { return Opt[T]{} }

// Or returns the value or def when absent.
func (o Opt[T]) Or(def T) T {
	if o.OK {
		return o.V
	}
	return def
}

// MarshalJSON renders absent values as null.
func (o Opt[T]) MarshalJSON() ([]byte, error) {
	if !o.OK {
		return []byte("null"), nil
	}
	return json.Marshal(o.V)
}

// UnmarshalJSON accepts null as absent. A failed unmarshal leaves the value
// absent rather than present-and-zero.
func (o *Opt[T]) UnmarshalJSON(b []byte) error {
	if string(b) == "null" {
		*o = Opt[T]{}
		return nil
	}
	var v T
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	o.V, o.OK = v, true
	return nil
}
