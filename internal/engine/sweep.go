package engine

import (
	"context"
	"net"
	"time"

	"github.com/SudoCod/nodex/internal/arp"
	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/netinfo"
)

// sweepLoop runs a slow sweep pass when the machine joins a network, when
// a scan is requested, and then every SweepEvery on the same network.
func (e *Engine) sweepLoop(ctx context.Context) {
	var lastPass time.Time
	lastKey := ""
	for {
		info := e.currentInfo()
		var wait time.Duration
		switch {
		case !e.sweepAllowed():
			// Not agreed, or the user chose passive / not monitored for
			// this network: probe nothing. Start fresh once allowed.
			lastKey = ""
			e.setSweep(func(s *SweepStatus) { s.NextPass = time.Time{} })
			select {
			case <-ctx.Done():
				return
			case <-e.sweepKick:
			case <-time.After(e.cfg.CheckInterval):
			}
			continue
		case info == nil:
			wait = e.cfg.CheckInterval
		case info.Key() != lastKey:
			wait = 0 // new network: start learning it right away
		default:
			wait = time.Until(lastPass.Add(e.cfg.SweepEvery))
		}

		if wait > 0 {
			if info != nil {
				e.setSweep(func(s *SweepStatus) { s.NextPass = time.Now().Add(wait) })
			}
			select {
			case <-ctx.Done():
				return
			case <-e.sweepKick:
				if info = e.currentInfo(); info == nil || !e.sweepAllowed() {
					continue
				}
			case <-time.After(min(wait, e.cfg.CheckInterval)):
				continue // re-evaluate: the network may have changed
			}
		}

		lastKey = info.Key()
		e.sweepPass(ctx, info)
		lastPass = time.Now()
		if ctx.Err() != nil {
			return
		}
	}
}

// sweepPass probes every address of the subnet that the OS doesn't already
// know, one at a time at the configured rate. It stops if the machine moves
// to another network.
func (e *Engine) sweepPass(ctx context.Context, info *netinfo.Info) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	hosts := discovery.Hosts(info.CIDR, info.IP)
	known := e.knownIPs(ctx)
	start := time.Now()
	e.setSweep(func(s *SweepStatus) {
		*s = SweepStatus{Active: true, Total: len(hosts), Rate: e.cfg.ProbeRate, LastPass: s.LastPass}
	})
	e.hub.Publish(Message{Type: "sweep_started"})
	e.log.Info("learning network", "addresses", len(hosts), "probes_per_second", e.cfg.ProbeRate)

	// Ask devices to describe themselves (a few mDNS/SSDP packets), then
	// probe quiet addresses.
	if asked := e.askDevices(ctx, info); asked > 0 {
		e.setSweep(func(s *SweepStatus) { s.Probes += asked })
		e.triggerRefresh()
	}

	sent := discovery.Trickle(ctx, hosts, e.cfg.ProbeRate,
		func(ip net.IP) bool { return known[ip.String()] },
		func(ip net.IP) {
			// Last check before anything leaves this machine.
			if !e.sweepAllowed() || e.currentKey() != info.Key() {
				cancel()
				return
			}
			e.nudge(ip)
			e.setSweep(func(s *SweepStatus) { s.Probes++ })
		},
		func(done, total int) {
			e.setSweep(func(s *SweepStatus) { s.Done = done })
			// Stop at once if the user switched to passive, withdrew the
			// agreement, or the machine moved to another network.
			if !e.sweepAllowed() || e.currentKey() != info.Key() {
				cancel()
				return
			}
			if done%32 != 0 {
				return
			}
			// Pick up devices found so far, and don't probe hosts that
			// have appeared in the meantime.
			known = e.knownIPs(ctx)
			e.triggerRefresh()
		})

	e.setSweep(func(s *SweepStatus) {
		s.Active = false
		s.LastPass = time.Now()
		s.NextPass = s.LastPass.Add(e.cfg.SweepEvery)
	})
	e.triggerRefresh()
	e.hub.Publish(Message{Type: "sweep_complete"})
	e.log.Info("sweep pass finished", "probes", sent, "skipped", len(hosts)-sent,
		"took", time.Since(start).Round(time.Second), "next_in", e.cfg.SweepEvery)
}

func (e *Engine) knownIPs(ctx context.Context) map[string]bool {
	known := map[string]bool{}
	entries, err := arp.Table(ctx)
	if err != nil {
		return known
	}
	for _, en := range entries {
		known[en.IP.String()] = true
	}
	return known
}

func (e *Engine) currentKey() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.key
}

func (e *Engine) setSweep(update func(*SweepStatus)) {
	e.mu.Lock()
	update(&e.status.Sweep)
	e.mu.Unlock()
}
