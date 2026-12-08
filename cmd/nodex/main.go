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
	"syscall"
	"time"

	"github.com/SudoCod/nodex/internal/api"
	"github.com/SudoCod/nodex/internal/discovery"
	"github.com/SudoCod/nodex/internal/engine"
	"github.com/SudoCod/nodex/internal/oui"
	"github.com/SudoCod/nodex/internal/store"
	"github.com/SudoCod/nodex/web"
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
	addr := flag.String("addr", "127.0.0.1:7878", "address for the dashboard to listen on")
	dataDir := flag.String("data", defaultDataDir(), "directory for the database and caches")
	passive := flag.Bool("passive", false, "send no probes; only read what the OS already knows")
	interval := flag.Duration("interval", engine.DefaultRefreshInterval, "how often to read the local ARP table (sends no packets)")
	probeRate := flag.Float64("probe-rate", engine.DefaultProbeRate,
		fmt.Sprintf("maximum probes per second while learning a network (capped at %g)", discovery.MaxProbeRate))
	sweepEvery := flag.Duration("sweep-every", engine.DefaultSweepEvery, "time between background sweep passes")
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

	host, _, err := net.SplitHostPort(*addr)
	if err != nil {
		return fmt.Errorf("invalid -addr: %w", err)
	}
	ip := net.ParseIP(host)
	loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
	if !loopback {
		log.Warn("dashboard is reachable from other machines; it has no authentication yet", "addr", *addr)
	}

	hub := engine.NewHub()
	// Rescan once a freshly downloaded vendor database is ready, so vendors
	// appear without waiting for the next scheduled scan.
	var eng *engine.Engine
	vendorsReady := make(chan struct{})
	vendors := oui.Load(ctx, *dataDir, log, func() {
		<-vendorsReady
		eng.TriggerScan()
	})
	eng = engine.New(engine.Config{
		Passive:         *passive,
		RefreshInterval: *interval,
		ProbeRate:       *probeRate,
		SweepEvery:      *sweepEvery,
	}, st, vendors, hub, log)
	close(vendorsReady)

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Handler:           api.New(st, eng, hub, web.FS(), loopback, log),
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
	log.Info("Nodex is running", "dashboard", "http://"+ln.Addr().String(), "data", *dataDir, "passive", cfg.Passive,
		"probes_per_second", cfg.ProbeRate, "sweep_every", cfg.SweepEvery)
	if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
