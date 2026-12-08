package upstream

import (
	"errors"
	"net"
	"testing"
)

func TestKind(t *testing.T) {
	_, subnet, _ := net.ParseCIDR("192.168.1.0/24")
	tests := []struct {
		ip   string
		want string
	}{
		{"127.0.0.53", KindThisComputer},
		{"::1", KindThisComputer},
		{"192.168.1.1", KindLocal},
		{"10.0.0.1", KindPrivate},
		{"172.16.5.5", KindPrivate},
		{"fd00::1", KindPrivate},
		{"100.64.0.1", KindCarrierNAT},
		{"100.127.255.254", KindCarrierNAT},
		{"203.0.113.53", KindPublic},
		{"2001:db8::53", KindPublic},
		{"0.0.0.0", KindUnknown},
	}
	for _, tt := range tests {
		if got := Kind(net.ParseIP(tt.ip), subnet); got != tt.want {
			t.Errorf("Kind(%s) = %q, want %q", tt.ip, got, tt.want)
		}
	}
}

func TestResolvers(t *testing.T) {
	_, subnet, _ := net.ParseCIDR("192.168.1.0/24")
	got := Resolvers([]string{"192.168.1.1", "203.0.113.53", "not-an-ip", "127.0.0.53"}, subnet, net.ParseIP("192.168.1.1"))
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if !got[0].Gateway || got[0].Kind != KindLocal || got[1].Kind != KindPublic || got[1].Gateway || got[2].Kind != KindThisComputer {
		t.Errorf("got %+v", got)
	}
}

func TestNATFor(t *testing.T) {
	tests := map[string]string{
		"203.0.113.7":  NATNone,
		"100.72.1.9":   NATCarrier,
		"192.168.0.10": NATDouble,
		"10.1.2.3":     NATDouble,
	}
	for ip, want := range tests {
		if got := NATFor(net.ParseIP(ip)); got != want {
			t.Errorf("NATFor(%s) = %q, want %q", ip, got, want)
		}
	}
}

func TestIfaceKind(t *testing.T) {
	tests := map[string]string{
		"tailscale0":      IfaceTailscale,
		"wg0":             IfaceVPN,
		"utun3":           IfaceVPN,
		"tun0":            IfaceVPN,
		"ztabcdef12":      IfaceZeroTier,
		"docker0":         IfaceVirtual,
		"br-1a2b3c":       IfaceVirtual,
		"vEthernet (WSL)": IfaceVirtual,
		"eth1":            IfaceOther,
	}
	for name, want := range tests {
		if got := IfaceKind(name); got != want {
			t.Errorf("IfaceKind(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestTunnels(t *testing.T) {
	up := net.FlagUp
	ifaces := []net.Interface{
		{Name: "lo", Flags: up | net.FlagLoopback},
		{Name: "wlan0", Flags: up}, // current connection
		{Name: "tailscale0", Flags: up | net.FlagPointToPoint},
		{Name: "docker0", Flags: 0},                      // down
		{Name: "eth9", Flags: up | net.FlagPointToPoint}, // unknown name, point-to-point
		{Name: "eth1", Flags: up},                        // only link-local
		{Name: "broken", Flags: up},
	}
	addrs := map[string][]net.Addr{
		"tailscale0": {cidr("100.100.1.2/32"), cidr("fd7a:115c:a1e0::2/128"), cidr("fe80::1/64")},
		"docker0":    {cidr("172.17.0.1/16")},
		"eth9":       {cidr("10.8.0.2/24")},
		"eth1":       {cidr("169.254.3.4/16")},
	}
	got := tunnels(ifaces, "wlan0", func(ifi net.Interface) ([]net.Addr, error) {
		if ifi.Name == "broken" {
			return nil, errors.New("no addresses")
		}
		return addrs[ifi.Name], nil
	})
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	if got[0].Name != "eth9" || got[0].Kind != IfaceVPN {
		t.Errorf("point-to-point interface: %+v", got[0])
	}
	if got[1].Name != "tailscale0" || got[1].Kind != IfaceTailscale || len(got[1].Addresses) != 2 {
		t.Errorf("tailscale: %+v", got[1])
	}
}

func cidr(s string) *net.IPNet {
	ip, n, _ := net.ParseCIDR(s)
	n.IP = ip
	return n
}
