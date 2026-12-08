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
	for _, mode := range []string{policy.ModePending, policy.ModePassive, policy.ModeIgnored} {
		e, _, id, key := routeEngine(t, mode)
		if sent := e.traceRoute(context.Background(), id, key); sent != 0 { // testEngine's trace panics if called
			t.Errorf("mode %q: sent %d", mode, sent)
		}
	}
	e, _, id, key := routeEngine(t, policy.ModeActive)
	e.cfg.TraceTarget = nil // -trace-target off
	if sent := e.traceRoute(context.Background(), id, key); sent != 0 {
		t.Errorf("traced with tracing off: %d", sent)
	}
}
