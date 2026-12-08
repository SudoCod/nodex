// Package api serves the Nodex REST API, live event stream and web UI.
package api

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SudoCod/nodex/internal/classify"
	"github.com/SudoCod/nodex/internal/engine"
	"github.com/SudoCod/nodex/internal/store"
)

// Server is the HTTP handler for Nodex.
type Server struct {
	store  *store.Store
	engine *engine.Engine
	hub    *engine.Hub
	log    *slog.Logger
	mux    *http.ServeMux
	// loopbackOnly restricts the Host header to loopback names, which
	// blocks DNS-rebinding attacks from web pages in the user's browser.
	loopbackOnly bool
}

// New creates the API server. ui is the static web UI to serve at "/".
func New(st *store.Store, eng *engine.Engine, hub *engine.Hub, ui fs.FS, loopbackOnly bool, log *slog.Logger) *Server {
	s := &Server{store: st, engine: eng, hub: hub, log: log, mux: http.NewServeMux(), loopbackOnly: loopbackOnly}

	s.mux.HandleFunc("GET /api/status", s.status)
	s.mux.HandleFunc("GET /api/graph", s.graph)
	s.mux.HandleFunc("GET /api/networks", s.listNetworks)
	s.mux.HandleFunc("GET /api/networks/{id}", s.getNetwork)
	s.mux.HandleFunc("PATCH /api/networks/{id}", s.renameNetwork)
	s.mux.HandleFunc("GET /api/networks/{id}/devices", s.listDevices)
	s.mux.HandleFunc("GET /api/networks/{id}/events", s.listEvents)
	s.mux.HandleFunc("POST /api/scan", s.scan)
	s.mux.HandleFunc("GET /api/stream", s.stream)
	s.mux.Handle("GET /", http.FileServerFS(ui))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.loopbackOnly && !isLoopbackHost(r.Host) {
		http.Error(w, "forbidden host", http.StatusForbidden)
		return
	}
	// State-changing requests must carry a custom header. Browsers only
	// send custom headers cross-origin after a CORS preflight, which this
	// server never approves, so other websites cannot trigger actions.
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("X-Nodex") == "" {
		http.Error(w, "missing X-Nodex header", http.StatusForbidden)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	s.mux.ServeHTTP(w, r)
}

func isLoopbackHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		s.log.Debug("write response", "err", err)
	}
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	s.log.Error("request failed", "err", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		http.Error(w, "invalid id", http.StatusBadRequest)
		return 0, false
	}
	return id, true
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, s.engine.Status())
}

func (s *Server) listNetworks(w http.ResponseWriter, r *http.Request) {
	networks, err := s.store.ListNetworks(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeJSON(w, networks)
}

func (s *Server) getNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, err := s.store.GetNetwork(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeJSON(w, n)
}

func (s *Server) renameNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" || len(name) > 100 {
		http.Error(w, "name must be 1-100 characters", http.StatusBadRequest)
		return
	}
	if err := s.store.RenameNetwork(r.Context(), id, name); err != nil {
		s.fail(w, err)
		return
	}
	s.getNetwork(w, r)
}

// DeviceView is a device with its classification.
type DeviceView struct {
	store.Device
	classify.Result
	TypeLabel string `json:"type_label"`
	// Online is true if the device was seen within the engine's online
	// window before the network's latest refresh.
	Online bool `json:"online"`
}

// NetworkView is a network with its devices.
type NetworkView struct {
	store.Network
	Devices []DeviceView `json:"devices"`
}

func (s *Server) devicesFor(r *http.Request, n store.Network) ([]DeviceView, error) {
	devices, err := s.store.ListDevices(r.Context(), n.ID)
	if err != nil {
		return nil, err
	}
	window := s.engine.OnlineWindow()
	views := make([]DeviceView, len(devices))
	for i, d := range devices {
		c := classify.Classify(classify.Input{
			Vendor:        d.Vendor,
			Hostname:      d.Hostname,
			RandomizedMAC: d.RandomizedMAC,
			IsGateway:     d.IsGateway,
			IsSelf:        d.IsSelf,
			SelfOnWiFi:    n.SSID != "",
		})
		views[i] = DeviceView{
			Device: d, Result: c, TypeLabel: classify.Label(c.Type),
			Online: n.LastSeen.Sub(d.LastSeen) <= window,
		}
	}
	return views, nil
}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	n, err := s.store.GetNetwork(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	devices, err := s.devicesFor(r, n)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeJSON(w, devices)
}

// graph returns every network with its classified devices, plus the
// engine status: everything the 3D view needs in one request.
func (s *Server) graph(w http.ResponseWriter, r *http.Request) {
	networks, err := s.store.ListNetworks(r.Context())
	if err != nil {
		s.fail(w, err)
		return
	}
	views := make([]NetworkView, len(networks))
	for i, n := range networks {
		devices, err := s.devicesFor(r, n)
		if err != nil {
			s.fail(w, err)
			return
		}
		views[i] = NetworkView{Network: n, Devices: devices}
	}
	s.writeJSON(w, struct {
		Status   engine.Status `json:"status"`
		Networks []NetworkView `json:"networks"`
	}{s.engine.Status(), views})
}

func (s *Server) listEvents(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	limit := 100
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 1000 {
		limit = v
	}
	events, err := s.store.ListEvents(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeJSON(w, events)
}

func (s *Server) scan(w http.ResponseWriter, r *http.Request) {
	s.engine.TriggerScan()
	w.WriteHeader(http.StatusAccepted)
}

// stream sends live updates as Server-Sent Events.
func (s *Server) stream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher.Flush()

	msgs, unsubscribe := s.hub.Subscribe()
	defer unsubscribe()
	keepalive := time.NewTicker(25 * time.Second)
	defer keepalive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-keepalive.C:
			if _, err := w.Write([]byte(": ping\n\n")); err != nil {
				return
			}
		case m, ok := <-msgs:
			if !ok {
				return
			}
			data, _ := json.Marshal(m)
			if _, err := w.Write([]byte("data: " + string(data) + "\n\n")); err != nil {
				return
			}
		}
		flusher.Flush()
	}
}
