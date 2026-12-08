package engine

import (
	"context"
	"net"
	"sort"
	"time"

	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/store"
)

// RecordConnectionsKey is the settings key that turns on recording of the
// remote hosts this computer talks to. It is off unless the user turns it
// on.
const RecordConnectionsKey = "record_connections"

// Remote-host retention.
const (
	remoteKeepFor      = 30 * 24 * time.Hour
	remoteKeepPerNet   = 500
	remotePruneEvery   = time.Hour
	remoteNamesPerScan = 32 // new reverse-DNS lookups per refresh, at most
)

// SetRecordConnections turns recording of remote hosts on or off.
func (e *Engine) SetRecordConnections(on bool) {
	e.mu.Lock()
	e.status.RecordConnections = on
	e.mu.Unlock()
	e.triggerRefresh()
}

func (e *Engine) loadRecordConnections(ctx context.Context) {
	v, _, err := e.store.Setting(ctx, RecordConnectionsKey)
	e.mu.Lock()
	e.status.RecordConnections = err == nil && v == "1"
	e.mu.Unlock()
}

func (e *Engine) recordingConnections() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status.RecordConnections
}

// isRemote reports whether ip is beyond the current network: not on its
// subnet, not this computer, not link-local or multicast.
func isRemote(ip net.IP, info *netinfo.Info) bool {
	return ip != nil && !info.CIDR.Contains(ip) && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() &&
		!ip.IsMulticast() && !ip.IsUnspecified()
}

// recordRemoteHosts reads this computer's connection table and records
// the remote hosts it is talking to. Reading the table sends nothing.
// Names are looked up with reverse DNS only on active networks, a limited
// number per refresh, and cached like device names.
func (e *Engine) recordRemoteHosts(ctx context.Context, network store.Network, info *netinfo.Info, now time.Time) {
	list, err := e.conns(ctx)
	if err != nil {
		e.log.Debug("could not read connection table", "err", err)
		return
	}
	services := map[string]map[string]bool{}
	for _, c := range list {
		if !isRemote(c.Remote, info) {
			continue
		}
		ip := c.Remote.String()
		if services[ip] == nil {
			services[ip] = map[string]bool{}
		}
		services[ip][c.Service()] = true
	}
	e.trace("refresh", "info", 0, "Read this computer's connection table: talking to %d host(s) beyond this network. Sent nothing.", len(services))
	if len(services) == 0 {
		return
	}
	ips := make([]string, 0, len(services))
	for ip := range services {
		ips = append(ips, ip)
	}
	sort.Strings(ips)

	names := map[string]string{}
	if network.UpstreamMode == policy.UpstreamActive && !e.cfg.Passive {
		var lookup []net.IP
		fresh := 0
		for _, ip := range ips {
			h, cached := e.names[ip]
			if cached && now.Sub(h.at) <= e.cfg.HostnameTTL {
				lookup = append(lookup, net.ParseIP(ip))
			} else if fresh < remoteNamesPerScan {
				fresh++
				lookup = append(lookup, net.ParseIP(ip))
			}
		}
		names = e.hostnames(ctx, lookup, info)
	}

	for _, ip := range ips {
		svc := make([]string, 0, len(services[ip]))
		for s := range services[ip] {
			svc = append(svc, s)
		}
		sort.Strings(svc)
		if err := e.store.UpsertRemoteHost(ctx, network.ID, ip, names[ip], svc, now); err != nil {
			e.log.Warn("could not record remote host", "err", err)
			return
		}
	}
	if now.Sub(e.lastPrune) >= remotePruneEvery {
		e.lastPrune = now
		if err := e.store.PruneRemoteHosts(ctx, now.Add(-remoteKeepFor), remoteKeepPerNet); err != nil {
			e.log.Warn("could not prune remote hosts", "err", err)
		}
	}
}
