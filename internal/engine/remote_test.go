package engine

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/SudoCod/nodex/internal/conns"
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/store"
)

func TestRecordRemoteHosts(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := testEngine(Config{})
	e.store = st
	info := announceInfo() // 203.0.113.0/24, this computer is .1
	n, _, _ := st.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "fp", Subnet: info.Subnet(), GatewayIP: info.Gateway.String()}, time.Now())

	c := func(remote string, rport, lport int) conns.Conn {
		return conns.Conn{Local: info.IP, LocalPort: lport, Remote: net.ParseIP(remote), RemotePort: rport}
	}
	e.conns = func(context.Context) ([]conns.Conn, error) {
		return []conns.Conn{
			c("198.51.100.20", 443, 52000),
			c("198.51.100.20", 443, 52001),
			c("198.51.100.20", 80, 52002),
			c("192.0.2.9", 52003, 22),     // inbound SSH
			c("203.0.113.40", 445, 52004), // on this network: a device, not a remote host
			c("fe80::1", 443, 52005),
		}, nil
	}

	// Beyond the gateway passive: recorded without any lookups (ReverseDNS would hit
	// the real resolver, so a lookup here would show up as a name).
	n.Mode = policy.ModePassive
	n.UpstreamMode = policy.UpstreamPassive
	now := time.Now()
	e.recordRemoteHosts(ctx, n, info, now)
	hosts, _ := st.ListRemoteHosts(ctx, n.ID, 10)
	if len(hosts) != 2 {
		t.Fatalf("got %+v", hosts)
	}
	byIP := map[string]store.RemoteHost{}
	for _, h := range hosts {
		byIP[h.IP] = h
	}
	if h := byIP["198.51.100.20"]; len(h.Services) != 2 || h.Services[0] != "443" || h.Services[1] != "80" || h.Hostname != "" {
		t.Errorf("outbound host: %+v", h)
	}
	if h := byIP["192.0.2.9"]; len(h.Services) != 1 || h.Services[0] != "in:22" {
		t.Errorf("inbound host: %+v", h)
	}

	// Beyond the gateway active: names come from the (here pre-filled) cache.
	e.names["198.51.100.20"] = hostname{name: "www.example.com", at: now}
	e.names["192.0.2.9"] = hostname{name: "", at: now}
	n.UpstreamMode = policy.UpstreamActive
	e.recordRemoteHosts(ctx, n, info, now.Add(time.Minute))
	hosts, _ = st.ListRemoteHosts(ctx, n.ID, 10)
	for _, h := range hosts {
		if h.IP == "198.51.100.20" && (h.Hostname != "www.example.com" || h.SeenCount != 2) {
			t.Errorf("named host: %+v", h)
		}
	}
}

func TestRemoteHostsOffByDefault(t *testing.T) {
	e := testEngine(Config{})
	if e.recordingConnections() || e.Status().RecordConnections {
		t.Error("recording remote hosts must be off unless the user turns it on")
	}
}
