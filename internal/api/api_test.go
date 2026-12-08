package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"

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
