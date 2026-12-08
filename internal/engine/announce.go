package engine

import (
	"context"
	"net"
	"sort"
	"time"

	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/mdns"
	"github.com/SudoCod/nodex/internal/netbios"
	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/ssdp"
	"github.com/SudoCod/nodex/internal/trace"
)

// announcement is what a device said about itself over mDNS or UPnP.
type announcement struct {
	Hostname     string
	Name         string
	Model        string
	Manufacturer string
	Services     []string
}

// describeTTL is how long a UPnP description is reused before asking the
// device again.
const describeTTL = 24 * time.Hour

// announcers are the network operations used to ask devices about
// themselves; tests replace them.
type announcers struct {
	browse     func(context.Context, mdns.Options) (map[string]*mdns.Device, int, error)
	search     func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error)
	describe   func(context.Context, string, net.IP) (*ssdp.Description, error)
	nbstat     func(context.Context, net.IP) (*netbios.Status, error)
	externalIP func(context.Context, ssdp.WANService, net.IP) (net.IP, error)
	trace      func(context.Context, trace.Options) (*trace.Result, error)
	reverse    func(context.Context, []net.IP) map[string]string
}

var defaultAnnouncers = announcers{
	browse: mdns.Browse, search: ssdp.Search, describe: ssdp.Describe, externalIP: ssdp.ExternalIP,
	trace:   trace.Trace,
	reverse: discovery.ReverseDNS,
	nbstat: func(ctx context.Context, ip net.IP) (*netbios.Status, error) {
		return netbios.Query(ctx, ip, netbios.DefaultWait)
	},
}

// askDevices runs the mDNS and SSDP queries for one sweep pass and returns
// how many packets (and HTTP requests) were sent. Every step checks that
// active discovery is still allowed on this network.
func (e *Engine) askDevices(ctx context.Context, info *netinfo.Info) int {
	allowed := func() bool { return e.sweepAllowed() && e.currentKey() == info.Key() }
	if !allowed() {
		return 0
	}
	inSubnet := func(ip string) bool {
		p := net.ParseIP(ip)
		return p != nil && info.CIDR.Contains(p) && !p.Equal(info.IP)
	}
	found := map[string]*announcement{}
	get := func(ip string) *announcement {
		a := found[ip]
		if a == nil {
			a = &announcement{}
			found[ip] = a
		}
		return a
	}

	e.trace("mdns", "info", 0, "Asking devices to describe themselves over Bonjour (mDNS).")
	devices, sent, err := e.ask.browse(ctx, mdns.Options{
		Interface: info.Interface, Rate: e.cfg.ProbeRate, Allowed: allowed,
		OnSend: func(questions int) {
			e.trace("mdns", "detail", 1, "mDNS query → 224.0.0.251:5353  %d question(s); listening for answers for a few seconds", questions)
		},
	})
	if err != nil {
		e.log.Debug("mdns browse stopped", "err", err)
	}
	if err == nil {
		e.trace("mdns", "ok", 0, "Bonjour: %d device(s) answered.", len(devices))
	}
	for ip, d := range devices {
		if !inSubnet(ip) {
			continue
		}
		a := get(ip)
		a.Hostname, a.Name, a.Model, a.Manufacturer = d.Hostname, d.Name, d.Model, d.Manufacturer
		a.Services = append(a.Services, d.Services...)
	}

	if ctx.Err() == nil && allowed() {
		responses, n, err := e.ask.search(ctx, ssdp.Options{Interface: info.Interface, Allowed: allowed})
		sent += n
		if n > 0 {
			e.trace("ssdp", "detail", n, "SSDP M-SEARCH → 239.255.255.250:1900  looked for UPnP devices for 3 s")
		}
		if err != nil {
			e.log.Debug("ssdp search stopped", "err", err)
		} else {
			e.trace("ssdp", "ok", 0, "UPnP: %d device(s) answered.", len(responses))
		}

		// Fetch descriptions one at a time at the probe rate, only from
		// devices we haven't asked recently.
		var targets []net.IP
		locations := map[string]string{}
		for ip, r := range responses {
			if !inSubnet(ip) || r.Location == "" {
				continue
			}
			if at, ok := e.described[r.Location]; ok && time.Since(at) < describeTTL {
				if prev := e.upnp[ip]; prev != nil {
					merge(get(ip), prev)
				}
				continue
			}
			locations[ip] = r.Location
			targets = append(targets, net.ParseIP(ip))
		}
		sort.Slice(targets, func(i, j int) bool { return targets[i].String() < targets[j].String() })
		sent += discovery.Trickle(ctx, targets, e.cfg.ProbeRate, nil, func(ip net.IP) {
			if !allowed() {
				return
			}
			loc := locations[ip.String()]
			e.described[loc] = time.Now()
			e.trace("upnp", "detail", 1, "HTTP GET %s  reading the device's own description", loc)
			d, err := e.ask.describe(ctx, loc, ip)
			if err != nil {
				e.log.Debug("upnp description failed", "ip", ip, "err", err)
				e.trace("upnp", "warn", 0, "%s: no usable description (%v)", ip, err)
				return
			}
			e.trace("upnp", "ok", 0, "%s says it is %q, %s %s", ip, d.FriendlyName, d.Manufacturer, d.ModelName)
			a := &announcement{Name: d.FriendlyName, Manufacturer: d.Manufacturer, Model: d.ModelName}
			if a.Model == "" {
				a.Model = d.ModelNumber
			}
			if d.DeviceType != "" {
				a.Services = []string{"upnp:" + d.DeviceType}
			}
			e.upnp[ip.String()] = a
			if d.WAN != nil {
				e.wan[loc] = d.WAN
			} else {
				delete(e.wan, loc)
			}
			merge(get(ip.String()), a)
		}, nil)

		// If the router describes its internet connection, ask it once
		// per pass which public address it has upstream.
		if gw := responses[info.Gateway.String()]; gw != nil && gw.Location != "" {
			if wan := e.wan[gw.Location]; wan != nil && ctx.Err() == nil && allowed() {
				sent += e.askPublicIP(ctx, info, *wan)
			}
		}
	}

	e.announceMu.Lock()
	for ip, a := range found {
		sort.Strings(a.Services)
		e.announced[ip] = a
	}
	e.announceMu.Unlock()
	if len(found) > 0 {
		e.log.Info("devices described themselves", "count", len(found), "packets", sent)
	}
	return sent
}

// merge fills empty fields of dst from src and adds src's services.
func merge(dst, src *announcement) {
	if dst.Hostname == "" {
		dst.Hostname = src.Hostname
	}
	if dst.Name == "" {
		dst.Name = src.Name
	}
	if dst.Model == "" {
		dst.Model = src.Model
	}
	if dst.Manufacturer == "" {
		dst.Manufacturer = src.Manufacturer
	}
	seen := map[string]bool{}
	for _, s := range dst.Services {
		seen[s] = true
	}
	for _, s := range src.Services {
		if !seen[s] {
			dst.Services = append(dst.Services, s)
		}
	}
}

func (e *Engine) announcementFor(ip string) *announcement {
	e.announceMu.Lock()
	defer e.announceMu.Unlock()
	return e.announced[ip]
}
