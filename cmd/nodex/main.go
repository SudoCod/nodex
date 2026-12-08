// Command nodex runs the Nodex agent and serves its dashboard.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/SudoCod/nodex/internal/api"
	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/engine"
	"github.com/SudoCod/nodex/internal/oui"
	"github.com/SudoCod/nodex/internal/store"
	"github.com/SudoCod/nodex/web"

	"github.com/SudoCod/nodex/internal/asn"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "nodex:", err)
		os.Exit(1)
	}
}

func defaultDataDir() string {
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, "nodex")
	}
	return ".nodex"
}

func run() error {
	addr := flag.String("addr", "127.0.0.1:7878", "address(es) for the dashboard to listen on, comma-separated (e.g. 127.0.0.1:7878,100.64.0.7:7878)")
	dataDir := flag.String("data", defaultDataDir(), "directory for the database and caches")
	passive := flag.Bool("passive", false, "send no probes; only read what the OS already knows")
	interval := flag.Duration("interval", engine.DefaultRefreshInterval, "how often to read the local ARP table (sends no packets)")
	probeRate := flag.Float64("probe-rate", engine.DefaultProbeRate,
		fmt.Sprintf("maximum probes per second while learning a network (capped at %g)", discovery.MaxProbeRate))
	sweepEvery := flag.Duration("sweep-every", engine.DefaultSweepEvery, "time between background sweep passes")
	traceTarget := flag.String("trace-target", engine.DefaultTraceTarget,
		"public IPv4 address to trace the route to the internet toward, on active networks; \"off\" to never trace")
	routesPerPass := flag.Int("routes-per-pass", engine.DefaultRoutesPerPass,
		"routes to hosts this computer talks to that are learned per sweep pass, on active networks with remote-host recording on; 0 learns none")
	verbose := flag.Bool("v", false, "verbose logging")
	flag.Parse()

	level := slog.LevelInfo
	if *verbose {
		level = slog.LevelDebug
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: level}))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(*dataDir, "nodex.db"))
	if err != nil {
		return err
	}
	defer st.Close()

	addrs, extra, loopbackOnly, err := parseAddrs(*addr)
	if err != nil {
		return err
	}
	for _, a := range addrs {
		if host, _, _ := net.SplitHostPort(a); !isLoopback(host) {
			log.Warn("dashboard is reachable from other machines; it has no authentication yet", "addr", a)
		}
	}

	target, err := engine.ParseTraceTarget(*traceTarget)
	if err != nil {
		return err
	}

	hub := engine.NewHub()
	// Rescan once a freshly downloaded vendor database is ready, so vendors
	// appear without waiting for the next scheduled scan.
	var eng *engine.Engine
	vendorsReady := make(chan struct{})
	owners := asn.Load(ctx, *dataDir, log, nil)
	vendors := oui.Load(ctx, *dataDir, log, func() {
		<-vendorsReady
		eng.TriggerScan()
	})
	eng = engine.New(engine.Config{
		Passive:         *passive,
		RefreshInterval: *interval,
		ProbeRate:       *probeRate,
		SweepEvery:      *sweepEvery,
		TraceTarget:     target,
		RoutesPerPass:   min(max(*routesPerPass, 0), 10),
	}, st, vendors, hub, log)
	close(vendorsReady)

	listeners := make([]net.Listener, 0, len(addrs))
	for _, a := range addrs {
		ln, err := net.Listen("tcp", a)
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			return err
		}
		listeners = append(listeners, ln)
	}
	handler := api.New(st, eng, hub, web.FS(), loopbackOnly, log)
	handler.AllowHosts(extra...)
	handler.SetOwners(owners)
	srv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go eng.Run(ctx)
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	}()

	cfg := eng.Config()
	errs := make(chan error, len(listeners))
	for _, ln := range listeners {
		log.Info("Nodex is running", "dashboard", "http://"+ln.Addr().String(), "data", *dataDir, "passive", cfg.Passive,
			"probes_per_second", cfg.ProbeRate, "sweep_every", cfg.SweepEvery)
		go func(ln net.Listener) { errs <- srv.Serve(ln) }(ln)
	}
	for range listeners {
		if err := <-errs; err != nil && !errors.Is(err, http.ErrServerClosed) {
			_ = srv.Close()
			return err
		}
	}
	return nil
}

// parseAddrs splits a comma-separated -addr value. It returns the
// addresses, the non-loopback IPs to accept as Host headers, and whether
// the Host check can stay on (false when listening on all interfaces or
// on a name, where the expected Host isn't known).
func parseAddrs(value string) (addrs []string, extra []net.IP, hostCheck bool, err error) {
	hostCheck = true
	seen := map[string]bool{}
	for _, a := range strings.Split(value, ",") {
		a = strings.TrimSpace(a)
		if a == "" || seen[a] {
			continue
		}
		seen[a] = true
		host, _, err := net.SplitHostPort(a)
		if err != nil {
			return nil, nil, false, fmt.Errorf("invalid -addr %q: %w", a, err)
		}
		addrs = append(addrs, a)
		if isLoopback(host) {
			continue
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.IsUnspecified() {
			hostCheck = false
			continue
		}
		extra = append(extra, ip)
	}
	if len(addrs) == 0 {
		return nil, nil, false, errors.New("-addr is empty")
	}
	return addrs, extra, hostCheck, nil
}

func isLoopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}
