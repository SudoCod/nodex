package engine

import (
	"context"
	"net"
	"sort"
	"time"

	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/mdns"
	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/ssdp"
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
	browse   func(context.Context, mdns.Options) (map[string]*mdns.Device, int, error)
	search   func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error)
	describe func(context.Context, string, net.IP) (*ssdp.Description, error)
}

var defaultAnnouncers = announcers{browse: mdns.Browse, search: ssdp.Search, describe: ssdp.Describe}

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

	devices, sent, err := e.ask.browse(ctx, mdns.Options{Interface: info.Interface, Rate: e.cfg.ProbeRate, Allowed: allowed})
	if err != nil {
		e.log.Debug("mdns browse stopped", "err", err)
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
		if err != nil {
			e.log.Debug("ssdp search stopped", "err", err)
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
			d, err := e.ask.describe(ctx, loc, ip)
			if err != nil {
				e.log.Debug("upnp description failed", "ip", ip, "err", err)
				return
			}
			a := &announcement{Name: d.FriendlyName, Manufacturer: d.Manufacturer, Model: d.ModelName}
			if a.Model == "" {
				a.Model = d.ModelNumber
			}
			if d.DeviceType != "" {
				a.Services = []string{"upnp:" + d.DeviceType}
			}
			e.upnp[ip.String()] = a
			merge(get(ip.String()), a)
		}, nil)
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
