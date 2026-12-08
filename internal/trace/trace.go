// Package trace finds the route from this computer to the internet, hop
// by hop, the way traceroute does, without root or admin rights.
//
// Trace sends one probe per hop with an increasing time-to-live (TTL),
// one at a time at a fixed slow rate through discovery.Trickle, and
// records which router answered that the probe's TTL ran out. It stops at
// the target or after MaxHops.
//
//   - Linux: a UDP datagram to the target (port 33434+TTL), with the ICMP
//     answer read from the socket's error queue (IP_RECVERR), as tracepath
//     does.
//   - Windows: one ICMP echo through IcmpSendEcho (iphlpapi), as tracert does.
//   - macOS and BSD: the system traceroute, run for a single hop at a time.
package trace

import (
	"context"
	"errors"
	"net"
	"time"

	"github.com/SudoCod/nodex/internal/discovery"
)

// Hop is one step of the route. IP is nil when nothing answered.
type Hop struct {
	TTL int
	IP  net.IP
	RTT time.Duration
}

// Result is a traced route.
type Result struct {
	Target  net.IP
	Hops    []Hop
	Reached bool // the target itself answered
	Sent    int  // probes sent
}

// Options controls a trace.
type Options struct {
	Target net.IP
	// MaxHops bounds the route length (default DefaultMaxHops).
	MaxHops int
	// Rate is the number of probes per second (clamped like every probe).
	Rate float64
	// Wait is how long to wait for each hop's answer (default 1 s).
	Wait time.Duration
	// Allowed is checked immediately before every probe.
	Allowed func() bool
	// OnProbe is called after each probe with its TTL and result.
	OnProbe func(Hop)
	// Probe sends one probe; tests replace it. Defaults to this OS's
	// implementation.
	Probe ProbeFunc
}

// ProbeFunc sends one probe with the given TTL toward target and reports
// who answered (nil if nobody did) and whether it was the target itself.
type ProbeFunc func(ctx context.Context, target net.IP, ttl int, wait time.Duration) (from net.IP, reached bool, rtt time.Duration, err error)

// DefaultMaxHops is enough to leave most providers' networks.
const DefaultMaxHops = 16

// maxSilent stops a trace after this many hops in a row without answers.
const maxSilent = 5

// ErrUnsupported is returned on systems without a way to trace.
var ErrUnsupported = errors.New("trace: not supported on this system")

// Trace follows the route to opts.Target.
func Trace(ctx context.Context, opts Options) (*Result, error) {
	target := opts.Target.To4()
	if target == nil {
		return nil, errors.New("trace: target must be an IPv4 address")
	}
	if opts.MaxHops <= 0 || opts.MaxHops > 30 {
		opts.MaxHops = DefaultMaxHops
	}
	if opts.Wait <= 0 {
		opts.Wait = time.Second
	}
	probe := opts.Probe
	if probe == nil {
		probe = probeOS
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	res := &Result{Target: target}
	// One "host" per TTL so pacing is exactly discovery.Trickle's.
	ttls := make([]net.IP, opts.MaxHops)
	for i := range ttls {
		ttls[i] = target
	}
	ttl, silent := 0, 0
	var probeErr error
	discovery.Trickle(ctx, ttls, opts.Rate, nil, func(net.IP) {
		ttl++
		if opts.Allowed != nil && !opts.Allowed() {
			cancel()
			return
		}
		from, reached, rtt, err := probe(ctx, target, ttl, opts.Wait)
		if err != nil {
			probeErr = err
			cancel()
			return
		}
		res.Sent++
		hop := Hop{TTL: ttl, IP: from, RTT: rtt}
		res.Hops = append(res.Hops, hop)
		if opts.OnProbe != nil {
			opts.OnProbe(hop)
		}
		if from == nil {
			silent++
		} else {
			silent = 0
		}
		if reached || silent >= maxSilent {
			res.Reached = reached
			cancel()
		}
	}, nil)
	// Drop trailing silent hops: they say nothing about the route.
	for len(res.Hops) > 0 && res.Hops[len(res.Hops)-1].IP == nil {
		res.Hops = res.Hops[:len(res.Hops)-1]
	}
	if probeErr != nil && res.Sent == 0 {
		return res, probeErr
	}
	return res, nil
}
