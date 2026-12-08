package engine

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/ssdp"
	"github.com/SudoCod/nodex/internal/store"
)

func TestAskDevicesLearnsPublicIP(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	e := testEngine(Config{ProbeRate: 10})
	e.store = st
	info := announceInfo()
	n, _, err := st.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "fp", Subnet: info.Subnet(), GatewayIP: info.Gateway.String()}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive
	e.status.CurrentNetworkID = n.ID

	loc := "http://203.0.113.254:5000/rootDesc.xml"
	e.ask.search = func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error) {
		return map[string]*ssdp.Response{"203.0.113.254": {IP: "203.0.113.254", Location: loc}}, 1, nil
	}
	e.ask.describe = func(context.Context, string, net.IP) (*ssdp.Description, error) {
		return &ssdp.Description{FriendlyName: "Example Router", DeviceType: "InternetGatewayDevice",
			WAN: &ssdp.WANService{Type: "urn:schemas-upnp-org:service:WANIPConnection:1", ControlURL: "http://203.0.113.254:5000/ctl/IPConn"}}, nil
	}
	answer := "198.51.100.20"
	asked := 0
	e.ask.externalIP = func(_ context.Context, wan ssdp.WANService, ip net.IP) (net.IP, error) {
		asked++
		if !ip.Equal(info.Gateway) {
			t.Errorf("asked %s, not the gateway", ip)
		}
		return net.ParseIP(answer), nil
	}

	// 1 SSDP search + 1 description + 1 SOAP request.
	if sent := e.askDevices(ctx, info); sent != 3 || asked != 1 {
		t.Fatalf("sent %d, asked %d", sent, asked)
	}
	got, _ := st.GetNetwork(ctx, n.ID)
	if got.PublicIP != "198.51.100.20" || got.NAT != "" {
		t.Errorf("first pass: %+v", got)
	}

	// Next pass: the description is cached but the router is asked again,
	// and a change is recorded as an event.
	answer = "100.72.1.9"
	if sent := e.askDevices(ctx, info); sent != 2 || asked != 2 {
		t.Fatalf("second pass sent %d, asked %d", sent, asked)
	}
	got, _ = st.GetNetwork(ctx, n.ID)
	if got.PublicIP != "100.72.1.9" || got.NAT != "carrier_nat" {
		t.Errorf("second pass: %+v", got)
	}
	events, _ := st.ListEvents(ctx, n.ID, 10)
	if len(events) != 1 || events[0].Kind != store.EventPublicIPChanged {
		t.Errorf("events: %+v", events)
	}
}

func TestAskDevicesDoesNotAskRouterWhenNotAllowed(t *testing.T) {
	e := testEngine(Config{ProbeRate: 10})
	info := announceInfo()
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive
	e.ask.search = func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error) {
		return map[string]*ssdp.Response{"203.0.113.254": {IP: "203.0.113.254", Location: "http://203.0.113.254/d.xml"}}, 1, nil
	}
	e.ask.describe = func(context.Context, string, net.IP) (*ssdp.Description, error) {
		e.SetNetworkMode(0, policy.ModePassive) // user switches to passive mid-pass
		return &ssdp.Description{FriendlyName: "Example Router",
			WAN: &ssdp.WANService{Type: "urn:schemas-upnp-org:service:WANIPConnection:1", ControlURL: "http://203.0.113.254/ctl"}}, nil
	}
	// testEngine's externalIP panics if called.
	e.askDevices(context.Background(), info)
}
