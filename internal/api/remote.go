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
	RTTms    float64  `json:"rtt_ms,omitempty"`
	Networks []int64  `json:"networks"` // local networks it was seen from
	identify.Info
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	SeenCount int64     `json:"seen_count"`
	Online    bool      `json:"online"`
}

// RemoteNetworkView is an organisation's network (autonomous system) and
// the hosts of it that Nodex knows.
type RemoteNetworkView struct {
	Key   string           `json:"key"` // "as:13335", or "unknown"
	Owner *asn.Owner       `json:"owner,omitempty"`
	Hosts []RemoteHostView `json:"hosts"`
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
				if provider != nil && providerOf[hop.IP] == nil {
					providerOf[hop.IP] = provider
				}
			}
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
		key := "unknown"
		switch {
		case owner != nil:
			key = fmt.Sprintf("as:%d", owner.ASN)
		case providerOf[h.IP] != nil && isPrivate(h.IP):
			// Private addresses on the route belong to the provider's network.
			owner = providerOf[h.IP]
			key = fmt.Sprintf("as:%d", owner.ASN)
		}
		g := groups[key]
		if g == nil {
			g = &RemoteNetworkView{Key: key, Owner: owner}
			groups[key] = g
		}
		g.Hosts = append(g.Hosts, *h)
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
	s.writeJSON(w, out)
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
