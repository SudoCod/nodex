package conns

import (
	"strings"
	"testing"
)

// Anonymised samples of real output.
const linuxTCP = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0016 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 16040 1 0000000000000000 100 0 0 10 0
   1: 0100007F:97E3 0100007F:1F90 01 00000000:00000000 00:00000000 00000000  1000        0 6048 1 0000000000000000 20 4 30 10 -1
   2: 0501A8C0:D431 4D7100CB:01BB 01 00000000:00000000 02:00000A3B 00000000  1000        0 7001 2 0000000000000000 20 4 30 10 -1
   3: 0501A8C0:0016 0A01A8C0:E2A0 01 00000000:00000000 02:00000A3B 00000000     0        0 7002 2 0000000000000000 20 4 30 10 -1
   4: 0501A8C0:D432 4D7100CB:0050 06 00000000:00000000 03:00000A3B 00000000     0        0 0 3 0000000000000000
   5: 0501A8C0:D433 4D7100CB:0050 02 00000000:00000000 01:00000A3B 00000000  1000        0 7003 1 0000000000000000 400 0 0 2 -1
`

const linuxTCP6 = `  sl  local_address                         remote_address                        st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000000000000000000000000000:0016 00000000000000000000000000000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 16042 1 0000000000000000 100 0 0 10 0
   1: B80D0120000000000000000002000000:D500 B80D0120000000000000000053000000:01BB 01 00000000:00000000 02:00000A3B 00000000  1000        0 9001 2 0000000000000000 20 4 30 10 -1
   2: 0000000000000000FFFF00000501A8C0:D501 0000000000000000FFFF00004D7100CB:03E1 01 00000000:00000000 02:00000A3B 00000000  1000        0 9002 2 0000000000000000 20 4 30 10 -1
`

func TestParseLinux(t *testing.T) {
	got := parseLinux(strings.NewReader(linuxTCP))
	want := []struct {
		local, remote string
		service       string
	}{
		{"192.168.1.5", "203.0.113.77", "443"},
		{"192.168.1.5", "192.168.1.10", "in:22"},
		{"192.168.1.5", "203.0.113.77", "80"}, // TIME_WAIT
	}
	if len(got) != len(want) {
		t.Fatalf("got %d connections: %+v", len(got), got)
	}
	for i, w := range want {
		if got[i].Local.String() != w.local || got[i].Remote.String() != w.remote || got[i].Service() != w.service {
			t.Errorf("%d: got %v:%d → %v:%d (%s)", i, got[i].Local, got[i].LocalPort, got[i].Remote, got[i].RemotePort, got[i].Service())
		}
	}

	got6 := parseLinux(strings.NewReader(linuxTCP6))
	if len(got6) != 2 {
		t.Fatalf("got %+v", got6)
	}
	if got6[0].Remote.String() != "2001:db8::53" || got6[0].RemotePort != 443 {
		t.Errorf("ipv6: %v:%d", got6[0].Remote, got6[0].RemotePort)
	}
	if got6[1].Remote.String() != "203.0.113.77" || got6[1].RemotePort != 993 {
		t.Errorf("mapped ipv4: %v:%d", got6[1].Remote, got6[1].RemotePort)
	}
}

const macNetstat = `Active Internet connections (including servers)
Proto Recv-Q Send-Q  Local Address          Foreign Address        (state)
tcp4       0      0  192.168.1.5.52345      203.0.113.77.443       ESTABLISHED
tcp6       0      0  2001:db8::2.52346      2001:db8::53.443       ESTABLISHED
tcp6       0      0  fe80::1%lo0.1024       fe80::1%lo0.1025       ESTABLISHED
tcp4       0      0  127.0.0.1.8080         127.0.0.1.52000        ESTABLISHED
tcp4       0      0  *.22                   *.*                    LISTEN
tcp4       0      0  192.168.1.5.22         192.168.1.10.58000     ESTABLISHED
`

func TestParseBSD(t *testing.T) {
	got := parseNetstat(strings.NewReader(macNetstat), splitDot)
	// fe80::1%lo0 is link-local, not loopback, so it's kept here; the
	// engine drops non-internet addresses.
	if len(got) != 4 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[0].Remote.String() != "203.0.113.77" || got[0].Service() != "443" {
		t.Errorf("first: %+v", got[0])
	}
	if got[1].Remote.String() != "2001:db8::53" || got[1].RemotePort != 443 {
		t.Errorf("ipv6: %+v", got[1])
	}
	if got[3].Remote.String() != "192.168.1.10" || got[3].Service() != "in:22" {
		t.Errorf("inbound: %+v", got[3])
	}
}

const windowsNetstat = `
Active Connections

  Proto  Local Address          Foreign Address        State
  TCP    0.0.0.0:135            0.0.0.0:0              LISTENING
  TCP    192.168.1.5:52345      203.0.113.77:443       ESTABLISHED
  TCP    192.168.1.5:52346      203.0.113.78:443       HERGESTELLT
  TCP    127.0.0.1:52000        127.0.0.1:8080         ESTABLISHED

Active Connections

  Proto  Local Address          Foreign Address        State
  TCP    [::]:135               [::]:0                 LISTENING
  TCP    [2001:db8::2]:52347    [2001:db8::53]:443     ESTABLISHED
`

func TestParseWindows(t *testing.T) {
	got := parseNetstat(strings.NewReader(windowsNetstat), splitColon)
	if len(got) != 3 {
		t.Fatalf("got %d: %+v", len(got), got)
	}
	if got[1].Remote.String() != "203.0.113.78" {
		t.Errorf("localised state line not parsed: %+v", got[1])
	}
	if got[2].Remote.String() != "2001:db8::53" || got[2].RemotePort != 443 {
		t.Errorf("ipv6: %+v", got[2])
	}
}
