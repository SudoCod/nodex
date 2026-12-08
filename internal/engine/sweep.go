package engine

import (
	"context"
	"net"
	"time"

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
		case !e.anyActive():
			// Not agreed, or the user chose passive (on both sides) or not
			// monitored for this network: probe nothing. Start fresh once allowed.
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
				if info = e.currentInfo(); info == nil || !e.anyActive() {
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

// sweepPass runs one learning pass: the local network if its mode is
// active, then beyond the gateway if that mode is active. Each side checks
// its own permission before every packet.
func (e *Engine) sweepPass(ctx context.Context, info *netinfo.Info) {
	start := time.Now()
	e.setSweep(func(s *SweepStatus) {
		*s = SweepStatus{Active: true, Rate: e.cfg.ProbeRate, LastPass: s.LastPass}
	})
	e.hub.Publish(Message{Type: "sweep_started"})

	sent, stopped := 0, ""
	if e.sweepAllowed() {
		sent, stopped = e.localPass(ctx, info)
	} else {
		e.trace("sweep", "info", 0, "Local network is passive: nothing is sent inside it.")
	}
	if ctx.Err() == nil && e.currentKey() == info.Key() {
		if e.upstreamAllowed() {
			// The network's way out, at most every TraceEvery, then slowly
			// the routes to the hosts this computer talks to.
			if traced := e.traceRoute(ctx, e.Status().CurrentNetworkID, info.Key()); traced > 0 {
				sent += traced
				e.setSweep(func(s *SweepStatus) { s.Probes += traced })
			}
			if ctx.Err() == nil {
				if learned := e.learnRoutes(ctx, e.Status().CurrentNetworkID, info.Key()); learned > 0 {
					sent += learned
					e.setSweep(func(s *SweepStatus) { s.Probes += learned })
				}
			}
		} else {
			e.trace("route", "info", 0, "Beyond the gateway is passive: nothing is sent past the router.")
		}
	}

	e.setSweep(func(s *SweepStatus) {
		s.Active = false
		s.LastPass = time.Now()
		s.NextPass = s.LastPass.Add(e.cfg.SweepEvery)
	})
	e.triggerRefresh()
	e.hub.Publish(Message{Type: "sweep_complete"})
	took := time.Since(start).Round(time.Second)
	if stopped != "" {
		e.trace("sweep", "warn", 0, "Local pass stopped after %d probe(s): %s.", sent, stopped)
	} else if ctx.Err() == nil {
		e.trace("sweep", "ok", 0, "Pass finished: %d probe(s) in %s. Quiet until the next pass at %s.",
			sent, took, time.Now().Add(e.cfg.SweepEvery).Format("15:04"))
	}
	e.log.Info("sweep pass finished", "probes", sent, "took", took, "next_in", e.cfg.SweepEvery)
}

// localPass learns the local network: it asks devices to describe
// themselves, then probes every address of the subnet that the OS doesn't
// already know, one at a time at the configured rate. It stops if the
// machine moves or the local mode is no longer active, and returns the
// packets sent and why it stopped ("" if it finished).
func (e *Engine) localPass(ctx context.Context, info *netinfo.Info) (int, string) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	hosts := discovery.Hosts(info.CIDR, info.IP)
	known := e.knownIPs(ctx)
	e.setSweep(func(s *SweepStatus) { s.Total = len(hosts) })
	e.log.Info("learning network", "addresses", len(hosts), "probes_per_second", e.cfg.ProbeRate)
	e.trace("sweep", "info", 0, "Learning pass started on %s: %d addresses, at most %g probe(s) per second.",
		info.Subnet(), len(hosts), e.cfg.ProbeRate)
	stopped := ""
	stop := func() bool {
		switch {
		case e.currentKey() != info.Key():
			stopped = "this computer moved to another network"
		case !e.sweepAllowed():
			stopped = "active discovery is no longer allowed on this network"
		default:
			return false
		}
		cancel()
		return true
	}

	// Ask devices to describe themselves (a few mDNS/SSDP packets), then
	// probe quiet addresses.
	if asked := e.askDevices(ctx, info); asked > 0 {
		e.setSweep(func(s *SweepStatus) { s.Probes += asked })
		e.triggerRefresh()
	}

	skipped := 0
	for _, ip := range hosts {
		if known[ip.String()] {
			skipped++
		}
	}
	if skipped > 0 {
		e.trace("sweep", "info", 0, "Skipping %d address(es) this computer already knows.", skipped)
	}

	sent := discovery.Trickle(ctx, hosts, e.cfg.ProbeRate,
		func(ip net.IP) bool { return known[ip.String()] },
		func(ip net.IP) {
			// Last check before anything leaves this machine.
			if stop() {
				return
			}
			e.nudge(ip)
			e.setSweep(func(s *SweepStatus) { s.Probes++ })
			e.trace("probe", "detail", 1, "UDP → %s:9  empty packet, so the OS asks who has this address", ip)
		},
		func(done, total int) {
			e.setSweep(func(s *SweepStatus) { s.Done = done })
			// Stop at once if the user switched to passive, withdrew the
			// agreement, or the machine moved to another network.
			if stop() {
				return
			}
			if done%32 != 0 {
				return
			}
			e.trace("sweep", "info", 0, "Progress: %d/%d addresses checked.", done, total)
			// Pick up devices found so far, and don't probe hosts that
			// have appeared in the meantime.
			known = e.knownIPs(ctx)
			e.triggerRefresh()
		})

	// Then ask the devices found so far for their NetBIOS names: one
	// packet per device, at most once a day.
	if stopped == "" && ctx.Err() == nil {
		if asked := e.askNetBIOSNames(ctx, info); asked > 0 {
			sent += asked
			e.setSweep(func(s *SweepStatus) { s.Probes += asked })
		}
	}
	return sent, stopped
}

func (e *Engine) knownIPs(ctx context.Context) map[string]bool {
	known := map[string]bool{}
	entries, err := e.table(ctx)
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
