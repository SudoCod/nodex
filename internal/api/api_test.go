package api

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/SudoCod/nodex/internal/engine"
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
