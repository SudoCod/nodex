package engine

import (
	"context"
	"net"
	"sort"
	"time"

	"github.com/SudoCod/nodex/internal/store"
	"github.com/SudoCod/nodex/internal/trace"
)

// Route learning: in the background, Nodex slowly traces the route to the
// hosts this computer already talks to, and looks up the names of the
// routers on the way (router names often say where they are).
const (
	// DefaultRoutesPerPass is how many destinations are traced per sweep pass.
	DefaultRoutesPerPass = 3
	// routeRetrace is how long a destination's route is kept before tracing it again.
	routeRetrace = 7 * 24 * time.Hour
	// routerNameTTL is how long a router's name is kept before looking it up again.
	routerNameTTL = 7 * 24 * time.Hour
	// routerNamesPerPass bounds reverse-DNS lookups of routers per pass.
	routerNamesPerPass = 32
)

// learnRoutes traces the routes to a few hosts this computer talks to, one
// trace at a time, one probe per hop at the probe rate. Only hosts already
// recorded (so only with remote-host recording on) and only on active
// networks. It returns the number of packets sent.
func (e *Engine) learnRoutes(ctx context.Context, netID int64, key string) int {
	if e.cfg.TraceTarget == nil || e.cfg.RoutesPerPass <= 0 || netID == 0 || e.store == nil || !e.recordingConnections() {
		return 0
	}
	allowed := func() bool { return e.upstreamAllowed() && e.currentKey() == key && e.recordingConnections() }
	if !allowed() {
		return 0
	}
	hosts, err := e.store.ListRemoteHosts(ctx, netID, 500)
	if err != nil {
		return 0
	}
	traced, err := e.store.RouteTimes(ctx, netID)
	if err != nil {
		return 0
	}
	// Never-traced destinations first, then the ones used most.
	var dests []store.RemoteHost
	for _, h := range hosts {
		ip := net.ParseIP(h.IP).To4()
		if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			continue
		}
		if at, ok := traced[h.IP]; ok && time.Since(at) < routeRetrace {
			continue
		}
		dests = append(dests, h)
	}
	sort.SliceStable(dests, func(i, j int) bool {
		_, ti := traced[dests[i].IP]
		_, tj := traced[dests[j].IP]
		if ti != tj {
			return !ti
		}
		return dests[i].SeenCount > dests[j].SeenCount
	})
	if len(dests) > e.cfg.RoutesPerPass {
		dests = dests[:e.cfg.RoutesPerPass]
	}
	if len(dests) == 0 {
		return 0
	}

	e.trace("route", "info", 0, "Learning the routes to %d host(s) this computer talks to, one probe per hop.", len(dests))
	sent := 0
	routers := map[string]bool{}
	for _, d := range dests {
		if ctx.Err() != nil || !allowed() {
			break
		}
		target := net.ParseIP(d.IP).To4()
		res, err := e.ask.trace(ctx, trace.Options{
			Target: target, Rate: e.cfg.ProbeRate, Allowed: allowed,
			OnProbe: func(h trace.Hop) {
				who := "no answer"
				if h.IP != nil {
					who = "answered by " + h.IP.String()
				}
				e.trace("route", "detail", 1, "Probe with TTL %d → %s  %s", h.TTL, target, who)
			},
		})
		if err != nil {
			e.log.Debug("route learning stopped", "err", err)
			break
		}
		sent += res.Sent
		if res.Sent == 0 || ctx.Err() != nil {
			break
		}
		r := store.Route{Dest: d.IP, Reached: res.Reached, At: time.Now(), Hops: make([]store.PathHop, 0, len(res.Hops))}
		for _, h := range res.Hops {
			ph := store.PathHop{Hop: h.TTL, RTTms: float64(h.RTT) / float64(time.Millisecond)}
			if h.IP != nil {
				ph.IP = h.IP.String()
				routers[ph.IP] = true
			}
			r.Hops = append(r.Hops, ph)
		}
		if err := e.store.SaveRoute(ctx, netID, r); err != nil {
			e.log.Warn("could not record route", "err", err)
			break
		}
		e.trace("route", "ok", 0, "Route to %s: %d hop(s)%s.", d.IP, len(r.Hops), map[bool]string{true: ", reached", false: ""}[r.Reached])
	}
	e.nameRouters(ctx, netID, routers, allowed)
	return sent
}

// nameRouters looks up the reverse-DNS names of routers not named
// recently, a limited number per pass.
func (e *Engine) nameRouters(ctx context.Context, netID int64, routers map[string]bool, allowed func() bool) {
	if len(routers) == 0 || ctx.Err() != nil || !allowed() {
		return
	}
	_, at, err := e.store.RouterNames(ctx, netID)
	if err != nil {
		return
	}
	var ips []net.IP
	for ip := range routers {
		if t, ok := at[ip]; ok && time.Since(t) < routerNameTTL {
			continue
		}
		p := net.ParseIP(ip)
		if p == nil || p.IsPrivate() {
			continue // private routers have no public names
		}
		ips = append(ips, p)
		if len(ips) >= routerNamesPerPass {
			break
		}
	}
	if len(ips) == 0 {
		return
	}
	sort.Slice(ips, func(i, j int) bool { return ips[i].String() < ips[j].String() })
	names := e.ask.reverse(ctx, ips)
	e.trace("dns", "info", len(ips), "Reverse DNS: asked for the names of %d router(s); %d have one.", len(ips), len(names))
	now := time.Now()
	for _, ip := range ips {
		_ = e.store.SetRouterName(ctx, netID, ip.String(), names[ip.String()], now)
	}
}
