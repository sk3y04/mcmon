package models

import (
	"encoding/json"
	"testing"
)

// TestOptJSON pins the absent-vs-zero contract the whole dump and every
// collector rely on: absent renders as null and round-trips.
func TestOptJSON(t *testing.T) {
	type doc struct {
		A Opt[float64] `json:"a"`
		B Opt[uint64]  `json:"b"`
		C Opt[string]  `json:"c"`
	}
	in := doc{
		A: Some(12.5),
		B: None[uint64](),
		C: Some(""),
	}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"a":12.5,"b":null,"c":""}`
	if string(raw) != want {
		t.Fatalf("marshal = %s, want %s", raw, want)
	}

	var back doc
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !back.A.OK || back.A.V != 12.5 {
		t.Fatalf("A round-trip = %+v", back.A)
	}
	if back.B.OK {
		t.Fatalf("null must decode to absent, got %+v", back.B)
	}
	if !back.C.OK || back.C.V != "" {
		t.Fatalf("empty string is present, not absent: %+v", back.C)
	}
}

// TestOptUnmarshalFailureStaysAbsent pins the robustness contract: a failed
// unmarshal must not leave the value present-and-zero.
func TestOptUnmarshalFailureStaysAbsent(t *testing.T) {
	var o Opt[float64]
	if err := json.Unmarshal([]byte(`"not a number"`), &o); err == nil {
		t.Fatal("type mismatch must fail")
	}
	if o.OK {
		t.Fatalf("failed unmarshal left the value present: %+v", o)
	}
	// A pre-existing present value is left untouched on failure.
	p := Some(7.0)
	if err := json.Unmarshal([]byte(`{}`), &p); err == nil {
		t.Fatal("object into float must fail")
	}
	if !p.OK || p.V != 7.0 {
		t.Fatalf("failed unmarshal corrupted the existing value: %+v", p)
	}
}

func TestOptOr(t *testing.T) {
	if got := None[int]().Or(7); got != 7 {
		t.Fatalf("absent Or = %d, want 7", got)
	}
	if got := Some(0).Or(7); got != 0 {
		t.Fatalf("present zero Or = %d, want 0 (zero is a value)", got)
	}
}

// TestUsageStatsMerge checks the merge is a plain sum on every field — the app
// and service totals are built exclusively from it.
func TestUsageStatsMerge(t *testing.T) {
	var s UsageStats
	s.Merge(UsageStats{CPUPct: 1.5, MemoryBytes: 100, SwapBytes: 10, DiskBps: 2, GPUPct: 3, GPUMemBytes: 50})
	s.Merge(UsageStats{CPUPct: 0.5, MemoryBytes: 200, DiskBps: 1, GPUPct: 4})
	want := UsageStats{CPUPct: 2, MemoryBytes: 300, SwapBytes: 10, DiskBps: 3, GPUPct: 7, GPUMemBytes: 50}
	if s != want {
		t.Fatalf("merge = %+v, want %+v", s, want)
	}
	// Merging the zero value must be a no-op, so callers can merge blindly.
	s.Merge(UsageStats{})
	if s != want {
		t.Fatalf("zero merge changed the total: %+v", s)
	}
}

// TestDumpShape keeps the top-level JSON keys stable: the --dump-json contract
// is consumed by scripts.
func TestDumpShape(t *testing.T) {
	raw, err := json.Marshal(Dump{SchemaVersion: 1})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"schema_version"} {
		if _, ok := m[key]; !ok {
			t.Fatalf("missing key %q in %s", key, raw)
		}
	}
	// Domains excluded by --only must be absent, not null.
	for _, key := range []string{"cpu", "memory", "gpus", "processes", "services"} {
		if _, ok := m[key]; ok {
			t.Fatalf("empty dump must omit %q (omitempty), got %s", key, raw)
		}
	}
}

func TestProcStateRendering(t *testing.T) {
	cases := map[ProcState]string{
		StateRunning:   "running",
		StateSleeping:  "sleeping",
		StateDiskSleep: "sleeping_uninterruptible",
		StateZombie:    "zombie",
		StateStopped:   "stopped",
		StateTracing:   "tracing",
		StateDead:      "dead",
		StateWakeKill:  "wakekill",
		StateWaking:    "waking",
		StateParked:    "parked",
		StateUnknown:   "unknown",
	}
	for state, want := range cases {
		if got := string(state); got != want {
			t.Errorf("state %v = %q, want %q", state, got, want)
		}
	}
}
