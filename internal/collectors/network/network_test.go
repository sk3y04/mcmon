package network

import (
	"context"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sk3y04/mcmon/internal/models"
)

const fixtureDir = "../../testdata"

func fixture(t *testing.T, rel string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(fixtureDir, rel))
	if err != nil {
		t.Fatalf("fixture %s: %v", rel, err)
	}
	return b
}

func put(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// mkSys builds a class/net fixture tree with eth0 (t0 counters), lo, wlan0,
// and a few name-derived kinds.
func mkSys(t *testing.T) string {
	sys := t.TempDir()
	e := filepath.Join(sys, "class", "net", "eth0")
	put(t, filepath.Join(e, "statistics", "rx_bytes"), fixture(t, "sys/class/net/eth0/statistics/rx_bytes_t0"))
	put(t, filepath.Join(e, "statistics", "tx_bytes"), fixture(t, "sys/class/net/eth0/statistics/tx_bytes_t0"))
	put(t, filepath.Join(e, "speed"), fixture(t, "sys/class/net/eth0/speed"))
	put(t, filepath.Join(sys, "class", "net", "lo", "statistics", "rx_bytes"), []byte("1"))
	put(t, filepath.Join(sys, "class", "net", "lo", "statistics", "tx_bytes"), []byte("1"))
	put(t, filepath.Join(sys, "class", "net", "wlan0", "statistics", "rx_bytes"), []byte("10"))
	put(t, filepath.Join(sys, "class", "net", "wlan0", "statistics", "tx_bytes"), []byte("20"))
	if err := os.MkdirAll(filepath.Join(sys, "class", "net", "wlan0", "wireless"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(sys, "class", "net", "eth1", "statistics", "rx_bytes"), []byte("1"))
	put(t, filepath.Join(sys, "class", "net", "eth1", "statistics", "tx_bytes"), []byte("1"))
	put(t, filepath.Join(sys, "class", "net", "eth1", "speed"), []byte("-1"))
	for _, n := range []string{"bn0", "docker0", "veth1a", "wg0", "br0"} {
		put(t, filepath.Join(sys, "class", "net", n, "statistics", "rx_bytes"), []byte("1"))
		put(t, filepath.Join(sys, "class", "net", n, "statistics", "tx_bytes"), []byte("1"))
	}
	return sys
}

func find(t *testing.T, ns []models.NetSnapshot, name string) models.NetSnapshot {
	t.Helper()
	for _, n := range ns {
		if n.Name == name {
			return n
		}
	}
	t.Fatalf("interface %s not in output", name)
	return models.NetSnapshot{}
}

func TestRatesAndLinkSpeed(t *testing.T) {
	sys := mkSys(t)
	c := New(Options{SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)

	first, err := c.Collect(ctx, t0)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range first {
		if n.Name == "lo" || n.Name[:2] == "lo" {
			t.Fatalf("loopback must be skipped: %s", n.Name)
		}
		if n.RxBps != 0 || n.TxBps != 0 {
			t.Fatalf("first sample must be 0: %+v", n)
		}
	}
	eth := find(t, first, "eth0")
	if eth.LinkSpeedBps.V != 125000000 {
		t.Errorf("link speed = %v", eth.LinkSpeedBps)
	}
	if eth.Kind != "wired" {
		t.Errorf("kind = %s", eth.Kind)
	}

	put(t, filepath.Join(sys, "class", "net", "eth0", "statistics", "rx_bytes"),
		fixture(t, "sys/class/net/eth0/statistics/rx_bytes_t1"))
	second, _ := c.Collect(ctx, t0.Add(2*time.Second))
	eth = find(t, second, "eth0")
	if math.Abs(eth.RxBps-1000000) > 1e-6 {
		t.Errorf("rx_bps = %v", eth.RxBps)
	}
	if eth.TxBps != 0 {
		t.Errorf("tx_bps = %v", eth.TxBps)
	}
	if eth.RxTotal != 3000000 {
		t.Errorf("rx_total = %d", eth.RxTotal)
	}
}

func TestCounterReset(t *testing.T) {
	sys := mkSys(t)
	c := New(Options{SysRoot: sys})
	ctx := context.Background()
	t0 := time.Unix(1000, 0)
	if _, err := c.Collect(ctx, t0); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(sys, "class", "net", "eth0", "statistics", "rx_bytes"),
		fixture(t, "sys/class/net/eth0/statistics/rx_bytes_reset"))
	ns, _ := c.Collect(ctx, t0.Add(time.Second))
	if got := find(t, ns, "eth0").RxBps; got != 0 {
		t.Fatalf("reset counter must yield 0, got %v", got)
	}
}

func TestKinds(t *testing.T) {
	sys := mkSys(t)
	c := New(Options{SysRoot: sys})
	ns, _ := c.Collect(context.Background(), time.Unix(0, 0))
	want := map[string]string{
		"eth0": "wired", "wlan0": "wireless", "bn0": "bluetooth",
		"docker0": "docker", "veth1a": "virtual", "wg0": "vpn", "br0": "bridge",
	}
	for name, kind := range want {
		if got := find(t, ns, name).Kind; got != kind {
			t.Errorf("%s kind = %s, want %s", name, got, kind)
		}
	}
	if find(t, ns, "eth1").LinkSpeedBps.OK {
		t.Error("speed -1 must yield a null link speed")
	}
}

func TestMissingSysDegrades(t *testing.T) {
	c := New(Options{SysRoot: t.TempDir()})
	ns, err := c.Collect(context.Background(), time.Unix(0, 0))
	if err != nil {
		t.Fatalf("missing class/net must not be fatal: %v", err)
	}
	if len(ns) != 0 {
		t.Fatalf("entries = %d", len(ns))
	}
	if len(c.TakeWarnings()) == 0 {
		t.Error("expected a warning")
	}
}

func TestLiveNetwork(t *testing.T) {
	if _, err := os.Stat("/sys/class/net"); err != nil {
		t.Skip("no /sys/class/net")
	}
	c := New(Options{})
	if _, err := c.Collect(context.Background(), time.Now()); err != nil {
		t.Fatal(err)
	}
}

// TestAddressRefreshReplacesNotAppends is the regression test for the address
// list doubling on every 10 s refresh: the cache must be rebuilt, not appended
// to. Before the fix this test failed with 2 -> 4 addresses at t+11s.
func TestAddressRefreshReplacesNotAppends(t *testing.T) {
	sys := mkSys(t)
	c := New(Options{SysRoot: sys})
	calls := 0
	c.addrsFn = func(name string) []string {
		calls++
		if name != "eth0" {
			return nil
		}
		return []string{"192.168.0.5/24", "fe80::1/64"}
	}
	now := time.Now()
	first, err := c.Collect(context.Background(), now)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(find(t, first, "eth0").Addrs); got != 2 {
		t.Fatalf("first sample: %d addresses, want 2", got)
	}
	// Cross the 10 s address-refresh boundary several times.
	for i := 1; i <= 3; i++ {
		snap, err := c.Collect(context.Background(), now.Add(time.Duration(i)*11*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		eth := find(t, snap, "eth0")
		if len(eth.Addrs) != 2 {
			t.Fatalf("refresh %d: %d addresses, want 2 (%v)", i, len(eth.Addrs), eth.Addrs)
		}
		for _, a := range eth.Addrs {
			if a != "192.168.0.5/24" && a != "fe80::1/64" {
				t.Fatalf("unexpected address %q", a)
			}
		}
	}
	if calls < 4 {
		t.Fatalf("address provider called %d times, want >= 4 (one per refresh)", calls)
	}
}

// TestAddressRefreshDropsRemovedInterface checks the cache is pruned when an
// interface disappears between refreshes.
func TestAddressRefreshDropsRemovedInterface(t *testing.T) {
	sys := mkSys(t)
	c := New(Options{SysRoot: sys})
	c.addrsFn = func(string) []string { return []string{"10.0.0.1/8"} }
	now := time.Now()
	if _, err := c.Collect(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(sys, "class", "net", "eth0")); err != nil {
		t.Fatal(err)
	}
	snap, err := c.Collect(context.Background(), now.Add(11*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range snap {
		if n.Name == "eth0" {
			t.Fatal("removed interface still reported")
		}
	}
	if _, ok := c.addrs["eth0"]; ok {
		t.Fatal("address cache kept an entry for a removed interface")
	}
}
