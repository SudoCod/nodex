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
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/store"

	"github.com/SudoCod/nodex/internal/asn"
	"github.com/SudoCod/nodex/internal/auth"
	"github.com/SudoCod/nodex/internal/upstream"
)

// Server is the HTTP handler for Nodex.
type Server struct {
	store  *store.Store
	engine *engine.Engine
	hub    *engine.Hub
	log    *slog.Logger
	mux    *http.ServeMux
	// loopbackOnly restricts the Host header to loopback names and the
	// addresses in extraHosts, which blocks DNS-rebinding attacks from web
	// pages in the user's browser.
	loopbackOnly bool
	extraHosts   []net.IP
	owners       *asn.DB // address-owner database; nil until set

	// Access token (see SetAuth); empty means no sign-in is required.
	token      string
	authAlways bool
	limiter    *auth.Limiter
}

// SetOwners sets the database used to say who owns public addresses.
func (s *Server) SetOwners(db *asn.DB) { s.owners = db }

func (s *Server) owner(ip string) *asn.Owner {
	return s.owners.Lookup(net.ParseIP(ip))
}

// statusView is the engine status with owners added to public addresses.
func (s *Server) statusView() engine.Status {
	st := s.engine.Status()
	if st.Upstream != nil {
		up := *st.Upstream // copy: the engine's value is shared
		up.Resolvers = make([]upstream.Resolver, len(st.Upstream.Resolvers))
		for i, r := range st.Upstream.Resolvers {
			r.Owner = s.owner(r.IP)
			up.Resolvers[i] = r
		}
		st.Upstream = &up
	}
	return st
}

// AllowHosts also accepts requests whose Host is one of ips, for example
// the Tailscale address the dashboard additionally listens on. Names are
// never accepted, so DNS rebinding stays blocked.
func (s *Server) AllowHosts(ips ...net.IP) {
	s.extraHosts = append(s.extraHosts, ips...)
}

// New creates the API server. ui is the static web UI to serve at "/".
func New(st *store.Store, eng *engine.Engine, hub *engine.Hub, ui fs.FS, loopbackOnly bool, log *slog.Logger) *Server {
	s := &Server{store: st, engine: eng, hub: hub, log: log, mux: http.NewServeMux(), loopbackOnly: loopbackOnly}

	s.mux.HandleFunc("POST /api/login", s.login)
	s.mux.HandleFunc("POST /api/logout", s.logout)
	s.mux.HandleFunc("GET /api/session", s.session)
	s.mux.HandleFunc("GET /api/status", s.status)
	s.mux.HandleFunc("GET /api/graph", s.graph)
	s.mux.HandleFunc("GET /api/activity", s.activity)
	s.mux.HandleFunc("GET /api/networks", s.listNetworks)
	s.mux.HandleFunc("GET /api/networks/{id}", s.getNetwork)
	s.mux.HandleFunc("PATCH /api/networks/{id}", s.renameNetwork)
	s.mux.HandleFunc("DELETE /api/networks/{id}", s.forgetNetwork)
	s.mux.HandleFunc("PUT /api/networks/{id}/mode", s.setMode)
	s.mux.HandleFunc("PUT /api/networks/{id}/upstream-mode", s.setUpstreamMode)
	s.mux.HandleFunc("GET /api/consent", s.getConsent)
	s.mux.HandleFunc("POST /api/consent", s.acceptConsent)
	s.mux.HandleFunc("DELETE /api/consent", s.withdrawConsent)
	s.mux.HandleFunc("GET /api/networks/{id}/devices", s.listDevices)
	s.mux.HandleFunc("GET /api/networks/{id}/events", s.listEvents)
	s.mux.HandleFunc("GET /api/networks/{id}/remote-hosts", s.listRemoteHosts)
	s.mux.HandleFunc("GET /api/networks/{id}/path", s.getPath)
	s.mux.HandleFunc("GET /api/remote-networks", s.remoteNetworks)
	s.mux.HandleFunc("PUT /api/settings/record-connections", s.setRecordConnections)
	s.mux.HandleFunc("POST /api/scan", s.scan)
	s.mux.HandleFunc("GET /api/stream", s.stream)
	s.mux.Handle("GET /", http.FileServerFS(ui))
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if s.loopbackOnly && !isLoopbackHost(r.Host) && !s.isExtraHost(r.Host) {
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
	w.Header().Set("Referrer-Policy", "no-referrer")
	if s.authenticate(w, r) {
		return
	}
	s.mux.ServeHTTP(w, r)
}

func (s *Server) isExtraHost(hostport string) bool {
	host, _, err := net.SplitHostPort(hostport)
	if err != nil {
		host = hostport
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	for _, allowed := range s.extraHosts {
		if ip.Equal(allowed) {
			return true
		}
	}
	return false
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

// activity returns recent activity-console lines; ?after=ID returns only
// newer ones.
func (s *Server) activity(w http.ResponseWriter, r *http.Request) {
	after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	s.writeJSON(w, s.engine.Activity(after))
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, s.statusView())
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
	// PublicOwner is the network the router's public address belongs to.
	PublicOwner *asn.Owner   `json:"public_owner,omitempty"`
	Devices     []DeviceView `json:"devices"`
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
			Name:          d.Name,
			Model:         d.Model,
			Services:      d.Services,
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
		views[i] = NetworkView{Network: n, Devices: devices, PublicOwner: s.owner(n.PublicIP)}
	}
	s.writeJSON(w, struct {
		Status   engine.Status `json:"status"`
		Networks []NetworkView `json:"networks"`
	}{s.statusView(), views})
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

// setUpstreamMode sets what Nodex may do beyond a network's gateway.
// Active needs the agreement, a monitored network, and the user's
// acknowledgement that probes reach routers of other organisations.
func (s *Server) setUpstreamMode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode         string `json:"mode"`
		Acknowledged bool   `json:"acknowledged"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if !s.engine.Status().AgreementAccepted {
		http.Error(w, "accept the agreement first", http.StatusForbidden)
		return
	}
	mode, ok := policy.ParseUpstreamMode(body.Mode)
	if !ok {
		http.Error(w, "mode must be active or passive", http.StatusBadRequest)
		return
	}
	ctx := r.Context()
	n, err := s.store.GetNetwork(ctx, id)
	if err != nil {
		s.fail(w, err)
		return
	}
	if mode == policy.UpstreamActive {
		if s.engine.Config().Passive {
			http.Error(w, "the agent was started with -passive; restart it without -passive to allow active discovery", http.StatusConflict)
			return
		}
		if !policy.RecordsDevices(n.Mode) {
			http.Error(w, "choose active or passive for the local network first", http.StatusConflict)
			return
		}
		if !body.Acknowledged {
			http.Error(w, "active mode beyond the gateway requires acknowledging that probes reach other organisations' routers", http.StatusBadRequest)
			return
		}
	}
	now := time.Now()
	if err := s.store.SetUpstreamMode(ctx, id, mode, now); err != nil {
		s.fail(w, err)
		return
	}
	detail := "Beyond the gateway set to passive (nothing is sent past the router)"
	if mode == policy.UpstreamActive {
		detail = "Beyond the gateway set to active (route tracing)"
	}
	if _, err := s.store.AddEvent(ctx, store.Event{NetworkID: id, Kind: "mode_changed", Detail: detail, At: now}); err != nil {
		s.log.Warn("could not record mode change", "err", err)
	}
	s.log.Info("upstream mode changed", "network", id, "mode", mode)
	s.hub.Publish(engine.Message{Type: "mode_changed", NetworkID: id, Detail: detail})
	s.engine.SetUpstreamMode(id, mode)
	s.getNetwork(w, r)
}

func (s *Server) getPath(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	p, err := s.store.GetPath(r.Context(), id)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range p.Hops {
		p.Hops[i].Owner = s.owner(p.Hops[i].IP)
	}
	s.writeJSON(w, p)
}

func (s *Server) listRemoteHosts(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	limit := 200
	if v, err := strconv.Atoi(r.URL.Query().Get("limit")); err == nil && v > 0 && v <= 1000 {
		limit = v
	}
	if _, err := s.store.GetNetwork(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	hosts, err := s.store.ListRemoteHosts(r.Context(), id, limit)
	if err != nil {
		s.fail(w, err)
		return
	}
	for i := range hosts {
		hosts[i].Owner = s.owner(hosts[i].IP)
	}
	s.writeJSON(w, hosts)
}

// setRecordConnections turns recording of remote hosts on or off. Turning
// it off deletes every remote host recorded so far.
func (s *Server) setRecordConnections(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if !s.engine.Status().AgreementAccepted {
		http.Error(w, "accept the agreement first", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	enabled := false // a constant from here on, so request data never reaches the log
	if body.Enabled {
		enabled = true
		if err := s.store.SetSetting(ctx, engine.RecordConnectionsKey, "1", time.Now()); err != nil {
			s.fail(w, err)
			return
		}
	} else {
		if err := s.store.DeleteSetting(ctx, engine.RecordConnectionsKey); err != nil {
			s.fail(w, err)
			return
		}
		if err := s.store.DeleteAllRemoteHosts(ctx); err != nil {
			s.fail(w, err)
			return
		}
	}
	s.engine.SetRecordConnections(enabled)
	if enabled {
		s.log.Info("remote host recording turned on")
	} else {
		s.log.Info("remote host recording turned off; recorded hosts deleted")
	}
	s.writeJSON(w, struct {
		Enabled bool `json:"enabled"`
	}{enabled})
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

// ---------------------------------------------------------------- consent

type consentView struct {
	// Version is the agreement version the user must accept.
	Version string `json:"version"`
	// Accepted is true if the user accepted exactly this version.
	Accepted        bool      `json:"accepted"`
	AcceptedVersion string    `json:"accepted_version,omitempty"`
	AcceptedAt      time.Time `json:"accepted_at,omitzero"`
	// ForcedPassive is true when the agent was started with -passive.
	ForcedPassive bool `json:"forced_passive"`
}

func (s *Server) consent(r *http.Request) (consentView, error) {
	v := consentView{Version: policy.Version, ForcedPassive: s.engine.Config().Passive}
	accepted, at, err := s.store.Setting(r.Context(), engine.AgreementKey)
	switch {
	case errors.Is(err, store.ErrNotFound):
	case err != nil:
		return v, err
	default:
		v.AcceptedVersion, v.AcceptedAt = accepted, at
		v.Accepted = accepted == policy.Version
	}
	return v, nil
}

func (s *Server) getConsent(w http.ResponseWriter, r *http.Request) {
	v, err := s.consent(r)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.writeJSON(w, v)
}

func (s *Server) acceptConsent(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version       string `json:"version"`
		Terms         bool   `json:"terms"`
		AuthorizedUse bool   `json:"authorized_use"`
		Privacy       bool   `json:"privacy"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if body.Version != policy.Version {
		http.Error(w, "the agreement has changed; reload and read the current version", http.StatusConflict)
		return
	}
	if !body.Terms || !body.AuthorizedUse || !body.Privacy {
		http.Error(w, "every statement must be accepted", http.StatusBadRequest)
		return
	}
	if err := s.store.SetSetting(r.Context(), engine.AgreementKey, policy.Version, time.Now()); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("agreement accepted", "version", policy.Version)
	s.engine.SetAgreement(true)
	s.getConsent(w, r)
}

func (s *Server) withdrawConsent(w http.ResponseWriter, r *http.Request) {
	if err := s.store.DeleteSetting(r.Context(), engine.AgreementKey); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("agreement withdrawn; discovery stopped")
	s.engine.SetAgreement(false)
	s.getConsent(w, r)
}

// ------------------------------------------------------------ network mode

var modeDescriptions = map[string]string{
	policy.ModeActive:  "active discovery (owner or permission confirmed)",
	policy.ModePassive: "passive mode (no probes)",
	policy.ModeIgnored: "not monitored",
}

func (s *Server) setMode(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var body struct {
		Mode       string `json:"mode"`
		Authorized bool   `json:"authorized"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		http.Error(w, "invalid body", http.StatusBadRequest)
		return
	}
	if !s.engine.Status().AgreementAccepted {
		http.Error(w, "accept the agreement first", http.StatusForbidden)
		return
	}
	mode, ok := policy.ParseMode(body.Mode)
	if !ok {
		http.Error(w, "mode must be active, passive or ignored", http.StatusBadRequest)
		return
	}
	if mode == policy.ModeActive {
		if s.engine.Config().Passive {
			http.Error(w, "the agent was started with -passive; restart it without -passive to allow active discovery", http.StatusConflict)
			return
		}
		if !body.Authorized {
			http.Error(w, "active discovery requires confirming you own the network or have the owner's permission", http.StatusBadRequest)
			return
		}
	}
	ctx := r.Context()
	if _, err := s.store.GetNetwork(ctx, id); err != nil {
		s.fail(w, err)
		return
	}
	now := time.Now()
	if err := s.store.SetNetworkMode(ctx, id, mode, mode == policy.ModeActive && body.Authorized, now); err != nil {
		s.fail(w, err)
		return
	}
	if mode == policy.ModeIgnored {
		// "Not monitored" means Nodex keeps nothing about this network's devices.
		if err := s.store.DeleteDevices(ctx, id); err != nil {
			s.fail(w, err)
			return
		}
		if err := s.store.ClearUpstream(ctx, id); err != nil {
			s.fail(w, err)
			return
		}
		// An unmonitored network sends nothing beyond the gateway either.
		if err := s.store.SetUpstreamMode(ctx, id, policy.UpstreamPassive, now); err != nil {
			s.fail(w, err)
			return
		}
		s.engine.SetUpstreamMode(id, policy.UpstreamPassive)
	}
	detail := "Set to " + modeDescriptions[mode]
	if _, err := s.store.AddEvent(ctx, store.Event{NetworkID: id, Kind: "mode_changed", Detail: detail, At: now}); err != nil {
		s.log.Warn("could not record mode change", "err", err)
	}
	s.log.Info("network mode changed", "network", id, "mode", mode)
	s.hub.Publish(engine.Message{Type: "mode_changed", NetworkID: id, Detail: detail})
	s.engine.SetNetworkMode(id, mode)
	s.getNetwork(w, r)
}

func (s *Server) forgetNetwork(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.store.DeleteNetwork(r.Context(), id); err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("network forgotten", "network", id)
	s.engine.SetNetworkMode(id, policy.ModePending)
	s.hub.Publish(engine.Message{Type: "network_forgotten", NetworkID: id})
	w.WriteHeader(http.StatusNoContent)
}
