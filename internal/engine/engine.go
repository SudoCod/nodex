// Package engine runs Nodex's discovery loop: it watches for network
// changes, reads what the OS already knows about the network, and slowly
// probes the subnet in the background to learn about quiet devices.
//
// Traffic budget: refreshes send nothing (they read the local ARP table);
// the background sweep sends at most Config.ProbeRate small UDP packets
// per second (hard-capped by discovery.MaxProbeRate), only to addresses the
// OS doesn't already know, and runs a full pass only when joining a
// network and then every Config.SweepEvery. Hostname lookups are cached.
package engine

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/SudoCod/nodex/internal/arp"
	"github.com/SudoCod/nodex/internal/conns"
	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/mac"
	"github.com/SudoCod/nodex/internal/netid"
	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/oui"
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/ssdp"
	"github.com/SudoCod/nodex/internal/store"
)

// Config controls the engine.
type Config struct {
	// Passive disables the background sweep. Nodex then only learns about
	// devices the OS has already talked to.
	Passive bool
	// RefreshInterval is how often the local ARP table is read. Refreshing
	// sends no packets.
	RefreshInterval time.Duration
	// CheckInterval is how often to check whether the network changed.
	CheckInterval time.Duration
	// ProbeRate is the maximum number of sweep probes per second.
	ProbeRate float64
	// SweepEvery is the time between full sweep passes on the same network.
	SweepEvery time.Duration
	// HostnameTTL is how long a reverse-DNS result is reused.
	HostnameTTL time.Duration
	// TraceTarget is where the route to the internet is traced toward;
	// nil never traces.
	TraceTarget net.IP
	// TraceEvery is how often a network's route is traced again.
	TraceEvery time.Duration
	// RoutesPerPass is how many routes to hosts this computer talks to are
	// learned per sweep pass; 0 learns none.
	RoutesPerPass int
}

// Defaults.
const (
	DefaultRefreshInterval = time.Minute
	DefaultProbeRate       = 2.0
	DefaultSweepEvery      = 30 * time.Minute
	DefaultHostnameTTL     = 6 * time.Hour
)

// SweepStatus describes the background sweep.
type SweepStatus struct {
	Active   bool      `json:"active"`
	Done     int       `json:"done"`
	Total    int       `json:"total"`
	Probes   int       `json:"probes"` // packets sent in the current or last pass
	Rate     float64   `json:"rate"`   // probes per second
	LastPass time.Time `json:"last_pass"`
	NextPass time.Time `json:"next_pass"`
}

// Status is a snapshot of the engine's state.
type Status struct {
	// Passive is true when the agent was started with -passive: no network
	// can be switched to active mode.
	Passive bool `json:"passive"`
	// AgreementAccepted is true once the user accepted the current
	// agreement. Until then Nodex records nothing and sends nothing.
	AgreementAccepted bool `json:"agreement_accepted"`
	// CurrentMode is the user's decision for the current network
	// (policy.Mode*); "" means the user still has to decide.
	CurrentMode string `json:"current_mode"`
	// UpstreamMode is the user's decision for beyond the current network's
	// gateway: policy.UpstreamActive or policy.UpstreamPassive.
	UpstreamMode     string        `json:"upstream_mode"`
	Scanning         bool          `json:"scanning"`
	CurrentNetworkID int64         `json:"current_network_id"`
	Connection       *netinfo.Info `json:"connection"`
	LastScan         time.Time     `json:"last_scan"`
	LastError        string        `json:"last_error,omitempty"`
	Sweep            SweepStatus   `json:"sweep"`
	// RecordConnections is true when the user chose to record the remote
	// hosts this computer talks to (off by default).
	RecordConnections bool `json:"record_connections"`
	// Upstream describes the path to the internet from local information;
	// nil until the agreement is accepted.
	Upstream *Upstream `json:"upstream"`
}

type hostname struct {
	name string
	at   time.Time
}

// AgreementKey is the settings key holding the accepted agreement version.
const AgreementKey = "agreement_version"

// Engine discovers networks and devices.
type Engine struct {
	cfg     Config
	store   *store.Store
	vendors *oui.DB
	hub     *Hub
	log     *slog.Logger
	nudge   func(net.IP)
	table   func(context.Context) ([]arp.Entry, error)  // reads the OS ARP table; tests replace it
	conns   func(context.Context) ([]conns.Conn, error) // reads the OS connection table; tests replace it

	refresh   chan struct{}
	sweepKick chan struct{}

	mu     sync.Mutex
	status Status
	key    string // netinfo.Key of the last refreshed network
	info   *netinfo.Info

	names     map[string]hostname // reverse-DNS cache by IP; refresh goroutine only
	lastPrune time.Time           // last pruning of remote hosts; refresh goroutine only

	ask        announcers
	announceMu sync.Mutex
	announced  map[string]*announcement    // by IP, written by the sweep
	described  map[string]time.Time        // UPnP description URL -> last fetch; sweep goroutine only
	upnp       map[string]*announcement    // last UPnP description by IP; sweep goroutine only
	wan        map[string]*ssdp.WANService // gateway WAN services by description URL; sweep goroutine only
	traced     map[string]time.Time        // last route trace by network key; sweep goroutine only
	netbios    map[string]netbiosName      // NetBIOS answers by MAC, guarded by announceMu

	activity  *activityLog
	lastState map[string]string // guarded by mu; see traceState
}

// New creates an engine.
func New(cfg Config, st *store.Store, vendors *oui.DB, hub *Hub, log *slog.Logger) *Engine {
	if cfg.RefreshInterval <= 0 {
		cfg.RefreshInterval = DefaultRefreshInterval
	}
	if cfg.CheckInterval <= 0 {
		cfg.CheckInterval = 15 * time.Second
	}
	cfg.ProbeRate = discovery.ClampRate(cfg.ProbeRate)
	if cfg.SweepEvery <= 0 {
		cfg.SweepEvery = DefaultSweepEvery
	}
	if cfg.HostnameTTL <= 0 {
		cfg.HostnameTTL = DefaultHostnameTTL
	}
	if cfg.TraceEvery <= 0 {
		cfg.TraceEvery = DefaultTraceEvery
	}
	return &Engine{
		cfg: cfg, store: st, vendors: vendors, hub: hub, log: log,
		nudge:     discovery.Nudge,
		table:     arp.Table,
		conns:     conns.Table,
		refresh:   make(chan struct{}, 1),
		sweepKick: make(chan struct{}, 1),
		status:    Status{Passive: cfg.Passive, Sweep: SweepStatus{Rate: cfg.ProbeRate}},
		names:     map[string]hostname{},
		ask:       defaultAnnouncers,
		announced: map[string]*announcement{},
		described: map[string]time.Time{},
		upnp:      map[string]*announcement{},
		wan:       map[string]*ssdp.WANService{},
		traced:    map[string]time.Time{},
		netbios:   map[string]netbiosName{},
		activity:  newActivityLog(1000),
	}
}

// Config returns the effective configuration.
func (e *Engine) Config() Config { return e.cfg }

// Status returns the current engine state.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

// OnlineWindow is how recently a device must have been seen to count as
// online. Devices only show up between sweeps when they talk to this
// machine, so the window covers a full sweep cycle.
func (e *Engine) OnlineWindow() time.Duration {
	if e.cfg.Passive {
		return max(10*time.Minute, 3*e.cfg.RefreshInterval)
	}
	pass := time.Duration(254 / e.cfg.ProbeRate * float64(time.Second))
	return e.cfg.SweepEvery + pass + 2*e.cfg.RefreshInterval
}

// TriggerScan refreshes now and starts a sweep pass if none is running.
// The sweep is still rate-limited.
func (e *Engine) TriggerScan() {
	e.triggerRefresh()
	select {
	case e.sweepKick <- struct{}{}:
	default:
	}
}

func (e *Engine) triggerRefresh() {
	select {
	case e.refresh <- struct{}{}:
	default: // a refresh is already queued
	}
}

// Run refreshes immediately, then periodically and whenever the network
// changes, until ctx is cancelled. Unless passive, it also runs the slow
// background sweep.
func (e *Engine) Run(ctx context.Context) {
	refreshTicker := time.NewTicker(e.cfg.RefreshInterval)
	defer refreshTicker.Stop()
	checkTicker := time.NewTicker(e.cfg.CheckInterval)
	defer checkTicker.Stop()

	e.loadAgreement(ctx)
	e.loadRecordConnections(ctx)
	e.refreshAndReport(ctx)
	if !e.cfg.Passive {
		go e.sweepLoop(ctx)
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.refresh:
		case <-refreshTicker.C:
		case <-checkTicker.C:
			if !e.networkChanged(ctx) {
				continue
			}
			e.log.Info("network change detected")
		}
		e.refreshAndReport(ctx)
		refreshTicker.Reset(e.cfg.RefreshInterval)
	}
}

func (e *Engine) loadAgreement(ctx context.Context) {
	v, _, err := e.store.Setting(ctx, AgreementKey)
	e.SetAgreement(err == nil && v == policy.Version)
}

// SetAgreement tells the engine whether the user has accepted the current
// agreement. Withdrawing stops all discovery immediately.
func (e *Engine) SetAgreement(accepted bool) {
	e.mu.Lock()
	e.status.AgreementAccepted = accepted
	if !accepted {
		e.status.CurrentMode = policy.ModePending
		e.status.UpstreamMode = policy.UpstreamPassive
	}
	e.mu.Unlock()
	e.TriggerScan()
}

// SetNetworkMode tells the engine the user changed a network's mode, so a
// running sweep stops at once when it's no longer allowed.
func (e *Engine) SetNetworkMode(networkID int64, mode string) {
	e.mu.Lock()
	if e.status.CurrentNetworkID == networkID {
		e.status.CurrentMode = mode
	}
	e.mu.Unlock()
	e.TriggerScan()
}

// sweepAllowed reports whether active probing is permitted right now: the
// agreement is accepted, the agent isn't forced passive, and the user
// confirmed they're authorised to scan the current network.
func (e *Engine) sweepAllowed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.cfg.Passive && e.status.AgreementAccepted && e.status.CurrentMode == policy.ModeActive
}

// upstreamAllowed reports whether probing beyond the gateway (route
// tracing) is permitted right now: the agreement is accepted, the agent
// isn't forced passive, the network is monitored, and the user turned on
// active mode beyond the gateway for it.
func (e *Engine) upstreamAllowed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return !e.cfg.Passive && e.status.AgreementAccepted && policy.RecordsDevices(e.status.CurrentMode) &&
		e.status.UpstreamMode == policy.UpstreamActive
}

// anyActive reports whether either side may send anything.
func (e *Engine) anyActive() bool { return e.sweepAllowed() || e.upstreamAllowed() }

// SetUpstreamMode tells the engine the user changed a network's mode
// beyond the gateway, so tracing stops at once when it's no longer allowed.
func (e *Engine) SetUpstreamMode(networkID int64, mode string) {
	e.mu.Lock()
	if e.status.CurrentNetworkID == networkID {
		e.status.UpstreamMode = mode
	}
	e.mu.Unlock()
	e.TriggerScan()
}

func (e *Engine) agreed() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status.AgreementAccepted
}

func (e *Engine) networkChanged(ctx context.Context) bool {
	info, err := netinfo.Detect(ctx)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err != nil {
		return e.key != ""
	}
	return info.Key() != e.key
}

// dnsServer describes the resolver for log lines.
func dnsServer(info *netinfo.Info) string {
	if info != nil && len(info.DNS) > 0 {
		return "the DNS server (" + info.DNS[0] + ")"
	}
	return "the DNS server"
}

func (e *Engine) currentInfo() *netinfo.Info {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.info
}

func (e *Engine) refreshAndReport(ctx context.Context) {
	e.mu.Lock()
	e.status.Scanning = true
	e.mu.Unlock()
	e.hub.Publish(Message{Type: "scan_started"})

	start := time.Now()
	network, info, err := e.scan(ctx)
	netID := network.ID

	var up *Upstream
	if err == nil && e.agreed() {
		up = localUpstream(info)
	}
	e.mu.Lock()
	e.status.Scanning = false
	e.status.LastScan = time.Now()
	e.status.Connection = info
	if err != nil {
		e.status.LastError = err.Error()
		e.status.Upstream = nil
		e.status.CurrentNetworkID = 0
		e.key = ""
		e.info = nil
	} else {
		e.status.LastError = ""
		e.status.Upstream = up
		e.status.CurrentNetworkID = netID
		e.status.CurrentMode = network.Mode
		e.status.UpstreamMode = network.UpstreamMode
		e.key = info.Key()
		e.info = info
	}
	e.mu.Unlock()

	if err != nil {
		if !errors.Is(err, context.Canceled) {
			e.log.Warn("refresh failed", "err", err)
			e.hub.Publish(Message{Type: "scan_error", Detail: err.Error()})
		}
		return
	}
	e.log.Debug("refresh complete", "network", netID, "took", time.Since(start).Round(time.Millisecond))
	e.hub.Publish(Message{Type: "scan_complete", NetworkID: netID})
}

// scan reads what the OS knows about the current network and records it.
// It sends no packets, except a single one to the gateway if its MAC
// address isn't known yet.
func (e *Engine) scan(ctx context.Context) (store.Network, *netinfo.Info, error) {
	info, err := netinfo.Detect(ctx)
	if err != nil {
		return store.Network{}, nil, err
	}

	// Until the user accepts the agreement, only look at the local
	// connection (to show it in the dashboard): record nothing.
	e.mu.Lock()
	agreed := e.status.AgreementAccepted
	e.mu.Unlock()
	if !agreed {
		e.traceState("agent", "no-agreement", "warn", "Waiting for you to accept the agreement. Nothing is recorded or sent.")
		return store.Network{}, info, nil
	}
	e.traceState("agent", "agreed", "ok", "Agreement accepted. Connected to %s via %s (%s).", info.Subnet(), info.Interface, info.IP)

	entries, err := e.neighbours(ctx, info)
	if err != nil {
		return store.Network{}, info, fmt.Errorf("read ARP table: %w", err)
	}

	// The gateway MAC is the network's strongest identity signal. It's
	// almost always in the ARP table already, because all internet traffic
	// goes through the gateway; Nodex doesn't send anything to find it.
	gatewayMAC := findMAC(entries, info.Gateway)

	now := time.Now()
	network, isNew, err := e.store.UpsertNetwork(ctx, store.NetworkObservation{
		Fingerprint: netid.Fingerprint(gatewayMAC, info.Subnet(), info.Gateway.String(), info.SSID),
		SSID:        info.SSID,
		Subnet:      info.Subnet(),
		GatewayIP:   info.Gateway.String(),
		GatewayMAC:  gatewayMAC,
		DNS:         info.DNS,
	}, now)
	if err != nil {
		return store.Network{}, info, err
	}

	if isNew {
		e.event(ctx, network.ID, nil, store.EventNetworkDiscovered, "Discovered new network "+network.Name)
	}
	e.mu.Lock()
	joined := e.status.CurrentNetworkID != network.ID
	e.mu.Unlock()
	if joined && !isNew {
		e.event(ctx, network.ID, nil, store.EventNetworkJoined, "Reconnected to "+network.Name)
	}

	// Devices are only recorded once the user has chosen active or passive
	// mode for this network.
	modeKey := fmt.Sprintf("%d:%s", network.ID, network.Mode)
	switch network.Mode {
	case policy.ModePending:
		e.traceState("mode", modeKey, "warn", "%s: waiting for your decision. Recording nothing, sending nothing.", network.Name)
	case policy.ModeIgnored:
		e.traceState("mode", modeKey, "info", "%s is not monitored. Recording nothing, sending nothing.", network.Name)
	case policy.ModePassive:
		e.traceState("mode", modeKey, "info", "%s is in passive mode: reading this computer's tables only, sending nothing.", network.Name)
	case policy.ModeActive:
		if e.cfg.Passive {
			e.traceState("mode", modeKey, "info", "%s is set to active, but the agent runs with -passive: sending nothing.", network.Name)
		} else {
			e.traceState("mode", modeKey, "info", "%s is in active mode (you confirmed you're authorised): learning slowly.", network.Name)
		}
	}
	if !policy.RecordsDevices(network.Mode) {
		if network.Mode == policy.ModePending && joined {
			e.hub.Publish(Message{Type: "network_needs_decision", NetworkID: network.ID, Detail: network.Name})
		}
		return network, info, nil
	}
	e.trace("refresh", "info", 0, "Read this computer's ARP table: %d neighbours on %s. Sent nothing.", len(entries), info.Subnet())

	// Build observations: every ARP neighbour plus this machine itself.
	observations := make([]store.DeviceObservation, 0, len(entries)+1)
	ips := make([]net.IP, 0, len(entries)+1)
	for _, en := range entries {
		observations = append(observations, store.DeviceObservation{
			MAC: en.MAC, IP: en.IP.String(), IsGateway: en.IP.Equal(info.Gateway),
		})
		ips = append(ips, en.IP)
	}
	if info.MAC != "" {
		host, _ := os.Hostname()
		observations = append(observations, store.DeviceObservation{
			MAC: info.MAC, IP: info.IP.String(), Hostname: host, IsSelf: true,
		})
	}

	names := e.hostnames(ctx, ips, info)
	for _, o := range observations {
		if o.Hostname == "" {
			o.Hostname = names[o.IP]
		}
		if a := e.announcementFor(o.IP); a != nil {
			if o.Hostname == "" {
				o.Hostname = a.Hostname
			}
			o.Name, o.Model, o.Manufacturer, o.Services = a.Name, a.Model, a.Manufacturer, a.Services
		}
		if o.Hostname == "" {
			o.Hostname = e.netbiosNameFor(o.MAC)
		}
		o.Vendor = e.vendors.Lookup(o.MAC)
		o.RandomizedMAC = mac.IsLocallyAdministered(o.MAC)

		dev, change, err := e.store.UpsertDevice(ctx, network.ID, o, now)
		if err != nil {
			return network, info, err
		}
		switch {
		case change.New && !isNew:
			// On a brand-new network every device is new; only report
			// newcomers on networks we already know.
			e.event(ctx, network.ID, &dev.ID, store.EventDeviceNew, "New device "+describe(dev))
		case change.OldIP != "":
			e.event(ctx, network.ID, &dev.ID, store.EventDeviceIPChanged,
				fmt.Sprintf("%s moved from %s to %s", describe(dev), change.OldIP, dev.IP))
		}
	}
	if e.recordingConnections() {
		e.recordRemoteHosts(ctx, network, info, now)
	}
	return network, info, nil
}

// neighbours returns ARP entries that belong to the current subnet.
func (e *Engine) neighbours(ctx context.Context, info *netinfo.Info) ([]arp.Entry, error) {
	all, err := e.table(ctx)
	if err != nil {
		return nil, err
	}
	entries := make([]arp.Entry, 0, len(all))
	seen := map[string]bool{}
	for _, en := range all {
		if !info.CIDR.Contains(en.IP) || en.IP.Equal(info.IP) || seen[en.MAC] {
			continue
		}
		seen[en.MAC] = true
		entries = append(entries, en)
	}
	return entries, nil
}

// hostnames returns reverse-DNS names, only querying IPs that aren't
// cached or whose cached answer has expired.
func (e *Engine) hostnames(ctx context.Context, ips []net.IP, info *netinfo.Info) map[string]string {
	now := time.Now()
	var stale []net.IP
	for _, ip := range ips {
		if h, ok := e.names[ip.String()]; !ok || now.Sub(h.at) > e.cfg.HostnameTTL {
			stale = append(stale, ip)
		}
	}
	if len(stale) > 0 {
		e.trace("dns", "info", len(stale), "Reverse DNS: asking %s about %d new address(es); %d answer(s) cached.",
			dnsServer(info), len(stale), len(ips)-len(stale))
		found := discovery.ReverseDNS(ctx, stale)
		if ctx.Err() == nil {
			e.trace("dns", "ok", 0, "Reverse DNS: %d name(s) found.", len(found))
		}
		if ctx.Err() == nil {
			for _, ip := range stale {
				e.names[ip.String()] = hostname{name: found[ip.String()], at: now}
			}
		}
	}
	names := make(map[string]string, len(ips))
	for _, ip := range ips {
		names[ip.String()] = e.names[ip.String()].name
	}
	return names
}

func (e *Engine) event(ctx context.Context, networkID int64, deviceID *int64, kind, detail string) {
	ev, err := e.store.AddEvent(ctx, store.Event{NetworkID: networkID, DeviceID: deviceID, Kind: kind, Detail: detail, At: time.Now()})
	if err != nil {
		e.log.Warn("could not record event", "err", err)
		return
	}
	e.log.Info(detail)
	e.trace("agent", "ok", 0, "%s", detail)
	e.hub.Publish(Message{Type: kind, NetworkID: networkID, Detail: detail, At: ev.At})
}

func findMAC(entries []arp.Entry, ip net.IP) string {
	for _, en := range entries {
		if en.IP.Equal(ip) {
			return en.MAC
		}
	}
	return ""
}

func describe(d store.Device) string {
	label := d.IP
	switch {
	case d.Hostname != "":
		label = d.Hostname + " (" + d.IP + ")"
	case d.Vendor != "":
		label = d.Vendor + " device (" + d.IP + ")"
	}
	return label
}
