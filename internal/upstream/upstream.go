// Package upstream describes what lies between this computer and the
// internet: the DNS servers it uses, the tunnels and virtual networks it is
// attached to, and how the network reaches the internet (NAT).
//
// Everything here works from local information; it sends nothing.
package upstream

import (
	"net"
	"sort"
	"strings"

	"github.com/SudoCod/nodex/internal/asn"
)

// Address kinds.
const (
	KindThisComputer = "this_computer" // loopback, e.g. a local caching resolver
	KindLocal        = "local"         // on the current subnet (usually the router)
	KindPrivate      = "private"       // a private address beyond this subnet
	KindCarrierNAT   = "carrier_nat"   // 100.64.0.0/10, shared address space (RFC 6598)
	KindPublic       = "public"        // reachable on the internet
	KindUnknown      = "unknown"
)

var cgnat = mustCIDR("100.64.0.0/10")

func mustCIDR(s string) *net.IPNet {
	_, n, err := net.ParseCIDR(s)
	if err != nil {
		panic(err)
	}
	return n
}

// Kind classifies an address as seen from a host on subnet.
func Kind(ip net.IP, subnet *net.IPNet) string {
	switch {
	case ip == nil || ip.IsUnspecified():
		return KindUnknown
	case ip.IsLoopback():
		return KindThisComputer
	case subnet != nil && subnet.Contains(ip):
		return KindLocal
	case cgnat.Contains(ip):
		return KindCarrierNAT
	case ip.IsPrivate() || ip.IsLinkLocalUnicast():
		return KindPrivate
	case ip.IsGlobalUnicast():
		return KindPublic
	}
	return KindUnknown
}

// Resolver is a DNS server this computer uses.
type Resolver struct {
	IP   string `json:"ip"`
	Kind string `json:"kind"`
	// Gateway is true when the resolver is the network's router.
	Gateway bool `json:"gateway,omitempty"`
	// Owner is the network the address belongs to, when it's public;
	// filled in by the API.
	Owner *asn.Owner `json:"owner,omitempty"`
}

// Resolvers classifies the DNS servers of the current connection.
func Resolvers(dns []string, subnet *net.IPNet, gateway net.IP) []Resolver {
	out := make([]Resolver, 0, len(dns))
	for _, s := range dns {
		ip := net.ParseIP(s)
		if ip == nil {
			continue
		}
		out = append(out, Resolver{IP: ip.String(), Kind: Kind(ip, subnet), Gateway: gateway != nil && ip.Equal(gateway)})
	}
	return out
}

// NAT describes how a network reaches the internet, judged from the
// address its router uses upstream (beyond the gateway).
const (
	NATNone    = ""            // the router has a public address
	NATCarrier = "carrier_nat" // the ISP shares one public address between customers (CGNAT)
	NATDouble  = "double_nat"  // the router sits behind another router
)

// NATFor judges the NAT situation from the router's WAN address.
func NATFor(wan net.IP) string {
	switch Kind(wan, nil) {
	case KindCarrierNAT:
		return NATCarrier
	case KindPrivate:
		return NATDouble
	}
	return NATNone
}

// Interface kinds.
const (
	IfaceVPN       = "vpn"       // WireGuard, OpenVPN, IPsec, PPP, macOS utun
	IfaceTailscale = "tailscale" // Tailscale / Headscale mesh
	IfaceZeroTier  = "zerotier"
	IfaceVirtual   = "virtual" // containers and virtual machines
	IfaceOther     = "other"
)

// Tunnel is another network this computer is attached to besides the
// current one: a VPN, a mesh network or a virtual bridge.
type Tunnel struct {
	Name      string   `json:"name"`
	Kind      string   `json:"kind"`
	Addresses []string `json:"addresses"`
}

var ifaceKinds = []struct {
	prefixes []string
	kind     string
}{
	{[]string{"tailscale"}, IfaceTailscale},
	{[]string{"zt"}, IfaceZeroTier},
	{[]string{"wg", "tun", "tap", "utun", "ppp", "ipsec", "nordlynx", "proton", "mullvad", "gpd"}, IfaceVPN},
	{[]string{"docker", "br-", "veth", "virbr", "vmnet", "vboxnet", "lxc", "lxd", "cni", "flannel", "podman", "vethernet", "bridge"}, IfaceVirtual},
}

// IfaceKind guesses what an interface is from its name.
func IfaceKind(name string) string {
	n := strings.ToLower(name)
	for _, k := range ifaceKinds {
		for _, p := range k.prefixes {
			if strings.HasPrefix(n, p) {
				return k.kind
			}
		}
	}
	return IfaceOther
}

// Tunnels lists this computer's other active interfaces with addresses,
// excluding loopback and the interface of the current connection.
func Tunnels(current string) []Tunnel {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	return tunnels(ifaces, current, func(ifi net.Interface) ([]net.Addr, error) { return ifi.Addrs() })
}

func tunnels(ifaces []net.Interface, current string, addrs func(net.Interface) ([]net.Addr, error)) []Tunnel {
	out := []Tunnel{}
	for _, ifi := range ifaces {
		if ifi.Name == current || ifi.Flags&net.FlagUp == 0 || ifi.Flags&net.FlagLoopback != 0 {
			continue
		}
		list, err := addrs(ifi)
		if err != nil {
			continue
		}
		var as []string
		for _, a := range list {
			p, ok := a.(*net.IPNet)
			if !ok || p.IP.IsLinkLocalUnicast() || p.IP.IsLoopback() {
				continue
			}
			as = append(as, p.String())
		}
		if len(as) == 0 {
			continue
		}
		kind := IfaceKind(ifi.Name)
		if kind == IfaceOther && ifi.Flags&net.FlagPointToPoint != 0 {
			kind = IfaceVPN
		}
		out = append(out, Tunnel{Name: ifi.Name, Kind: kind, Addresses: as})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
