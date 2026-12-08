package engine

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/SudoCod/nodex/internal/netinfo"
)

func testEngine(cfg Config) *Engine {
	return New(cfg, nil, nil, NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func TestSweepPassIsPaced(t *testing.T) {
	e := testEngine(Config{ProbeRate: 10})
	var mu sync.Mutex
	var sentAt []time.Time
	e.nudge = func(net.IP) {
		mu.Lock()
		sentAt = append(sentAt, time.Now())
		mu.Unlock()
	}

	// 203.0.113.0/29 (TEST-NET-3) won't be in the real ARP table, so every
	// host is probed: 6 usable addresses minus this machine = 5.
	_, subnet, _ := net.ParseCIDR("203.0.113.0/29")
	info := &netinfo.Info{Interface: "test0", IP: net.ParseIP("203.0.113.1").To4(), CIDR: subnet, Gateway: net.ParseIP("203.0.113.6")}
	e.key = info.Key()

	e.sweepPass(context.Background(), info)

	if len(sentAt) != 5 {
		t.Fatalf("sent %d probes, want 5", len(sentAt))
	}
	for i := 1; i < len(sentAt); i++ {
		if gap := sentAt[i].Sub(sentAt[i-1]); gap < 80*time.Millisecond {
			t.Errorf("probes %d and %d only %v apart; want about 100ms at 10/s", i-1, i, gap)
		}
	}
	st := e.Status().Sweep
	if st.Active || st.Probes != 5 || st.Done != 5 || st.Total != 5 || st.NextPass.IsZero() {
		t.Errorf("unexpected sweep status %+v", st)
	}
}

func TestProbeRateIsCapped(t *testing.T) {
	e := testEngine(Config{ProbeRate: 5000})
	if e.Config().ProbeRate > 10 {
		t.Errorf("probe rate %v exceeds the hard cap", e.Config().ProbeRate)
	}
}

func TestOnlineWindowCoversASweepCycle(t *testing.T) {
	e := testEngine(Config{ProbeRate: 2, SweepEvery: 30 * time.Minute, RefreshInterval: time.Minute})
	if w := e.OnlineWindow(); w < 30*time.Minute+2*time.Minute {
		t.Errorf("online window %v shorter than a sweep cycle", w)
	}
}
