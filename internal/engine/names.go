package engine

import (
	"context"
	"net"
	"sort"
	"time"

	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/netbios"
	"github.com/SudoCod/nodex/internal/netinfo"
)

// netbiosTTL is how long a device's NetBIOS answer (or silence) is reused
// before asking it again.
const netbiosTTL = 24 * time.Hour

// netbiosName is what a device answered to a NetBIOS Node Status request.
type netbiosName struct {
	name, workgroup string
	at              time.Time // when it was last asked
}

// askNetBIOSNames sends one NetBIOS name query to each neighbour that
// hasn't been asked in netbiosTTL, one at a time at the probe rate, and
// returns how many queries were sent. Results are kept by MAC address so
// they follow the device, not its IP.
func (e *Engine) askNetBIOSNames(ctx context.Context, info *netinfo.Info) int {
	allowed := func() bool { return e.sweepAllowed() && e.currentKey() == info.Key() }
	if !allowed() {
		return 0
	}
	entries, err := e.neighbours(ctx, info)
	if err != nil {
		return 0
	}
	now := time.Now()
	macs := map[string]string{}
	var targets []net.IP
	e.announceMu.Lock()
	for _, en := range entries {
		if prev, ok := e.netbios[en.MAC]; ok && now.Sub(prev.at) < netbiosTTL {
			continue
		}
		macs[en.IP.String()] = en.MAC
		targets = append(targets, en.IP)
	}
	e.announceMu.Unlock()
	if len(targets) == 0 {
		return 0
	}
	sort.Slice(targets, func(i, j int) bool { return targets[i].String() < targets[j].String() })

	e.trace("netbios", "info", 0, "Asking %d device(s) for their NetBIOS (Windows) name, one at a time.", len(targets))
	sent, found := 0, 0
	discovery.Trickle(ctx, targets, e.cfg.ProbeRate, nil, func(ip net.IP) {
		// Last check before anything leaves this machine.
		if !allowed() {
			return
		}
		st, err := e.ask.nbstat(ctx, ip)
		if ctx.Err() != nil {
			return
		}
		sent++
		e.trace("netbios", "detail", 1, "NetBIOS name query → %s:%d  one packet asking the device its name", ip, netbios.Port)
		rec := netbiosName{at: time.Now()}
		if err == nil {
			rec.name, rec.workgroup = st.Name, st.Workgroup
			found++
			e.trace("netbios", "ok", 0, "%s says its name is %q (workgroup %q)", ip, st.Name, st.Workgroup)
		} else {
			e.log.Debug("netbios query unanswered", "ip", ip, "err", err)
		}
		e.announceMu.Lock()
		e.netbios[macs[ip.String()]] = rec
		e.announceMu.Unlock()
	}, nil)
	if ctx.Err() == nil {
		e.trace("netbios", "ok", 0, "NetBIOS: %d of %d device(s) answered; asking again in 24 h.", found, sent)
	}
	if found > 0 {
		e.log.Info("devices told their NetBIOS names", "count", found, "packets", sent)
	}
	return sent
}

// netbiosNameFor returns the NetBIOS name learned for a MAC address.
func (e *Engine) netbiosNameFor(mac string) string {
	e.announceMu.Lock()
	defer e.announceMu.Unlock()
	return e.netbios[mac].name
}
