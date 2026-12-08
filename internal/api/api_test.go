package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/SudoCod/nodex/internal/asn"
	"github.com/SudoCod/nodex/internal/engine"
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/store"
)

func newServer(t *testing.T) *Server {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := engine.NewHub()
	eng := engine.New(engine.Config{}, st, nil, hub, log)
	ui := fstest.MapFS{"index.html": {Data: []byte("ok")}}
	return New(st, eng, hub, ui, true, log)
}

func do(s *Server, method, url, host string, header map[string]string) int {
	req := httptest.NewRequest(method, url, nil)
	req.Host = host
	for k, v := range header {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec.Code
}

func TestHostCheck(t *testing.T) {
	s := newServer(t)
	for host, want := range map[string]int{
		"127.0.0.1:7878":    http.StatusOK,
		"localhost:7878":    http.StatusOK,
		"[::1]:7878":        http.StatusOK,
		"evil.example:7878": http.StatusForbidden,
		"192.168.1.5:7878":  http.StatusForbidden,
	} {
		if got := do(s, "GET", "/api/networks", host, nil); got != want {
			t.Errorf("host %s: got %d, want %d", host, got, want)
		}
	}
}

func TestMutationsNeedHeader(t *testing.T) {
	s := newServer(t)
	if got := do(s, "POST", "/api/scan", "127.0.0.1:7878", nil); got != http.StatusForbidden {
		t.Errorf("without header: got %d", got)
	}
	if got := do(s, "POST", "/api/scan", "127.0.0.1:7878", map[string]string{"X-Nodex": "1"}); got != http.StatusAccepted {
		t.Errorf("with header: got %d", got)
	}
}

func TestNotFound(t *testing.T) {
	s := newServer(t)
	if got := do(s, "GET", "/api/networks/42", "localhost", nil); got != http.StatusNotFound {
		t.Errorf("got %d", got)
	}
	if got := do(s, "GET", "/api/networks/abc", "localhost", nil); got != http.StatusBadRequest {
		t.Errorf("got %d", got)
	}
}

func TestGraph(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	n, _, err := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", SSID: "Home", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	_, _, _ = s.store.UpsertDevice(ctx, n.ID, store.DeviceObservation{MAC: "00:11:22:33:44:55", IP: "10.0.0.1", IsGateway: true}, time.Now())
	_, _, _ = s.store.UpsertDevice(ctx, n.ID, store.DeviceObservation{MAC: "00:11:22:33:44:66", IP: "10.0.0.2", IsSelf: true}, time.Now())

	req := httptest.NewRequest("GET", "/api/graph", nil)
	req.Host = "localhost"
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	var body struct {
		Networks []struct {
			Name    string `json:"name"`
			Devices []struct {
				IP         string `json:"ip"`
				Type       string `json:"type"`
				Connection string `json:"connection"`
				TypeLabel  string `json:"type_label"`
			} `json:"devices"`
		} `json:"networks"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err, rec.Body.String())
	}
	if len(body.Networks) != 1 || len(body.Networks[0].Devices) != 2 {
		t.Fatalf("unexpected graph: %s", rec.Body.String())
	}
	gw, self := body.Networks[0].Devices[0], body.Networks[0].Devices[1]
	if gw.Type != "router" || gw.Connection != "uplink" || gw.TypeLabel != "Router" {
		t.Errorf("gateway: %+v", gw)
	}
	if self.Type != "laptop" || self.Connection != "wifi" {
		t.Errorf("self: %+v", self)
	}
}

func send(s *Server, method, url, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, url, strings.NewReader(body))
	req.Host = "localhost"
	req.Header.Set("X-Nodex", "1")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	return rec
}

func TestConsentFlow(t *testing.T) {
	s := newServer(t)

	if rec := send(s, "GET", "/api/consent", ""); !strings.Contains(rec.Body.String(), `"accepted":false`) {
		t.Fatalf("fresh install should not be accepted: %s", rec.Body.String())
	}
	if rec := send(s, "POST", "/api/consent", `{"version":"`+policy.Version+`","terms":true,"authorized_use":false,"privacy":true}`); rec.Code != http.StatusBadRequest {
		t.Errorf("partial acceptance: got %d", rec.Code)
	}
	if rec := send(s, "POST", "/api/consent", `{"version":"old","terms":true,"authorized_use":true,"privacy":true}`); rec.Code != http.StatusConflict {
		t.Errorf("stale version: got %d", rec.Code)
	}
	rec := send(s, "POST", "/api/consent", `{"version":"`+policy.Version+`","terms":true,"authorized_use":true,"privacy":true}`)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"accepted":true`) || !s.engine.Status().AgreementAccepted {
		t.Fatalf("accept: %d %s", rec.Code, rec.Body.String())
	}

	rec = send(s, "DELETE", "/api/consent", "")
	if !strings.Contains(rec.Body.String(), `"accepted":false`) || s.engine.Status().AgreementAccepted {
		t.Fatalf("withdraw: %s", rec.Body.String())
	}
}

func TestSetMode(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	n, _, _ := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	_, _, _ = s.store.UpsertDevice(ctx, n.ID, store.DeviceObservation{MAC: "00:11:22:33:44:55", IP: "10.0.0.2"}, time.Now())
	url := "/api/networks/" + strconv.FormatInt(n.ID, 10) + "/mode"

	if rec := send(s, "PUT", url, `{"mode":"passive"}`); rec.Code != http.StatusForbidden {
		t.Errorf("before agreement: got %d", rec.Code)
	}
	s.engine.SetAgreement(true)

	if rec := send(s, "PUT", url, `{"mode":"active"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("active without authorization: got %d", rec.Code)
	}
	if rec := send(s, "PUT", url, `{"mode":"loud"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid mode: got %d", rec.Code)
	}
	if rec := send(s, "PUT", url, `{"mode":"active","authorized":true}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"authorized":true`) {
		t.Errorf("active: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send(s, "PUT", url, `{"mode":"passive","authorized":true}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"authorized":false`) {
		t.Errorf("passive should clear authorization: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send(s, "PUT", url, `{"mode":"ignored"}`); rec.Code != http.StatusOK {
		t.Errorf("ignored: %d", rec.Code)
	}
	if devs, _ := s.store.ListDevices(ctx, n.ID); len(devs) != 0 {
		t.Errorf("not monitored should delete stored devices, %d left", len(devs))
	}
	if events, _ := s.store.ListEvents(ctx, n.ID, 10); len(events) != 3 {
		t.Errorf("each mode change should be recorded, got %d events", len(events))
	}

	if rec := send(s, "DELETE", "/api/networks/"+strconv.FormatInt(n.ID, 10), ""); rec.Code != http.StatusNoContent {
		t.Errorf("forget: %d", rec.Code)
	}
	if _, err := s.store.GetNetwork(ctx, n.ID); err != store.ErrNotFound {
		t.Errorf("network should be gone, got %v", err)
	}
}

func TestForcedPassiveRefusesActive(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	hub := engine.NewHub()
	eng := engine.New(engine.Config{Passive: true}, st, nil, hub, log)
	s := New(st, eng, hub, fstest.MapFS{}, true, log)
	eng.SetAgreement(true)
	n, _, _ := st.UpsertNetwork(t.Context(), store.NetworkObservation{Fingerprint: "f", Subnet: "x", GatewayIP: "y"}, time.Now())
	rec := send(s, "PUT", "/api/networks/"+strconv.FormatInt(n.ID, 10)+"/mode", `{"mode":"active","authorized":true}`)
	if rec.Code != http.StatusConflict {
		t.Errorf("got %d, want 409", rec.Code)
	}
}

func TestRecordConnections(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	n, _, _ := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	const url = "/api/settings/record-connections"

	if rec := send(s, "PUT", url, `{"enabled":true}`); rec.Code != http.StatusForbidden {
		t.Errorf("before agreement: got %d", rec.Code)
	}
	s.engine.SetAgreement(true)
	if rec := send(s, "PUT", url, `{"enabled":true}`); rec.Code != http.StatusOK || !s.engine.Status().RecordConnections {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	if v, _, _ := s.store.Setting(ctx, engine.RecordConnectionsKey); v != "1" {
		t.Errorf("setting not stored: %q", v)
	}

	_ = s.store.UpsertRemoteHost(ctx, n.ID, "198.51.100.20", "www.example.com", []string{"443"}, time.Now())
	rec := send(s, "GET", "/api/networks/"+strconv.FormatInt(n.ID, 10)+"/remote-hosts", "")
	var hosts []store.RemoteHost
	if err := json.Unmarshal(rec.Body.Bytes(), &hosts); err != nil || len(hosts) != 1 || hosts[0].Hostname != "www.example.com" {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	if rec := send(s, "GET", "/api/networks/999/remote-hosts", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown network: %d", rec.Code)
	}

	// Turning it off forgets everything recorded.
	if rec := send(s, "PUT", url, `{"enabled":false}`); rec.Code != http.StatusOK || s.engine.Status().RecordConnections {
		t.Fatalf("disable: %d", rec.Code)
	}
	if hosts, _ := s.store.ListRemoteHosts(ctx, n.ID, 10); len(hosts) != 0 {
		t.Errorf("disabling kept %d hosts", len(hosts))
	}
	if rec := send(s, "PUT", url, `not json`); rec.Code != http.StatusBadRequest {
		t.Errorf("bad body: %d", rec.Code)
	}
}

func TestAllowHosts(t *testing.T) {
	s := newServer(t)
	s.AllowHosts(net.ParseIP("100.64.0.7"), net.ParseIP("fd7a:115c:a1e0::7"))
	for host, want := range map[string]int{
		"127.0.0.1:7878":              http.StatusOK,
		"100.64.0.7:7878":             http.StatusOK,
		"[fd7a:115c:a1e0::7]:7878":    http.StatusOK,
		"100.64.0.8:7878":             http.StatusForbidden,
		"rebind.example:7878":         http.StatusForbidden,
		"100.64.0.7.nip.example:7878": http.StatusForbidden,
	} {
		if got := do(s, "GET", "/api/networks", host, nil); got != want {
			t.Errorf("host %s: got %d, want %d", host, got, want)
		}
	}
}

func TestGetPath(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	n, _, _ := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	_ = s.store.SavePath(ctx, n.ID, store.Path{Target: "198.51.100.53", At: time.Now(), Hops: []store.PathHop{{Hop: 1, IP: "10.0.0.1"}}})
	rec := send(s, "GET", "/api/networks/"+strconv.FormatInt(n.ID, 10)+"/path", "")
	var p store.Path
	if err := json.Unmarshal(rec.Body.Bytes(), &p); err != nil || p.Target != "198.51.100.53" || len(p.Hops) != 1 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := send(s, "GET", "/api/networks/999/path", ""); rec.Code != http.StatusNotFound {
		t.Errorf("unknown network: %d", rec.Code)
	}
}

func TestOwnersAreAdded(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	db, err := asn.FromTSV(strings.NewReader("198.51.100.0\t198.51.100.255\t64500\tGB\tEXAMPLE-NET Example Networks\n"))
	if err != nil {
		t.Fatal(err)
	}
	s.SetOwners(db)
	n, _, _ := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	_, _ = s.store.SetPublicIP(ctx, n.ID, "198.51.100.7", "", time.Now())
	_ = s.store.SavePath(ctx, n.ID, store.Path{Target: "198.51.100.53", At: time.Now(), Hops: []store.PathHop{{Hop: 1, IP: "10.0.0.1"}, {Hop: 2, IP: "198.51.100.1"}}})
	_ = s.store.UpsertRemoteHost(ctx, n.ID, "198.51.100.20", "", []string{"443"}, time.Now())
	id := strconv.FormatInt(n.ID, 10)

	var g struct {
		Networks []NetworkView `json:"networks"`
	}
	if err := json.Unmarshal(send(s, "GET", "/api/graph", "").Body.Bytes(), &g); err != nil || len(g.Networks) != 1 {
		t.Fatal(err)
	}
	if o := g.Networks[0].PublicOwner; o == nil || o.ASN != 64500 {
		t.Errorf("public owner: %+v", o)
	}
	var p store.Path
	_ = json.Unmarshal(send(s, "GET", "/api/networks/"+id+"/path", "").Body.Bytes(), &p)
	if len(p.Hops) != 2 || p.Hops[0].Owner != nil || p.Hops[1].Owner == nil || p.Hops[1].Owner.Name != "EXAMPLE-NET Example Networks" {
		t.Errorf("hops: %+v", p.Hops)
	}
	var hosts []store.RemoteHost
	_ = json.Unmarshal(send(s, "GET", "/api/networks/"+id+"/remote-hosts", "").Body.Bytes(), &hosts)
	if len(hosts) != 1 || hosts[0].Owner == nil || hosts[0].Owner.Country != "GB" {
		t.Errorf("hosts: %+v", hosts)
	}
}

func TestRemoteNetworks(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	db, _ := asn.FromTSV(strings.NewReader(
		"198.51.100.0\t198.51.100.255\t64500\tGB\tEXAMPLE-ISP Example ISP\n" +
			"203.0.113.0\t203.0.113.127\t64501\tUS\tEXAMPLE-CLOUD - Example Cloud, Inc.\n" +
			"203.0.113.128\t203.0.113.255\t64502\tUS\tEXAMPLE-CLOUD-PLATFORM - Example Cloud Inc\n"))
	s.SetOwners(db)
	n, _, _ := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	_, _ = s.store.SetPublicIP(ctx, n.ID, "198.51.100.7", "", time.Now())
	_ = s.store.SavePath(ctx, n.ID, store.Path{Target: "203.0.113.53", Reached: true, At: time.Now(), Hops: []store.PathHop{
		{Hop: 1, IP: "10.0.0.1"}, {Hop: 2, IP: "100.64.0.1"}, {Hop: 3, IP: "198.51.100.1", RTTms: 4}, {Hop: 4, IP: "203.0.113.53", RTTms: 9},
	}})
	_ = s.store.UpsertRemoteHost(ctx, n.ID, "203.0.113.20", "lhr48s27-in-f14.1e100.net", []string{"443"}, time.Now())
	_ = s.store.UpsertRemoteHost(ctx, n.ID, "192.0.2.9", "", []string{"443"}, time.Now().Add(-time.Hour))
	_ = s.store.UpsertRemoteHost(ctx, n.ID, "203.0.113.200", "", []string{"443"}, time.Now()) // the same company's other network

	_ = s.store.SaveRoute(ctx, n.ID, store.Route{Dest: "203.0.113.20", Reached: true, At: time.Now(), Hops: []store.PathHop{
		{Hop: 1, IP: "10.0.0.1"}, {Hop: 2}, {Hop: 3, IP: "198.51.100.9", RTTms: 6}, {Hop: 4, IP: "203.0.113.20"},
	}})
	_ = s.store.SetRouterName(ctx, n.ID, "198.51.100.9", "ae1.cr1.lhr2.example.net", time.Now())

	rec := send(s, "GET", "/api/remote-networks", "")
	var m RemoteMap
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	groups := m.Networks
	gw := "gateway:" + strconv.FormatInt(n.ID, 10)
	want := map[[2]string]bool{{gw, "198.51.100.9"}: true, {"198.51.100.9", "203.0.113.20"}: true}
	for _, l := range m.Links {
		delete(want, [2]string{l.From, l.To})
	}
	if len(want) != 0 {
		t.Errorf("missing links %v in %+v", want, m.Links)
	}
	byKey := map[string]RemoteNetworkView{}
	for _, g := range groups {
		byKey[g.Key] = g
	}
	isp := byKey["org:example isp"]
	// Public address, the private provider hop (CGNAT), the public hop and
	// the learned router; not the gateway.
	if len(isp.Hosts) != 4 || isp.Hosts[0].Hop != 2 || isp.Hosts[1].Hop != 3 {
		t.Fatalf("provider group: %+v", isp.Hosts)
	}
	for _, h := range isp.Hosts {
		if h.IP == "198.51.100.9" && (h.Place == nil || h.Place.City != "London") {
			t.Errorf("learned router not placed from its name: %+v", h)
		}
	}
	// Both of the company's networks share one platform.
	cloud := byKey["org:example cloud"]
	if len(cloud.Hosts) != 3 || len(cloud.Networks) != 2 || cloud.Company != "Example Cloud, Inc." {
		t.Fatalf("cloud group: %+v", cloud)
	}
	for _, h := range cloud.Hosts {
		if h.IP == "203.0.113.200" && (h.Network == nil || h.Network.ASN != 64502) {
			t.Errorf("host keeps its own network: %+v", h.Network)
		}
	}
	var web RemoteHostView
	for _, h := range cloud.Hosts {
		if h.IP == "203.0.113.20" {
			web = h
		}
	}
	if web.Product != "Google front end" || web.Place == nil || web.Place.City != "London" || !web.Online || len(web.Route) != 1 {
		t.Errorf("identified host: %+v", web)
	}
	if u := byKey["unknown"]; len(u.Hosts) != 1 || u.Hosts[0].Online {
		t.Errorf("unknown group: %+v", u.Hosts)
	}
}

func TestSetUpstreamMode(t *testing.T) {
	s := newServer(t)
	ctx := t.Context()
	n, _, _ := s.store.UpsertNetwork(ctx, store.NetworkObservation{Fingerprint: "f", Subnet: "10.0.0.0/24", GatewayIP: "10.0.0.1"}, time.Now())
	id := strconv.FormatInt(n.ID, 10)
	url := "/api/networks/" + id + "/upstream-mode"

	if got, _ := s.store.GetNetwork(ctx, n.ID); got.UpstreamMode != "passive" {
		t.Fatalf("new networks must start passive beyond the gateway, got %q", got.UpstreamMode)
	}
	if rec := send(s, "PUT", url, `{"mode":"active","acknowledged":true}`); rec.Code != http.StatusForbidden {
		t.Errorf("before agreement: %d", rec.Code)
	}
	s.engine.SetAgreement(true)
	if rec := send(s, "PUT", url, `{"mode":"active","acknowledged":true}`); rec.Code != http.StatusConflict {
		t.Errorf("undecided local network: %d", rec.Code)
	}
	send(s, "PUT", "/api/networks/"+id+"/mode", `{"mode":"passive"}`)
	if rec := send(s, "PUT", url, `{"mode":"active"}`); rec.Code != http.StatusBadRequest {
		t.Errorf("without acknowledgement: %d", rec.Code)
	}
	if rec := send(s, "PUT", url, `{"mode":"loud","acknowledged":true}`); rec.Code != http.StatusBadRequest {
		t.Errorf("invalid mode: %d", rec.Code)
	}
	// A passive local network may still be active beyond the gateway.
	if rec := send(s, "PUT", url, `{"mode":"active","acknowledged":true}`); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"upstream_mode":"active"`) {
		t.Errorf("active: %d %s", rec.Code, rec.Body.String())
	}
	// Not monitoring the network turns it off.
	send(s, "PUT", "/api/networks/"+id+"/mode", `{"mode":"ignored"}`)
	if got, _ := s.store.GetNetwork(ctx, n.ID); got.UpstreamMode != "passive" {
		t.Errorf("ignored network still active beyond the gateway")
	}
}
