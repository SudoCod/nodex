//go:build linux

package trace

import (
	"context"
	"net"
	"testing"
	"time"
)

// TestProbeLoopback runs the real probe against this machine: the closed
// UDP port answers with an ICMP "port unreachable", read from the error
// queue. Nothing leaves the computer.
func TestProbeLoopback(t *testing.T) {
	target := net.IPv4(127, 0, 0, 1).To4()
	from, reached, _, err := probeOS(context.Background(), target, 1, time.Second)
	if err != nil {
		t.Skipf("can't probe here: %v", err)
	}
	if !reached || !from.Equal(target) {
		t.Errorf("got from=%v reached=%v", from, reached)
	}
}
