// Package discovery contains unprivileged active discovery helpers.
package discovery

import (
	"context"
	"encoding/binary"
	"net"
	"strings"
	"sync"
	"time"
)

// MaxHostBits limits how large a subnet is swept. Subnets bigger than a
// /22 (1022 hosts) are narrowed to the /24 around this machine.
const MaxHostBits = 10

// Hosts lists the usable host addresses of an IPv4 subnet, excluding self.
func Hosts(subnet *net.IPNet, self net.IP) []net.IP {
	if subnet == nil {
		return nil
	}
	ones, bits := subnet.Mask.Size()
	if bits != 32 {
		return nil
	}
	base := subnet.IP.To4()
	if bits-ones > MaxHostBits && self.To4() != nil {
		ones = 24
		base = self.To4().Mask(net.CIDRMask(24, 32))
	}
	if ones >= 31 || base == nil {
		return nil
	}
	start := binary.BigEndian.Uint32(base)
	size := uint32(1) << (32 - ones)
	hosts := make([]net.IP, 0, size-2)
	for i := uint32(1); i < size-1; i++ {
		ip := make(net.IP, 4)
		binary.BigEndian.PutUint32(ip, start+i)
		if !ip.Equal(self) {
			hosts = append(hosts, ip)
		}
	}
	return hosts
}

// Nudge sends a single empty UDP datagram to the discard port of ip.
// To deliver it the OS must resolve ip's MAC address, which adds the host
// to the ARP table if it is online. No reply is expected and no root
// privileges are needed.
func Nudge(ip net.IP) {
	conn, err := net.DialTimeout("udp4", net.JoinHostPort(ip.String(), "9"), time.Second)
	if err != nil {
		return
	}
	_, _ = conn.Write([]byte{0})
	_ = conn.Close()
}

// MaxProbeRate is the hard upper limit on probes per second, whatever the
// configuration says. Nodex learns networks slowly; it must never flood them.
const MaxProbeRate = 10.0

// ClampRate keeps a configured probe rate within safe bounds.
func ClampRate(rate float64) float64 {
	switch {
	case rate <= 0:
		return 1
	case rate > MaxProbeRate:
		return MaxProbeRate
	}
	return rate
}

// Trickle nudges hosts one at a time, at most rate per second, skipping any
// host for which skip returns true (for example, hosts already in the ARP
// table). progress, if set, is called after each host. It returns how many
// probes were sent, and stops early when ctx is cancelled.
//
// Spreading probes out keeps the traffic to a single small packet (plus the
// OS's own ARP request) every so often, instead of a burst of broadcasts.
func Trickle(ctx context.Context, hosts []net.IP, rate float64, skip func(net.IP) bool,
	nudge func(net.IP), progress func(done, total int)) int {
	interval := time.Duration(float64(time.Second) / ClampRate(rate))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	sent := 0
	for i, ip := range hosts {
		if ctx.Err() != nil {
			return sent
		}
		if skip == nil || !skip(ip) {
			select {
			case <-ctx.Done():
				return sent
			case <-ticker.C:
			}
			nudge(ip)
			sent++
		}
		if progress != nil {
			progress(i+1, len(hosts))
		}
	}
	return sent
}

// ReverseDNS looks up hostnames for a few IPs at a time. IPs without a
// PTR record are absent from the result. Callers should cache results and
// only ask about new or changed devices.
func ReverseDNS(ctx context.Context, ips []net.IP) map[string]string {
	result := map[string]string{}
	var mu sync.Mutex
	sem := make(chan struct{}, 2)
	var wg sync.WaitGroup
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(ip string) {
			defer wg.Done()
			defer func() { <-sem }()
			lctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			defer cancel()
			names, err := net.DefaultResolver.LookupAddr(lctx, ip)
			if err != nil || len(names) == 0 {
				return
			}
			name := strings.TrimSuffix(names[0], ".")
			if isSynthetic(name) {
				return
			}
			mu.Lock()
			result[ip] = name
			mu.Unlock()
		}(ip.String())
	}
	wg.Wait()
	return result
}

// isSynthetic reports names that local resolvers invent rather than learn
// from the network, such as systemd-resolved's "_gateway".
func isSynthetic(name string) bool {
	return name == "" || strings.HasPrefix(name, "_")
}
