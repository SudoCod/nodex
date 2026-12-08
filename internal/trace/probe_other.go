//go:build !linux && !windows

package trace

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"time"
)

// probeOS runs the system traceroute for exactly one hop (one probe),
// so Nodex controls the pace. traceroute is installed with the rights it
// needs on macOS and the BSDs.
func probeOS(ctx context.Context, target net.IP, ttl int, wait time.Duration) (net.IP, bool, time.Duration, error) {
	path, err := exec.LookPath("traceroute")
	if err != nil {
		return nil, false, 0, ErrUnsupported
	}
	secs := max(1, int(wait/time.Second))
	ctx, cancel := context.WithTimeout(ctx, wait+3*time.Second)
	defer cancel()
	t := strconv.Itoa(ttl)
	// -n: no DNS, -q 1: one probe, -f/-m: only this TTL, -w: wait.
	out, err := exec.CommandContext(ctx, path, "-n", "-q", "1", "-f", t, "-m", t, "-w", strconv.Itoa(secs), target.String()).Output()
	if err != nil && len(out) == 0 {
		return nil, false, 0, fmt.Errorf("trace: traceroute: %w", err)
	}
	from, rtt, ok := parseTracerouteLine(string(out), ttl)
	if !ok {
		return nil, false, 0, nil
	}
	return from, from.Equal(target), rtt, nil
}
