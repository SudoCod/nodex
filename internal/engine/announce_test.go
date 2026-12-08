package engine

import (
	"context"
	"net"
	"testing"

	"github.com/SudoCod/nodex/internal/mdns"
	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/ssdp"
)

func announceInfo() *netinfo.Info {
	_, subnet, _ := net.ParseCIDR("203.0.113.0/24")
	return &netinfo.Info{Interface: "test0", IP: net.ParseIP("203.0.113.1").To4(), CIDR: subnet, Gateway: net.ParseIP("203.0.113.254")}
}

func TestAskDevicesMergesAnnouncements(t *testing.T) {
	e := testEngine(Config{ProbeRate: 10})
	info := announceInfo()
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive

	fetched := 0
	e.ask.browse = func(_ context.Context, o mdns.Options) (map[string]*mdns.Device, int, error) {
		if !o.Allowed() {
			t.Error("browse ran while not allowed")
		}
		return map[string]*mdns.Device{
			"203.0.113.10": {IP: "203.0.113.10", Hostname: "Living-Room", Name: "Living Room", Model: "AppleTV11,1", Services: []string{"_airplay._tcp"}},
			"198.51.100.9": {IP: "198.51.100.9", Name: "Elsewhere"}, // outside the subnet: ignored
		}, 2, nil
	}
	e.ask.search = func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error) {
		return map[string]*ssdp.Response{
			"203.0.113.20": {IP: "203.0.113.20", Location: "http://203.0.113.20:8080/desc.xml"},
			"203.0.113.30": {IP: "203.0.113.30"}, // no description URL
		}, 1, nil
	}
	e.ask.describe = func(_ context.Context, loc string, ip net.IP) (*ssdp.Description, error) {
		fetched++
		return &ssdp.Description{FriendlyName: "Bedroom TV", Manufacturer: "Example", ModelName: "Example TV", DeviceType: "MediaRenderer"}, nil
	}

	sent := e.askDevices(context.Background(), info)
	if sent != 4 || fetched != 1 {
		t.Errorf("sent %d (want 2 mDNS + 1 SSDP + 1 HTTP), fetched %d", sent, fetched)
	}
	if a := e.announcementFor("203.0.113.10"); a == nil || a.Model != "AppleTV11,1" || a.Name != "Living Room" {
		t.Errorf("mdns announcement: %+v", a)
	}
	if a := e.announcementFor("203.0.113.20"); a == nil || a.Name != "Bedroom TV" || len(a.Services) != 1 || a.Services[0] != "upnp:MediaRenderer" {
		t.Errorf("upnp announcement: %+v", a)
	}
	if e.announcementFor("198.51.100.9") != nil {
		t.Error("kept an announcement from outside the subnet")
	}

	// A second pass reuses the cached description instead of fetching again.
	if sent := e.askDevices(context.Background(), info); sent != 3 || fetched != 1 {
		t.Errorf("second pass sent %d, fetched %d times; want 3 and 1", sent, fetched)
	}
	if a := e.announcementFor("203.0.113.20"); a == nil || a.Name != "Bedroom TV" {
		t.Errorf("cached description lost: %+v", a)
	}
}

func TestAskDevicesRespectsPermission(t *testing.T) {
	for _, mode := range []string{policy.ModePending, policy.ModePassive, policy.ModeIgnored} {
		e := testEngine(Config{ProbeRate: 10})
		info := announceInfo()
		e.key = info.Key()
		e.status.AgreementAccepted = true
		e.status.CurrentMode = mode
		called := false
		e.ask.browse = func(context.Context, mdns.Options) (map[string]*mdns.Device, int, error) {
			called = true
			return nil, 0, nil
		}
		e.ask.search = func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error) {
			called = true
			return nil, 0, nil
		}
		if sent := e.askDevices(context.Background(), info); sent != 0 || called {
			t.Errorf("mode %q: sent %d packets (called=%v), want none", mode, sent, called)
		}
	}
}
