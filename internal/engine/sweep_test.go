package engine

import (
	"context"
	"io"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/SudoCod/nodex/internal/arp"
	"github.com/SudoCod/nodex/internal/conns"
	"github.com/SudoCod/nodex/internal/mdns"
	"github.com/SudoCod/nodex/internal/netbios"
	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/ssdp"
	"github.com/SudoCod/nodex/internal/trace"
)

// testEngine returns an engine whose network operations are all fakes, so
// tests never send anything on the real network.
func testEngine(cfg Config) *Engine {
	e := New(cfg, nil, nil, NewHub(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	e.nudge = func(net.IP) { panic("test sent a real probe; set e.nudge") }
	e.table = func(context.Context) ([]arp.Entry, error) { return nil, nil }
	e.conns = func(context.Context) ([]conns.Conn, error) { return nil, nil }
	e.ask = announcers{
		browse: func(context.Context, mdns.Options) (map[string]*mdns.Device, int, error) { return nil, 0, nil },
		search: func(context.Context, ssdp.Options) (map[string]*ssdp.Response, int, error) { return nil, 0, nil },
		describe: func(context.Context, string, net.IP) (*ssdp.Description, error) {
			panic("test fetched a real description; set e.ask.describe")
		},
		nbstat: func(context.Context, net.IP) (*netbios.Status, error) {
			panic("test sent a real NetBIOS query; set e.ask.nbstat")
		},
		externalIP: func(context.Context, ssdp.WANService, net.IP) (net.IP, error) {
			panic("test asked a real router; set e.ask.externalIP")
		},
		trace: func(context.Context, trace.Options) (*trace.Result, error) {
			panic("test traced a real route; set e.ask.trace")
		},
		reverse: func(context.Context, []net.IP) map[string]string {
			panic("test sent real DNS queries; set e.ask.reverse")
		},
	}
	return e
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

	// The fake ARP table is empty, so every host of 203.0.113.0/29 is
	// probed: 6 usable addresses minus this machine = 5.
	_, subnet, _ := net.ParseCIDR("203.0.113.0/29")
	info := &netinfo.Info{Interface: "test0", IP: net.ParseIP("203.0.113.1").To4(), CIDR: subnet, Gateway: net.ParseIP("203.0.113.6")}
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive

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

func TestNoProbesWithoutPermission(t *testing.T) {
	_, subnet, _ := net.ParseCIDR("203.0.113.0/29")
	info := &netinfo.Info{Interface: "test0", IP: net.ParseIP("203.0.113.1").To4(), CIDR: subnet, Gateway: net.ParseIP("203.0.113.6")}

	cases := []struct {
		name   string
		cfg    Config
		agreed bool
		mode   string
	}{
		{"agreement not accepted", Config{ProbeRate: 10}, false, policy.ModeActive},
		{"network undecided", Config{ProbeRate: 10}, true, policy.ModePending},
		{"network passive", Config{ProbeRate: 10}, true, policy.ModePassive},
		{"network not monitored", Config{ProbeRate: 10}, true, policy.ModeIgnored},
		{"agent started with -passive", Config{ProbeRate: 10, Passive: true}, true, policy.ModeActive},
	}
	for _, c := range cases {
		e := testEngine(c.cfg)
		probes := 0
		e.nudge = func(net.IP) { probes++ }
		e.key = info.Key()
		e.status.AgreementAccepted = c.agreed
		e.status.CurrentMode = c.mode

		e.sweepPass(context.Background(), info)
		if probes != 0 {
			t.Errorf("%s: sent %d probes, want none", c.name, probes)
		}
	}
}

func TestSwitchingToPassiveStopsASweepImmediately(t *testing.T) {
	_, subnet, _ := net.ParseCIDR("203.0.113.0/28")
	info := &netinfo.Info{Interface: "test0", IP: net.ParseIP("203.0.113.1").To4(), CIDR: subnet, Gateway: net.ParseIP("203.0.113.14")}
	e := testEngine(Config{ProbeRate: 10})
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive
	e.status.CurrentNetworkID = 7

	probes := 0
	e.nudge = func(net.IP) {
		probes++
		if probes == 3 {
			e.mu.Lock() // SetNetworkMode would also trigger a scan; set directly
			e.status.CurrentMode = policy.ModePassive
			e.mu.Unlock()
		}
	}
	e.sweepPass(context.Background(), info)
	if probes != 3 {
		t.Errorf("sent %d probes, want exactly 3 (none after switching to passive)", probes)
	}
}
