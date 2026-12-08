package engine

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/SudoCod/nodex/internal/policy"
	"github.com/SudoCod/nodex/internal/trace"
)

func TestLearnRoutes(t *testing.T) {
	ctx := context.Background()
	e, st, id, key := routeEngine(t, policy.ModeActive)
	e.cfg.RoutesPerPass = 2
	e.status.RecordConnections = true
	now := time.Now()
	_ = st.UpsertRemoteHost(ctx, id, "203.0.113.20", "", []string{"443"}, now)
	_ = st.UpsertRemoteHost(ctx, id, "203.0.113.20", "", []string{"443"}, now) // seen twice: traced first
	_ = st.UpsertRemoteHost(ctx, id, "203.0.113.21", "", []string{"443"}, now)
	_ = st.UpsertRemoteHost(ctx, id, "203.0.113.22", "", []string{"443"}, now)
	_ = st.UpsertRemoteHost(ctx, id, "10.9.9.9", "", []string{"443"}, now) // private: never traced

	var traced []string
	e.ask.trace = func(_ context.Context, o trace.Options) (*trace.Result, error) {
		traced = append(traced, o.Target.String())
		hops := []trace.Hop{
			{TTL: 1, IP: net.ParseIP("203.0.113.254").To4()},
			{TTL: 2, IP: net.ParseIP("198.51.100.1").To4(), RTT: 4 * time.Millisecond},
			{TTL: 3, IP: o.Target},
		}
		return &trace.Result{Target: o.Target, Hops: hops, Reached: true, Sent: 3}, nil
	}
	var named []string
	e.ask.reverse = func(_ context.Context, ips []net.IP) map[string]string {
		for _, ip := range ips {
			named = append(named, ip.String())
		}
		return map[string]string{"198.51.100.1": "ae1.cr1.lhr2.example.net"}
	}

	if sent := e.learnRoutes(ctx, id, key); sent != 6 || len(traced) != 2 || traced[0] != "203.0.113.20" {
		t.Fatalf("sent %d, traced %v", sent, traced)
	}
	routes, _ := st.ListRoutes(ctx, id)
	if len(routes) != 2 || len(routes[0].Hops) != 3 {
		t.Fatalf("routes %+v", routes)
	}
	names, _, _ := st.RouterNames(ctx, id)
	if names["198.51.100.1"] != "ae1.cr1.lhr2.example.net" {
		t.Errorf("router names %v (asked %v)", names, named)
	}

	// Next pass: the remaining destination only, and no repeated name lookups.
	named = nil
	if sent := e.learnRoutes(ctx, id, key); sent != 3 || len(traced) != 3 || traced[2] != "203.0.113.22" {
		t.Errorf("second pass sent %d, traced %v", sent, traced)
	}
	for _, ip := range named {
		if ip == "198.51.100.1" {
			t.Error("looked up a router name again within a week")
		}
	}
	// Then nothing until routes are a week old.
	if sent := e.learnRoutes(ctx, id, key); sent != 0 {
		t.Errorf("third pass sent %d", sent)
	}
}

func TestLearnRoutesNeedsPermission(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		mode   string
		record bool
		up     string
	}{
		{"beyond the gateway passive", policy.ModeActive, true, policy.UpstreamPassive},
		{"pending", policy.ModePending, true, policy.UpstreamActive},
		{"recording off", policy.ModeActive, false, policy.UpstreamActive},
	} {
		e, st, id, key := routeEngine(t, tc.mode)
		e.status.RecordConnections = tc.record
		e.status.UpstreamMode = tc.up
		_ = st.UpsertRemoteHost(ctx, id, "203.0.113.20", "", []string{"443"}, time.Now())
		// testEngine's trace and reverse panic if called.
		if sent := e.learnRoutes(ctx, id, key); sent != 0 {
			t.Errorf("%s: sent %d", tc.name, sent)
		}
	}
}
