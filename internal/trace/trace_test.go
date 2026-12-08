package trace

import (
	"context"
	"net"
	"testing"
	"time"
)

// fakeRoute answers like a route of routers ending at the target.
func fakeRoute(route []string, target net.IP) ProbeFunc {
	return func(_ context.Context, dst net.IP, ttl int, _ time.Duration) (net.IP, bool, time.Duration, error) {
		if ttl > len(route) {
			return dst, true, 9 * time.Millisecond, nil
		}
		if route[ttl-1] == "*" {
			return nil, false, 0, nil
		}
		return net.ParseIP(route[ttl-1]).To4(), false, time.Duration(ttl) * time.Millisecond, nil
	}
}

func TestTraceReachesTarget(t *testing.T) {
	target := net.ParseIP("203.0.113.53")
	var seen []int
	res, err := Trace(context.Background(), Options{
		Target: target, Rate: 10,
		Probe:   fakeRoute([]string{"192.168.1.1", "*", "198.51.100.1"}, target),
		OnProbe: func(h Hop) { seen = append(seen, h.TTL) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Reached || res.Sent != 4 || len(res.Hops) != 4 || len(seen) != 4 {
		t.Fatalf("got %+v", res)
	}
	if res.Hops[1].IP != nil || res.Hops[2].IP.String() != "198.51.100.1" || !res.Hops[3].IP.Equal(target) {
		t.Errorf("hops %+v", res.Hops)
	}
}

func TestTraceIsPaced(t *testing.T) {
	target := net.ParseIP("203.0.113.53")
	start := time.Now()
	res, _ := Trace(context.Background(), Options{Target: target, Rate: 10, Probe: fakeRoute([]string{"192.168.1.1", "198.51.100.1"}, target)})
	if res.Sent != 3 {
		t.Fatalf("sent %d", res.Sent)
	}
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Errorf("3 probes at 10/s took only %v", took)
	}
}

func TestTraceStopsWhenSilentAndTrims(t *testing.T) {
	target := net.ParseIP("203.0.113.53")
	route := []string{"192.168.1.1", "*", "*", "*", "*", "*", "*", "*"}
	res, _ := Trace(context.Background(), Options{Target: target, Rate: 10, Probe: fakeRoute(route, target)})
	if res.Reached || res.Sent != 1+maxSilent || len(res.Hops) != 1 {
		t.Errorf("got sent %d, hops %+v", res.Sent, res.Hops)
	}
}

func TestTraceStopsWhenNotAllowed(t *testing.T) {
	target := net.ParseIP("203.0.113.53")
	calls := 0
	res, _ := Trace(context.Background(), Options{
		Target: target, Rate: 10,
		Allowed: func() bool { calls++; return calls <= 2 },
		Probe:   fakeRoute([]string{"192.168.1.1", "198.51.100.1", "198.51.100.2"}, target),
	})
	if res.Sent != 2 {
		t.Errorf("sent %d after permission was withdrawn; want 2", res.Sent)
	}
}

func TestTraceRejectsIPv6(t *testing.T) {
	if _, err := Trace(context.Background(), Options{Target: net.ParseIP("2001:db8::1")}); err == nil {
		t.Error("want error")
	}
}

func TestParseTracerouteLine(t *testing.T) {
	out := "traceroute to 203.0.113.53 (203.0.113.53), 3 hops max, 52 byte packets\n 3  198.51.100.1  12.345 ms\n"
	ip, rtt, ok := parseTracerouteLine(out, 3)
	if !ok || ip.String() != "198.51.100.1" || rtt != 12345*time.Microsecond {
		t.Errorf("got %v %v %v", ip, rtt, ok)
	}
	if _, _, ok := parseTracerouteLine(" 4  *\n", 4); ok {
		t.Error("star line parsed as an answer")
	}
	if _, _, ok := parseTracerouteLine(" 3  198.51.100.1  1 ms\n", 4); ok {
		t.Error("wrong hop matched")
	}
}
