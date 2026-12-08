package engine

import (
	"context"
	"errors"
	"net"
	"testing"

	"github.com/SudoCod/nodex/internal/arp"
	"github.com/SudoCod/nodex/internal/netbios"
	"github.com/SudoCod/nodex/internal/policy"
)

func neighbourTable() func(context.Context) ([]arp.Entry, error) {
	return func(context.Context) ([]arp.Entry, error) {
		return []arp.Entry{
			{IP: net.ParseIP("203.0.113.10").To4(), MAC: "a0:b1:c2:d3:e4:01"},
			{IP: net.ParseIP("203.0.113.11").To4(), MAC: "a0:b1:c2:d3:e4:02"},
			{IP: net.ParseIP("198.51.100.7").To4(), MAC: "a0:b1:c2:d3:e4:03"}, // other subnet: never asked
		}, nil
	}
}

func TestAskNetBIOSNames(t *testing.T) {
	e := testEngine(Config{ProbeRate: 10})
	info := announceInfo()
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive
	e.table = neighbourTable()

	var asked []string
	e.ask.nbstat = func(_ context.Context, ip net.IP) (*netbios.Status, error) {
		asked = append(asked, ip.String())
		if ip.String() == "203.0.113.10" {
			return &netbios.Status{Name: "DESKTOP-AB12CD", Workgroup: "WORKGROUP"}, nil
		}
		return nil, errors.New("no reply")
	}

	if sent := e.askNetBIOSNames(context.Background(), info); sent != 2 || len(asked) != 2 {
		t.Fatalf("sent %d, asked %v; want the 2 in-subnet neighbours", sent, asked)
	}
	if n := e.netbiosNameFor("a0:b1:c2:d3:e4:01"); n != "DESKTOP-AB12CD" {
		t.Errorf("name = %q", n)
	}
	if n := e.netbiosNameFor("a0:b1:c2:d3:e4:02"); n != "" {
		t.Errorf("silent device got name %q", n)
	}

	// Answers and silence are both cached: nothing is sent again today.
	if sent := e.askNetBIOSNames(context.Background(), info); sent != 0 || len(asked) != 2 {
		t.Errorf("second pass sent %d, asked %v", sent, asked)
	}
}

func TestAskNetBIOSNamesRespectsPermission(t *testing.T) {
	for _, mode := range []string{policy.ModePending, policy.ModePassive, policy.ModeIgnored} {
		e := testEngine(Config{ProbeRate: 10})
		info := announceInfo()
		e.key = info.Key()
		e.status.AgreementAccepted = true
		e.status.CurrentMode = mode
		e.table = neighbourTable()
		// testEngine's nbstat panics if called.
		if sent := e.askNetBIOSNames(context.Background(), info); sent != 0 {
			t.Errorf("mode %q: sent %d queries", mode, sent)
		}
	}
}

func TestAskNetBIOSNamesStopsWhenModeChanges(t *testing.T) {
	e := testEngine(Config{ProbeRate: 10})
	info := announceInfo()
	e.key = info.Key()
	e.status.AgreementAccepted = true
	e.status.CurrentMode = policy.ModeActive
	e.table = neighbourTable()
	calls := 0
	e.ask.nbstat = func(context.Context, net.IP) (*netbios.Status, error) {
		calls++
		e.SetNetworkMode(0, policy.ModePassive) // user switches to passive mid-pass
		return nil, errors.New("no reply")
	}
	if sent := e.askNetBIOSNames(context.Background(), info); sent != 1 || calls != 1 {
		t.Errorf("sent %d (calls %d) after switching to passive; want 1", sent, calls)
	}
}
