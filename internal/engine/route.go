package engine

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/SudoCod/nodex/internal/store"
	"github.com/SudoCod/nodex/internal/trace"
)

// Route tracing defaults.
const (
	// DefaultTraceTarget is a well-known anycast address that exists in
	// nearly every provider's routing, so the route toward it shows the
	// way out of the provider's network.
	DefaultTraceTarget = "1.1.1.1"
	// DefaultTraceEvery is how often a network's route is traced again.
	DefaultTraceEvery = 6 * time.Hour
)

// ParseTraceTarget reads the -trace-target flag: an IPv4 address, or
// "off" to never trace.
func ParseTraceTarget(s string) (net.IP, error) {
	if s == "off" || s == "" {
		return nil, nil
	}
	ip := net.ParseIP(s).To4()
	if ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return nil, fmt.Errorf("trace target must be a public IPv4 address or \"off\", not %q", s)
	}
	return ip, nil
}

// traceRoute follows the route from the current network toward the trace
// target, one probe per hop at the probe rate, at most once per
// TraceEvery per network. It returns the number of probes sent.
func (e *Engine) traceRoute(ctx context.Context, netID int64, key string) int {
	if e.cfg.TraceTarget == nil || netID == 0 {
		return 0
	}
	allowed := func() bool { return e.upstreamAllowed() && e.currentKey() == key }
	if !allowed() {
		return 0
	}
	last := e.traced[key]
	if e.store != nil && last.IsZero() {
		if p, err := e.store.GetPath(ctx, netID); err == nil {
			last = p.At
		}
	}
	if !last.IsZero() && time.Since(last) < e.cfg.TraceEvery {
		return 0
	}
	now := time.Now()
	e.traced[key] = now

	target := e.cfg.TraceTarget
	e.trace("route", "info", 0, "Tracing the route to the internet toward %s: one probe per hop, at most %d hops.", target, trace.DefaultMaxHops)
	res, err := e.ask.trace(ctx, trace.Options{
		Target: target, Rate: e.cfg.ProbeRate, Allowed: allowed,
		OnProbe: func(h trace.Hop) {
			who := "no answer"
			if h.IP != nil {
				who = fmt.Sprintf("answered by %s in %.1f ms", h.IP, float64(h.RTT)/float64(time.Millisecond))
			}
			e.trace("route", "detail", 1, "Probe with TTL %d → %s  %s", h.TTL, target, who)
		},
	})
	if err != nil {
		e.log.Debug("route trace failed", "err", err)
		e.trace("route", "warn", 0, "Couldn't trace the route here (%v).", err)
		return 0
	}
	if res.Sent == 0 || ctx.Err() != nil || !allowed() {
		return res.Sent
	}
	p := store.Path{Target: target.String(), Reached: res.Reached, At: now, Hops: make([]store.PathHop, 0, len(res.Hops))}
	for _, h := range res.Hops {
		ph := store.PathHop{Hop: h.TTL, RTTms: float64(h.RTT) / float64(time.Millisecond)}
		if h.IP != nil {
			ph.IP = h.IP.String()
		}
		p.Hops = append(p.Hops, ph)
	}
	answered := 0
	for _, h := range p.Hops {
		if h.IP != "" {
			answered++
		}
	}
	e.trace("route", "ok", 0, "Route traced: %d hop(s), %d answered%s. Next trace in %s.", len(p.Hops), answered,
		map[bool]string{true: ", target reached", false: ""}[res.Reached], e.cfg.TraceEvery)
	if e.store != nil {
		if err := e.store.SavePath(ctx, netID, p); err != nil {
			e.log.Warn("could not record route", "err", err)
		}
	}
	return res.Sent
}
