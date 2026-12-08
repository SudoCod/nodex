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

// Sweep nudges every host in the subnet so the ARP table fills up with
// all live devices, then waits briefly for ARP replies to arrive.
func Sweep(ctx context.Context, subnet *net.IPNet, self net.IP) {
	hosts := Hosts(subnet, self)
	sem := make(chan struct{}, 64)
	var wg sync.WaitGroup
	for _, ip := range hosts {
		if ctx.Err() != nil {
			break
		}
		sem <- struct{}{}
		wg.Add(1)
		go func(ip net.IP) {
			defer wg.Done()
			defer func() { <-sem }()
			Nudge(ip)
		}(ip)
	}
	wg.Wait()

	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
	}
}

// ReverseDNS looks up hostnames for many IPs concurrently. IPs without a
// PTR record are absent from the result.
func ReverseDNS(ctx context.Context, ips []net.IP) map[string]string {
	result := map[string]string{}
	var mu sync.Mutex
	sem := make(chan struct{}, 16)
	var wg sync.WaitGroup
	for _, ip := range ips {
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
