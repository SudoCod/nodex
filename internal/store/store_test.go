package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestNetworkUpsert(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	obs := NetworkObservation{Fingerprint: "abc", SSID: "Home", Subnet: "192.168.1.0/24", GatewayIP: "192.168.1.1", GatewayMAC: "a0:b1:c2:d3:e4:f5"}

	n, isNew, err := s.UpsertNetwork(ctx, obs, time.UnixMilli(1000))
	if err != nil || !isNew || n.Name != "Home" || n.ScanCount != 1 {
		t.Fatalf("first upsert: %+v new=%v err=%v", n, isNew, err)
	}

	obs.GatewayMAC = "" // a later scan that missed the gateway MAC must not erase it
	n2, isNew, err := s.UpsertNetwork(ctx, obs, time.UnixMilli(2000))
	if err != nil || isNew || n2.ID != n.ID || n2.ScanCount != 2 || n2.GatewayMAC != "a0:b1:c2:d3:e4:f5" {
		t.Fatalf("second upsert: %+v new=%v err=%v", n2, isNew, err)
	}
	if !n2.FirstSeen.Equal(time.UnixMilli(1000)) || !n2.LastSeen.Equal(time.UnixMilli(2000)) {
		t.Errorf("timestamps: %v %v", n2.FirstSeen, n2.LastSeen)
	}

	if err := s.RenameNetwork(ctx, n.ID, "My flat"); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListNetworks(ctx)
	if err != nil || len(list) != 1 || list[0].Name != "My flat" {
		t.Fatalf("list: %+v err=%v", list, err)
	}
}

func TestDeviceUpsert(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, err := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "abc", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	d, ch, err := s.UpsertDevice(ctx, n.ID, DeviceObservation{MAC: "00:11:22:33:44:55", IP: "10.0.0.20", Hostname: "printer", Vendor: "Acme"}, time.Now())
	if err != nil || !ch.New || d.Hostname != "printer" {
		t.Fatalf("insert: %+v %+v %v", d, ch, err)
	}

	d, ch, err = s.UpsertDevice(ctx, n.ID, DeviceObservation{MAC: "00:11:22:33:44:55", IP: "10.0.0.21"}, time.Now())
	if err != nil || ch.New || ch.OldIP != "10.0.0.20" || d.IP != "10.0.0.21" || d.Hostname != "printer" || d.Vendor != "Acme" || d.SeenCount != 2 {
		t.Fatalf("update: %+v %+v %v", d, ch, err)
	}

	_, _, _ = s.UpsertDevice(ctx, n.ID, DeviceObservation{MAC: "00:11:22:33:44:66", IP: "10.0.0.3"}, time.Now())
	devices, err := s.ListDevices(ctx, n.ID)
	if err != nil || len(devices) != 2 || devices[0].IP != "10.0.0.3" {
		t.Fatalf("list should be sorted numerically by IP: %+v %v", devices, err)
	}

	if _, err := s.AddEvent(ctx, Event{NetworkID: n.ID, DeviceID: &d.ID, Kind: EventDeviceNew, Detail: "x", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	events, err := s.ListEvents(ctx, n.ID, 10)
	if err != nil || len(events) != 1 || *events[0].DeviceID != d.ID {
		t.Fatalf("events: %+v %v", events, err)
	}
}

func TestReopenKeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.UpsertNetwork(context.Background(), NetworkObservation{Fingerprint: "abc", Subnet: "x", GatewayIP: "y"}, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s, err = Open(path) // migrations must not re-run
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	list, _ := s.ListNetworks(context.Background())
	if len(list) != 1 {
		t.Fatalf("expected 1 network after reopen, got %d", len(list))
	}
}

func TestNetworkNamedAfterSSIDOnceKnown(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	obs := NetworkObservation{Fingerprint: "abc", Subnet: "192.168.1.0/24", GatewayIP: "192.168.1.1"}
	n, _, _ := s.UpsertNetwork(ctx, obs, time.Now())
	if n.Name != "192.168.1.0/24" {
		t.Fatalf("name = %q", n.Name)
	}
	obs.SSID = "Home"
	n, _, _ = s.UpsertNetwork(ctx, obs, time.Now())
	if n.Name != "Home" {
		t.Fatalf("name should adopt the SSID, got %q", n.Name)
	}
	_ = s.RenameNetwork(ctx, n.ID, "Flat")
	obs.SSID = "Other"
	n, _, _ = s.UpsertNetwork(ctx, obs, time.Now())
	if n.Name != "Flat" {
		t.Fatalf("user-chosen names must be kept, got %q", n.Name)
	}
}

func TestModesSettingsAndDeletion(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, _ := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "abc", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	if n.Mode != "" || n.Authorized || !n.ModeSetAt.IsZero() {
		t.Fatalf("new network should be undecided: %+v", n)
	}
	at := time.UnixMilli(5000)
	if err := s.SetNetworkMode(ctx, n.ID, "active", true, at); err != nil {
		t.Fatal(err)
	}
	n, _ = s.GetNetwork(ctx, n.ID)
	if n.Mode != "active" || !n.Authorized || !n.ModeSetAt.Equal(at) {
		t.Fatalf("mode not stored: %+v", n)
	}
	if err := s.SetNetworkMode(ctx, 999, "passive", false, at); err != ErrNotFound {
		t.Errorf("expected ErrNotFound, got %v", err)
	}

	if _, _, err := s.Setting(ctx, "agreement"); err != ErrNotFound {
		t.Errorf("expected missing setting, got %v", err)
	}
	_ = s.SetSetting(ctx, "agreement", "v1", at)
	_ = s.SetSetting(ctx, "agreement", "v2", at)
	if v, when, err := s.Setting(ctx, "agreement"); err != nil || v != "v2" || !when.Equal(at) {
		t.Errorf("setting = %q %v %v", v, when, err)
	}

	d, _, _ := s.UpsertDevice(ctx, n.ID, DeviceObservation{MAC: "00:11:22:33:44:55", IP: "10.0.0.2"}, time.Now())
	_, _ = s.AddEvent(ctx, Event{NetworkID: n.ID, DeviceID: &d.ID, Kind: "x", At: time.Now()})
	if err := s.DeleteDevices(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if devs, _ := s.ListDevices(ctx, n.ID); len(devs) != 0 {
		t.Errorf("devices not deleted: %v", devs)
	}
	if err := s.DeleteNetwork(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.ListNetworks(ctx); len(list) != 0 {
		t.Errorf("network not deleted")
	}
}

func TestAnnouncedDetailsAreKept(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, _ := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "abc", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	mac := "00:11:22:33:44:55"
	d, _, err := s.UpsertDevice(ctx, n.ID, DeviceObservation{MAC: mac, IP: "10.0.0.5", Name: "Living Room TV",
		Model: "Example TV", Manufacturer: "Example", Services: []string{"_airplay._tcp", "upnp:MediaRenderer"}}, time.Now())
	if err != nil || d.Name != "Living Room TV" || len(d.Services) != 2 {
		t.Fatalf("insert: %+v %v", d, err)
	}
	// A later refresh without announcements must not erase them.
	d, _, _ = s.UpsertDevice(ctx, n.ID, DeviceObservation{MAC: mac, IP: "10.0.0.5"}, time.Now())
	if d.Name != "Living Room TV" || d.Model != "Example TV" || d.Manufacturer != "Example" || len(d.Services) != 2 {
		t.Fatalf("details lost: %+v", d)
	}
	devs, _ := s.ListDevices(ctx, n.ID)
	if len(devs) != 1 || devs[0].Services[1] != "upnp:MediaRenderer" {
		t.Fatalf("list: %+v", devs)
	}
}

func TestPublicIP(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, err := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "abc", Subnet: "192.168.1.0/24", GatewayIP: "192.168.1.1"}, time.UnixMilli(1000))
	if err != nil {
		t.Fatal(err)
	}
	if old, err := s.SetPublicIP(ctx, n.ID, "203.0.113.7", "", time.UnixMilli(2000)); err != nil || old != "" {
		t.Fatalf("first: old %q, err %v", old, err)
	}
	if old, err := s.SetPublicIP(ctx, n.ID, "100.72.1.9", "carrier_nat", time.UnixMilli(3000)); err != nil || old != "203.0.113.7" {
		t.Fatalf("second: old %q, err %v", old, err)
	}
	got, _ := s.GetNetwork(ctx, n.ID)
	if got.PublicIP != "100.72.1.9" || got.NAT != "carrier_nat" || !got.PublicIPAt.Equal(time.UnixMilli(3000)) {
		t.Errorf("got %+v", got)
	}
	if err := s.ClearUpstream(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetNetwork(ctx, n.ID); got.PublicIP != "" || got.NAT != "" || !got.PublicIPAt.IsZero() {
		t.Errorf("not cleared: %+v", got)
	}
	if _, err := s.SetPublicIP(ctx, 999, "203.0.113.7", "", time.Now()); err != ErrNotFound {
		t.Errorf("unknown network: %v", err)
	}
}

func TestRemoteHosts(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, _ := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "a", Subnet: "192.168.1.0/24", GatewayIP: "192.168.1.1"}, time.UnixMilli(1000))
	m, _, _ := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "b", Subnet: "192.168.2.0/24", GatewayIP: "192.168.2.1"}, time.UnixMilli(1000))

	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.UpsertRemoteHost(ctx, n.ID, "203.0.113.77", "www.example.com", []string{"443"}, time.UnixMilli(2000)))
	must(s.UpsertRemoteHost(ctx, n.ID, "203.0.113.77", "", []string{"80", "443"}, time.UnixMilli(3000)))
	must(s.UpsertRemoteHost(ctx, n.ID, "198.51.100.5", "", []string{"in:22"}, time.UnixMilli(2500)))
	must(s.UpsertRemoteHost(ctx, m.ID, "203.0.113.77", "", []string{"443"}, time.UnixMilli(2000)))

	hosts, err := s.ListRemoteHosts(ctx, n.ID, 10)
	must(err)
	if len(hosts) != 2 {
		t.Fatalf("got %+v", hosts)
	}
	h := hosts[0]
	if h.IP != "203.0.113.77" || h.Hostname != "www.example.com" || h.SeenCount != 2 ||
		len(h.Services) != 2 || h.Services[0] != "443" || h.Services[1] != "80" || !h.LastSeen.Equal(time.UnixMilli(3000)) {
		t.Errorf("merged host: %+v", h)
	}

	// Pruning: drop hosts not seen since 2600, and keep at most 1 per network.
	must(s.PruneRemoteHosts(ctx, time.UnixMilli(2600), 1))
	if hosts, _ := s.ListRemoteHosts(ctx, n.ID, 10); len(hosts) != 1 || hosts[0].IP != "203.0.113.77" {
		t.Errorf("after prune: %+v", hosts)
	}
	if hosts, _ := s.ListRemoteHosts(ctx, m.ID, 10); len(hosts) != 0 {
		t.Errorf("stale host on other network kept: %+v", hosts)
	}

	// "Don't monitor" removes them, "Forget network" too (cascade).
	must(s.UpsertRemoteHost(ctx, m.ID, "203.0.113.77", "", nil, time.UnixMilli(4000)))
	must(s.DeleteDevices(ctx, n.ID))
	if hosts, _ := s.ListRemoteHosts(ctx, n.ID, 10); len(hosts) != 0 {
		t.Errorf("DeleteDevices kept remote hosts: %+v", hosts)
	}
	must(s.DeleteNetwork(ctx, m.ID))
	if hosts, _ := s.ListRemoteHosts(ctx, m.ID, 10); len(hosts) != 0 {
		t.Errorf("DeleteNetwork kept remote hosts: %+v", hosts)
	}
}

func TestPath(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, _ := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "a", Subnet: "192.168.1.0/24", GatewayIP: "192.168.1.1"}, time.UnixMilli(1000))
	if p, err := s.GetPath(ctx, n.ID); err != nil || p.Target != "" || len(p.Hops) != 0 {
		t.Fatalf("fresh: %+v %v", p, err)
	}
	p := Path{Target: "203.0.113.53", Reached: true, At: time.UnixMilli(2000), Hops: []PathHop{
		{Hop: 1, IP: "192.168.1.1", RTTms: 1.5}, {Hop: 2}, {Hop: 3, IP: "203.0.113.53", RTTms: 12},
	}}
	if err := s.SavePath(ctx, n.ID, p); err != nil {
		t.Fatal(err)
	}
	p.Hops = p.Hops[:1] // a later, shorter trace replaces the old one
	p.Reached = false
	if err := s.SavePath(ctx, n.ID, p); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetPath(ctx, n.ID)
	if got.Target != "203.0.113.53" || got.Reached || len(got.Hops) != 1 || got.Hops[0].RTTms != 1.5 || !got.At.Equal(time.UnixMilli(2000)) {
		t.Errorf("got %+v", got)
	}
	if err := s.ClearUpstream(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetPath(ctx, n.ID); got.Target != "" || len(got.Hops) != 0 {
		t.Errorf("not cleared: %+v", got)
	}
	if err := s.SavePath(ctx, 999, p); err != ErrNotFound {
		t.Errorf("unknown network: %v", err)
	}
}

func TestRoutes(t *testing.T) {
	ctx := context.Background()
	s := open(t)
	n, _, _ := s.UpsertNetwork(ctx, NetworkObservation{Fingerprint: "a", Subnet: "192.168.1.0/24", GatewayIP: "192.168.1.1"}, time.UnixMilli(1000))
	r := Route{Dest: "203.0.113.20", Reached: true, At: time.UnixMilli(2000), Hops: []PathHop{
		{Hop: 1, IP: "192.168.1.1"}, {Hop: 2}, {Hop: 3, IP: "198.51.100.1", RTTms: 5}, {Hop: 4, IP: "203.0.113.20", RTTms: 9},
	}}
	if err := s.SaveRoute(ctx, n.ID, r); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRoute(ctx, n.ID, Route{Dest: "203.0.113.21", At: time.UnixMilli(3000)}); err != nil {
		t.Fatal(err)
	}
	r.Hops = r.Hops[2:] // re-tracing replaces the old route
	if err := s.SaveRoute(ctx, n.ID, r); err != nil {
		t.Fatal(err)
	}
	routes, err := s.ListRoutes(ctx, n.ID)
	if err != nil || len(routes) != 2 || len(routes[0].Hops) != 2 || routes[0].Hops[0].IP != "198.51.100.1" || len(routes[1].Hops) != 0 {
		t.Fatalf("routes %+v %v", routes, err)
	}
	times, _ := s.RouteTimes(ctx, n.ID)
	if !times["203.0.113.21"].Equal(time.UnixMilli(3000)) {
		t.Errorf("times %v", times)
	}
	if err := s.SetRouterName(ctx, n.ID, "198.51.100.1", "ae1.cr1.lhr2.example.net", time.UnixMilli(4000)); err != nil {
		t.Fatal(err)
	}
	names, at, _ := s.RouterNames(ctx, n.ID)
	if names["198.51.100.1"] != "ae1.cr1.lhr2.example.net" || !at["198.51.100.1"].Equal(time.UnixMilli(4000)) {
		t.Errorf("names %v", names)
	}
	if err := s.ClearUpstream(ctx, n.ID); err != nil {
		t.Fatal(err)
	}
	if routes, _ := s.ListRoutes(ctx, n.ID); len(routes) != 0 {
		t.Errorf("not cleared: %+v", routes)
	}
	if names, _, _ := s.RouterNames(ctx, n.ID); len(names) != 0 {
		t.Errorf("names not cleared: %v", names)
	}
	_ = s.SaveRoute(ctx, n.ID, r)
	_ = s.DeleteNetwork(ctx, n.ID)
	if routes, _ := s.ListRoutes(ctx, n.ID); len(routes) != 0 {
		t.Errorf("not deleted with the network")
	}
}
