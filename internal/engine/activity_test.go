package engine

import (
	"context"
	"net"
	"testing"

	"github.com/SudoCod/nodex/internal/netinfo"
	"github.com/SudoCod/nodex/internal/policy"
)

func TestActivityLogKeepsTheNewestLines(t *testing.T) {
	a := newActivityLog(3)
	for i := 0; i < 5; i++ {
		a.add(Line{Op: "agent", Text: "x"})
	}
	lines := a.since(0)
	if len(lines) != 3 || lines[0].ID != 3 || lines[2].ID != 5 {
		t.Fatalf("got %+v", lines)
	}
	if got := a.since(4); len(got) != 1 || got[0].ID != 5 {
		t.Errorf("since(4) = %+v", got)
	}
}

func TestEveryProbeIsShownInTheConsole(t *testing.T) {
	e := testEngine(Config{ProbeRate: 10})
	probes := 0
	e.nudge = func(net.IP) { probes++ }
	_, subnet, _ := net.ParseCIDR("203.0.113.0/29")
	info := &netinfo.Info{Interface: "test0", IP: net.ParseIP("203.0.113.1").To4(), CIDR: subnet, Gateway: net.ParseIP("203.0.113.6")}
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive

	e.sweepPass(context.Background(), info)

	shown, sent := 0, 0
	for _, l := range e.Activity(0) {
		if l.Op == "probe" {
			shown++
		}
		sent += l.Sent
	}
	if probes == 0 || shown != probes || sent != probes {
		t.Errorf("sent %d probes, console shows %d probe lines and %d packets", probes, shown, sent)
	}
}
