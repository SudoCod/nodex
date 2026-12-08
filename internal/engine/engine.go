// Package engine runs Nodex's discovery loop: it watches for network
// changes, scans the current network, and records what it learns.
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
	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/mac"
	"github.com/SudoCod/nodex/internal/netid"
	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/oui"
	"github.com/SudoCod/nodex/internal/store"
)

// Config controls the engine.
type Config struct {
	// Passive disables active probing (the subnet sweep). Nodex then
	// only learns about devices the OS has already talked to.
	Passive bool
	// ScanInterval is the time between full scans.
	ScanInterval time.Duration
	// CheckInterval is how often to check whether the network changed.
	CheckInterval time.Duration
}

// Status is a snapshot of the engine's state.
type Status struct {
	Passive          bool          `json:"passive"`
	Scanning         bool          `json:"scanning"`
	CurrentNetworkID int64         `json:"current_network_id"`
	Connection       *netinfo.Info `json:"connection"`
	LastScan         time.Time     `json:"last_scan"`
	LastError        string        `json:"last_error,omitempty"`
}

// Engine discovers networks and devices.
type Engine struct {
	cfg     Config
	store   *store.Store
	vendors *oui.DB
	hub     *Hub
	log     *slog.Logger
	trigger chan struct{}

	mu     sync.Mutex
	status Status
	key    string // netinfo.Key of the last scanned network
}

// New creates an engine.
func New(cfg Config, st *store.Store, vendors *oui.DB, hub *Hub, log *slog.Logger) *Engine {
	if cfg.ScanInterval <= 0 {
		cfg.ScanInterval = 2 * time.Minute
	}
	if cfg.CheckInterval <= 0 {
		cfg.CheckInterval = 15 * time.Second
	}
	return &Engine{
		cfg: cfg, store: st, vendors: vendors, hub: hub, log: log,
		trigger: make(chan struct{}, 1),
		status:  Status{Passive: cfg.Passive},
	}
}

// Status returns the current engine state.
func (e *Engine) Status() Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.status
}

// TriggerScan requests a scan as soon as possible.
func (e *Engine) TriggerScan() {
	select {
	case e.trigger <- struct{}{}:
	default: // a scan is already queued
	}
}

// Run scans immediately, then periodically and whenever the network
// changes, until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) {
	scanTicker := time.NewTicker(e.cfg.ScanInterval)
	defer scanTicker.Stop()
	checkTicker := time.NewTicker(e.cfg.CheckInterval)
	defer checkTicker.Stop()

	e.scanAndReport(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-e.trigger:
		case <-scanTicker.C:
		case <-checkTicker.C:
			if !e.networkChanged(ctx) {
				continue
			}
			e.log.Info("network change detected")
		}
		e.scanAndReport(ctx)
		scanTicker.Reset(e.cfg.ScanInterval)
	}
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

func (e *Engine) scanAndReport(ctx context.Context) {
	e.mu.Lock()
	e.status.Scanning = true
	e.mu.Unlock()
	e.hub.Publish(Message{Type: "scan_started"})

	start := time.Now()
	netID, info, err := e.scan(ctx)

	e.mu.Lock()
	e.status.Scanning = false
	e.status.LastScan = time.Now()
	e.status.Connection = info
	if err != nil {
		e.status.LastError = err.Error()
		e.status.CurrentNetworkID = 0
		e.key = ""
	} else {
		e.status.LastError = ""
		e.status.CurrentNetworkID = netID
		e.key = info.Key()
	}
	e.mu.Unlock()

	if err != nil {
		if !errors.Is(err, context.Canceled) {
			e.log.Warn("scan failed", "err", err)
			e.hub.Publish(Message{Type: "scan_error", Detail: err.Error()})
		}
		return
	}
	e.log.Info("scan complete", "network", netID, "took", time.Since(start).Round(time.Millisecond))
	e.hub.Publish(Message{Type: "scan_complete", NetworkID: netID})
}

// scan performs one full scan of the current network.
func (e *Engine) scan(ctx context.Context) (int64, *netinfo.Info, error) {
	info, err := netinfo.Detect(ctx)
	if err != nil {
		return 0, nil, err
	}

	if !e.cfg.Passive {
		discovery.Sweep(ctx, info.CIDR, info.IP)
	}
	entries, err := e.neighbours(ctx, info)
	if err != nil {
		return 0, info, fmt.Errorf("read ARP table: %w", err)
	}

	// The gateway MAC is the network's strongest identity signal. Even in
	// passive mode, talking to our own gateway is always fine.
	gatewayMAC := findMAC(entries, info.Gateway)
	if gatewayMAC == "" {
		discovery.Nudge(info.Gateway)
		select {
		case <-ctx.Done():
			return 0, info, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		if entries, err = e.neighbours(ctx, info); err != nil {
			return 0, info, fmt.Errorf("read ARP table: %w", err)
		}
		gatewayMAC = findMAC(entries, info.Gateway)
	}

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
		return 0, info, err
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

	names := discovery.ReverseDNS(ctx, ips)
	for _, o := range observations {
		if o.Hostname == "" {
			o.Hostname = names[o.IP]
		}
		o.Vendor = e.vendors.Lookup(o.MAC)
		o.RandomizedMAC = mac.IsLocallyAdministered(o.MAC)

		dev, change, err := e.store.UpsertDevice(ctx, network.ID, o, now)
		if err != nil {
			return network.ID, info, err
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
	return network.ID, info, nil
}

// neighbours returns ARP entries that belong to the current subnet.
func (e *Engine) neighbours(ctx context.Context, info *netinfo.Info) ([]arp.Entry, error) {
	all, err := arp.Table(ctx)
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

func (e *Engine) event(ctx context.Context, networkID int64, deviceID *int64, kind, detail string) {
	ev, err := e.store.AddEvent(ctx, store.Event{NetworkID: networkID, DeviceID: deviceID, Kind: kind, Detail: detail, At: time.Now()})
	if err != nil {
		e.log.Warn("could not record event", "err", err)
		return
	}
	e.log.Info(detail)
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
