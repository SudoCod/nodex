package discovery

import (
	"context"
	"net"
	"testing"
	"time"
)

func TestHosts(t *testing.T) {
	_, n, _ := net.ParseCIDR("192.168.1.0/24")
	hosts := Hosts(n, net.ParseIP("192.168.1.5"))
	if len(hosts) != 253 {
		t.Fatalf("got %d hosts, want 253", len(hosts))
	}
	if !hosts[0].Equal(net.ParseIP("192.168.1.1")) || !hosts[len(hosts)-1].Equal(net.ParseIP("192.168.1.254")) {
		t.Errorf("unexpected range %v..%v", hosts[0], hosts[len(hosts)-1])
	}
	for _, h := range hosts {
		if h.Equal(net.ParseIP("192.168.1.5")) {
			t.Error("self should be excluded")
		}
	}
}

func TestHostsLargeSubnetNarrowed(t *testing.T) {
	_, n, _ := net.ParseCIDR("10.0.0.0/8")
	hosts := Hosts(n, net.ParseIP("10.20.30.40"))
	if len(hosts) != 253 {
		t.Fatalf("got %d hosts, want 253", len(hosts))
	}
	if !hosts[0].Equal(net.ParseIP("10.20.30.1")) {
		t.Errorf("expected sweep around self, got %v", hosts[0])
	}
}

func TestHostsPointToPoint(t *testing.T) {
	_, n, _ := net.ParseCIDR("10.0.0.0/31")
	if hosts := Hosts(n, net.ParseIP("10.0.0.0")); len(hosts) != 0 {
		t.Errorf("expected no hosts, got %v", hosts)
	}
}

func TestTrickleIsRateLimitedAndSkipsKnownHosts(t *testing.T) {
	_, n, _ := net.ParseCIDR("10.0.0.0/28") // 13 hosts after excluding self
	hosts := Hosts(n, net.ParseIP("10.0.0.1"))
	known := map[string]bool{"10.0.0.2": true, "10.0.0.3": true}

	var probed []string
	start := time.Now()
	sent := Trickle(context.Background(), hosts, 10,
		func(ip net.IP) bool { return known[ip.String()] },
		func(ip net.IP) { probed = append(probed, ip.String()) },
		nil)
	elapsed := time.Since(start)

	if sent != len(hosts)-2 || len(probed) != sent {
		t.Fatalf("sent %d probes (%v), want %d", sent, probed, len(hosts)-2)
	}
	for _, ip := range probed {
		if known[ip] {
			t.Errorf("probed known host %s", ip)
		}
	}
	// 11 probes at 10/s must take at least ~1.1 s.
	if min := time.Duration(sent) * 100 * time.Millisecond; elapsed < min-50*time.Millisecond {
		t.Errorf("took %v, expected at least %v: rate limit not applied", elapsed, min)
	}
}

func TestTrickleRateIsCapped(t *testing.T) {
	if ClampRate(1000) != MaxProbeRate || ClampRate(0) != 1 || ClampRate(2) != 2 {
		t.Error("unexpected clamping")
	}
}

func TestTrickleStopsOnCancel(t *testing.T) {
	_, n, _ := net.ParseCIDR("10.0.0.0/24")
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	sent := Trickle(ctx, Hosts(n, nil), 10, nil, func(net.IP) {}, nil)
	if sent > 4 {
		t.Errorf("sent %d probes after cancellation", sent)
	}
}
