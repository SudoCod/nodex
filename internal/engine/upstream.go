package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/ssdp"
	"github.com/SudoCod/nodex/internal/store"
	"github.com/SudoCod/nodex/internal/upstream"
)

// Upstream is what lies between this computer and the internet, read from
// local information only.
type Upstream struct {
	Resolvers []upstream.Resolver `json:"resolvers"`
	Tunnels   []upstream.Tunnel   `json:"tunnels"`
}

// localUpstream describes the current connection's DNS servers and this
// computer's other interfaces. It sends nothing.
func localUpstream(info *netinfo.Info) *Upstream {
	return &Upstream{
		Resolvers: upstream.Resolvers(info.DNS, info.CIDR, info.Gateway),
		Tunnels:   upstream.Tunnels(info.Interface),
	}
}

// askPublicIP sends one UPnP request to the gateway asking for its
// public (upstream) address, records it, and returns the number of requests
// sent. The caller checks that active discovery is allowed.
func (e *Engine) askPublicIP(ctx context.Context, info *netinfo.Info, wan ssdp.WANService) int {
	ip, err := e.ask.externalIP(ctx, wan, info.Gateway)
	e.trace("upnp", "detail", 1, "UPnP GetExternalIPAddress → %s  asking the router for its internet address", wan.ControlURL)
	if err != nil {
		e.log.Debug("router did not report its public address", "err", err)
		e.trace("upnp", "warn", 0, "The router didn't say its internet address (%v)", err)
		return 1
	}
	nat := upstream.NATFor(ip)
	switch nat {
	case upstream.NATCarrier:
		e.trace("upnp", "ok", 0, "The router's internet address is %s: your provider shares one public address between customers (carrier-grade NAT).", ip)
	case upstream.NATDouble:
		e.trace("upnp", "ok", 0, "The router's internet address is %s, a private address: it sits behind another router (double NAT).", ip)
	default:
		e.trace("upnp", "ok", 0, "The router's internet address is %s.", ip)
	}
	netID := e.Status().CurrentNetworkID
	if e.store == nil || netID == 0 {
		return 1
	}
	old, err := e.store.SetPublicIP(ctx, netID, ip.String(), nat, time.Now())
	if err != nil {
		e.log.Warn("could not record public address", "err", err)
		return 1
	}
	if old != "" && old != ip.String() {
		e.event(ctx, netID, nil, store.EventPublicIPChanged, fmt.Sprintf("Public address changed from %s to %s", old, ip))
	}
	return 1
}
