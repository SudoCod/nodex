package discovery

import (
	"net"
	"testing"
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
