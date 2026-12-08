package api

import (
	"fmt"
	"net"
	"net/http"
	"sort"
	"time"

	"github.com/SudoCod/nodex/internal/asn"
	"github.com/SudoCod/nodex/internal/identify"
	"github.com/SudoCod/nodex/internal/upstream"
)

// RemoteHostView is one address beyond the gateway, with everything
// identified about it.
type RemoteHostView struct {
	IP       string   `json:"ip"`
	Hostname string   `json:"hostname,omitempty"`
	Services []string `json:"services,omitempty"`
	Roles    []string `json:"roles,omitempty"` // e.g. "Your public address", "DNS server", "Router on the route"
	Hop      int      `json:"hop,omitempty"`   // position on the traced route
	// Route is the routers (in order) on the way to this host, when learned.
	Route    []string `json:"route,omitempty"`
	RTTms    float64  `json:"rtt_ms,omitempty"`
	Networks []int64  `json:"networks"` // local networks it was seen from
	// Network is the company network (AS) the address belongs to.
	Network *asn.Owner `json:"network,omitempty"`
	identify.Info
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	SeenCount int64     `json:"seen_count"`
	Online    bool      `json:"online"`
}

// RemoteNetworkView is an organisation's network (autonomous system) and
// the hosts of it that Nodex knows.
type RemoteNetworkView struct {
	Key     string `json:"key"`               // "org:<company>", or "unknown"
	Company string `json:"company,omitempty"` // e.g. "Google LLC"
	// Owner is the company's network with the most known hosts.
	Owner *asn.Owner `json:"owner,omitempty"`
	// Networks are all of the company's networks (AS numbers) seen, most hosts first.
	Networks []asn.Owner      `json:"networks,omitempty"`
	Hosts    []RemoteHostView `json:"hosts"`
}

// RemoteLink is a step between two consecutive routers (or this network's
// router and the first one) on learned routes.
type RemoteLink struct {
	From  string `json:"from"` // "gateway:<network id>" for a local router
	To    string `json:"to"`
	Count int    `json:"count"` // routes that take this step
}

// RemoteMap is everything known beyond the gateway.
type RemoteMap struct {
	Networks []RemoteNetworkView `json:"networks"`
	Links    []RemoteLink        `json:"links"`
}

// remoteOnline is how recently a remote host must have been seen to count
// as in use.
const remoteOnline = 10 * time.Minute

// remoteNetworks groups every known address beyond the gateway by the
// organisation that owns it: remote hosts from all networks, and for the
// current network its public address, route and DNS servers.
func (s *Server) remoteNetworks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	networks, err := s.store.ListNetworks(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	hosts := map[string]*RemoteHostView{}
	links := map[[2]string]int{}
	get := func(ip string) *RemoteHostView {
		h := hosts[ip]
		if h == nil {
			h = &RemoteHostView{IP: ip, Networks: []int64{}}
			hosts[ip] = h
		}
		return h
	}
	addNet := func(h *RemoteHostView, id int64) {
		for _, n := range h.Networks {
			if n == id {
				return
			}
		}
		h.Networks = append(h.Networks, id)
	}
	addRole := func(h *RemoteHostView, role string) {
		for _, x := range h.Roles {
			if x == role {
				return
			}
		}
		h.Roles = append(h.Roles, role)
	}

	for _, n := range networks {
		list, err := s.store.ListRemoteHosts(ctx, n.ID, 500)
		if err != nil {
			s.fail(w, err)
			return
		}
		for _, rh := range list {
			h := get(rh.IP)
			addNet(h, n.ID)
			if h.Hostname == "" {
				h.Hostname = rh.Hostname
			}
			h.Services = mergeStrings(h.Services, rh.Services)
			if h.FirstSeen.IsZero() || rh.FirstSeen.Before(h.FirstSeen) {
				h.FirstSeen = rh.FirstSeen
			}
			if rh.LastSeen.After(h.LastSeen) {
				h.LastSeen = rh.LastSeen
			}
			h.SeenCount += rh.SeenCount
		}
	}

	// Each network's way out (public address and route), and the current
	// network's DNS servers.
	st := s.engine.Status()
	providerOf := map[string]*asn.Owner{} // private route hops → that network's provider
	for _, n := range networks {
		current := n.ID == st.CurrentNetworkID
		provider := s.owner(n.PublicIP)
		if n.PublicIP != "" {
			h := get(n.PublicIP)
			addNet(h, n.ID)
			addRole(h, "Your public address")
			h.Online = h.Online || current
		}
		prevHop := ""
		if p, err := s.store.GetPath(ctx, n.ID); err == nil {
			for _, hop := range p.Hops {
				if hop.IP == "" || hop.IP == n.GatewayIP {
					continue
				}
				h := get(hop.IP)
				addNet(h, n.ID)
				h.Online = h.Online || current
				if hop.IP == p.Target && p.Reached {
					addRole(h, "Route destination")
				} else {
					addRole(h, fmt.Sprintf("Router on the route (hop %d)", hop.Hop))
				}
				if h.Hop == 0 {
					h.Hop, h.RTTms = hop.Hop, hop.RTTms
				}
				if current {
					if prevHop == "" {
						prevHop = fmt.Sprintf("gateway:%d", n.ID)
					}
					links[[2]string{prevHop, hop.IP}]++
					prevHop = hop.IP
				}
				if provider != nil && providerOf[hop.IP] == nil {
					providerOf[hop.IP] = provider
				}
			}
		}
		routes, err := s.store.ListRoutes(ctx, n.ID)
		if err != nil {
			s.fail(w, err)
			return
		}
		routerNames, _, _ := s.store.RouterNames(ctx, n.ID)
		for _, rt := range routes {
			prev := fmt.Sprintf("gateway:%d", n.ID)
			var chain []string
			for _, hop := range rt.Hops {
				if hop.IP == "" || hop.IP == n.GatewayIP {
					continue // silent hops are skipped over; the router is drawn locally
				}
				if hop.IP != rt.Dest {
					h := get(hop.IP)
					addNet(h, n.ID)
					addRole(h, "Router between you and the internet")
					if h.Hostname == "" {
						h.Hostname = routerNames[hop.IP]
					}
					if h.RTTms == 0 {
						h.RTTms = hop.RTTms
					}
					if provider != nil && providerOf[hop.IP] == nil {
						providerOf[hop.IP] = provider
					}
					chain = append(chain, hop.IP)
				}
				links[[2]string{prev, hop.IP}]++
				prev = hop.IP
			}
			d := get(rt.Dest)
			addNet(d, n.ID)
			d.Route = chain
		}
		if current && st.Upstream != nil {
			for _, rv := range st.Upstream.Resolvers {
				if rv.Kind != upstream.KindPublic && rv.Kind != upstream.KindCarrierNAT {
					continue
				}
				h := get(rv.IP)
				addNet(h, n.ID)
				addRole(h, "DNS server")
				h.Online = true
			}
		}
	}

	now := time.Now()
	groups := map[string]*RemoteNetworkView{}
	for _, h := range hosts {
		h.Info = identify.Host(h.Hostname, h.Services)
		if !h.LastSeen.IsZero() && now.Sub(h.LastSeen) < remoteOnline {
			h.Online = true
		}
		owner := s.owner(h.IP)
		if owner == nil && providerOf[h.IP] != nil && isPrivate(h.IP) {
			// Private addresses on the route belong to the provider's network.
			owner = providerOf[h.IP]
		}
		// One platform per company, whatever number of networks it runs.
		key := "unknown"
		if owner != nil {
			key = "org:" + owner.CompanyKey()
			h.Network = owner
		}
		g := groups[key]
		if g == nil {
			g = &RemoteNetworkView{Key: key}
			if owner != nil {
				g.Company = owner.Company()
			}
			groups[key] = g
		}
		g.Hosts = append(g.Hosts, *h)
	}
	for _, g := range groups {
		counts := map[uint32]int{}
		byASN := map[uint32]asn.Owner{}
		for _, h := range g.Hosts {
			if h.Network != nil {
				counts[h.Network.ASN]++
				byASN[h.Network.ASN] = *h.Network
			}
		}
		for _, o := range byASN {
			g.Networks = append(g.Networks, o)
		}
		sort.Slice(g.Networks, func(i, j int) bool {
			a, b := g.Networks[i], g.Networks[j]
			if counts[a.ASN] != counts[b.ASN] {
				return counts[a.ASN] > counts[b.ASN]
			}
			return a.ASN < b.ASN
		})
		if len(g.Networks) > 0 {
			primary := g.Networks[0]
			g.Owner = &primary
			g.Company = primary.Company() // the name its main network uses
		}
	}
	out := make([]RemoteNetworkView, 0, len(groups))
	for _, g := range groups {
		sort.Slice(g.Hosts, func(i, j int) bool {
			a, b := g.Hosts[i], g.Hosts[j]
			if (a.Hop > 0) != (b.Hop > 0) {
				return a.Hop > 0
			}
			if a.Hop != b.Hop {
				return a.Hop < b.Hop
			}
			return a.LastSeen.After(b.LastSeen)
		})
		out = append(out, *g)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Hosts) != len(out[j].Hosts) {
			return len(out[i].Hosts) > len(out[j].Hosts)
		}
		return out[i].Key < out[j].Key
	})
	m := RemoteMap{Networks: out, Links: make([]RemoteLink, 0, len(links))}
	for k, c := range links {
		m.Links = append(m.Links, RemoteLink{From: k[0], To: k[1], Count: c})
	}
	sort.Slice(m.Links, func(i, j int) bool {
		if m.Links[i].From != m.Links[j].From {
			return m.Links[i].From < m.Links[j].From
		}
		return m.Links[i].To < m.Links[j].To
	})
	s.writeJSON(w, m)
}

func isPrivate(ip string) bool {
	p := net.ParseIP(ip)
	k := upstream.Kind(p, nil)
	return k == upstream.KindPrivate || k == upstream.KindCarrierNAT
}

func mergeStrings(a, b []string) []string {
	seen := map[string]bool{}
	for _, x := range a {
		seen[x] = true
	}
	for _, x := range b {
		if !seen[x] {
			seen[x] = true
			a = append(a, x)
		}
	}
	return a
}
