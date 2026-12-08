package engine

import (
	"context"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/store"
	"github.com/SudoCod/nodex/internal/trace"
)

func TestParseTraceTarget(t *testing.T) {
	if ip, err := ParseTraceTarget("off"); ip != nil || err != nil {
		t.Errorf("off: %v %v", ip, err)
	}
	if ip, err := ParseTraceTarget("1.1.1.1"); err != nil || ip.String() != "1.1.1.1" {
		t.Errorf("public: %v %v", ip, err)
	}
	for _, bad := range []string{"192.168.1.1", "2001:db8::1", "example.com", "0.0.0.0"} {
		if _, err := ParseTraceTarget(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// routeEngine returns an engine on a test network with the given local
// mode; beyond the gateway is active unless the test changes it.
func routeEngine(t *testing.T, mode string) (*Engine, *store.Store, int64, string) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := testEngine(Config{ProbeRate: 10, TraceTarget: net.ParseIP("198.51.100.53").To4()})
	e.store = st
	info := announceInfo()
	n, _, _ := st.UpsertNetwork(context.Background(), store.NetworkObservation{Fingerprint: "fp", Subnet: info.Subnet(), GatewayIP: info.Gateway.String()}, time.Now())
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = mode
	e.status.UpstreamMode = policy.UpstreamActive
	e.status.CurrentNetworkID = n.ID
	return e, st, n.ID, info.Key()
}

func TestTraceRouteRecordsAndWaits(t *testing.T) {
	e, st, id, key := routeEngine(t, policy.ModeActive)
	calls := 0
	e.ask.trace = func(_ context.Context, o trace.Options) (*trace.Result, error) {
		calls++
		if !o.Allowed() || o.Rate != 10 || o.Target.String() != "198.51.100.53" {
			t.Errorf("options %+v", o)
		}
		hops := []trace.Hop{
			{TTL: 1, IP: net.ParseIP("203.0.113.254").To4(), RTT: time.Millisecond},
			{TTL: 2},
			{TTL: 3, IP: net.ParseIP("198.51.100.53").To4(), RTT: 9 * time.Millisecond},
		}
		for _, h := range hops {
			o.OnProbe(h)
		}
		return &trace.Result{Target: o.Target, Hops: hops, Reached: true, Sent: 3}, nil
	}
	if sent := e.traceRoute(context.Background(), id, key); sent != 3 || calls != 1 {
		t.Fatalf("sent %d, calls %d", sent, calls)
	}
	p, _ := st.GetPath(context.Background(), id)
	if !p.Reached || len(p.Hops) != 3 || p.Hops[0].IP != "203.0.113.254" || p.Hops[1].IP != "" || p.Hops[2].RTTms != 9 {
		t.Errorf("path %+v", p)
	}
	// Not again within TraceEvery, even after a restart (fresh memory).
	e.traced = map[string]time.Time{}
	if sent := e.traceRoute(context.Background(), id, key); sent != 0 || calls != 1 {
		t.Errorf("traced again too soon: sent %d, calls %d", sent, calls)
	}
}

func TestTraceRouteNeedsActiveModeAndTarget(t *testing.T) {
	// Unmonitored networks never trace, whatever the mode beyond the gateway.
	for _, mode := range []string{policy.ModePending, policy.ModeIgnored} {
		e, _, id, key := routeEngine(t, mode)
		if sent := e.traceRoute(context.Background(), id, key); sent != 0 { // testEngine's trace panics if called
			t.Errorf("mode %q: sent %d", mode, sent)
		}
	}
	// Beyond the gateway passive: no tracing, even with the local network active.
	e0, _, id0, key0 := routeEngine(t, policy.ModeActive)
	e0.status.UpstreamMode = policy.UpstreamPassive
	if sent := e0.traceRoute(context.Background(), id0, key0); sent != 0 {
		t.Errorf("traced with beyond-the-gateway passive: %d", sent)
	}
	e, _, id, key := routeEngine(t, policy.ModeActive)
	e.cfg.TraceTarget = nil // -trace-target off
	if sent := e.traceRoute(context.Background(), id, key); sent != 0 {
		t.Errorf("traced with tracing off: %d", sent)
	}
}

// The two modes are independent: a passive local network can still trace
// beyond the gateway when the user turned that on, and the reverse.
func TestModesAreIndependent(t *testing.T) {
	tests := []struct {
		local, upstream   string
		wantLocal, wantUp bool
	}{
		{policy.ModeActive, policy.UpstreamActive, true, true},
		{policy.ModeActive, policy.UpstreamPassive, true, false},
		{policy.ModePassive, policy.UpstreamActive, false, true},
		{policy.ModePassive, policy.UpstreamPassive, false, false},
		{policy.ModeIgnored, policy.UpstreamActive, false, false},
		{policy.ModePending, policy.UpstreamActive, false, false},
	}
	for _, tt := range tests {
		e := testEngine(Config{})
		e.status.AgreementAccepted = true
		e.status.CurrentMode, e.status.UpstreamMode = tt.local, tt.upstream
		if got := e.sweepAllowed(); got != tt.wantLocal {
			t.Errorf("%s/%s: local allowed %v", tt.local, tt.upstream, got)
		}
		if got := e.upstreamAllowed(); got != tt.wantUp {
			t.Errorf("%s/%s: upstream allowed %v", tt.local, tt.upstream, got)
		}
	}
	// -passive and a withdrawn agreement stop both.
	e := testEngine(Config{Passive: true})
	e.status.AgreementAccepted = true
	e.status.CurrentMode, e.status.UpstreamMode = policy.ModeActive, policy.UpstreamActive
	if e.anyActive() {
		t.Error("-passive must stop both sides")
	}
	e2 := testEngine(Config{})
	e2.status.CurrentMode, e2.status.UpstreamMode = policy.ModeActive, policy.UpstreamActive
	if e2.anyActive() {
		t.Error("without the agreement nothing may be sent")
	}
}

// A sweep pass on a passive local network with beyond the gateway active
// sends no local probes but does trace.
func TestSweepPassUpstreamOnly(t *testing.T) {
	e, _, _, _ := routeEngine(t, policy.ModePassive)
	e.nudge = func(net.IP) { t.Error("probed the passive local network") }
	traced := false
	e.ask.trace = func(_ context.Context, o trace.Options) (*trace.Result, error) {
		traced = true
		return &trace.Result{Target: o.Target, Sent: 1, Hops: []trace.Hop{{TTL: 1, IP: o.Target}}, Reached: true}, nil
	}
	e.sweepPass(context.Background(), announceInfo())
	if !traced {
		t.Error("didn't trace with beyond the gateway active")
	}
}
