package tui

import "testing"

func TestSpark(t *testing.T) {
	if got := Spark([]float64{0, 50, 100}, 5, 100); got != "  ▁▅█" {
		t.Fatalf("%q", got)
	}
	if got := Spark([]float64{1, 2, 3, 4}, 2, 100); got != "▁▁" {
		t.Fatalf("%q", got)
	}
	if got := Spark([]float64{0, 5, 10}, 3, 0); got != "▁▅█" {
		t.Fatalf("%q", got)
	}
}

func TestRing(t *testing.T) {
	r := NewRing(3)
	for i := 1; i <= 5; i++ {
		r.Push(float64(i))
	}
	v := r.Values()
	if len(v) != 3 || v[0] != 3 || v[2] != 5 {
		t.Fatalf("%v", v)
	}
}
