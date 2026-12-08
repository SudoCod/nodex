package arp

import (
	"strings"
	"testing"
)

func check(t *testing.T, got []Entry, want []Entry) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d entries %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if !got[i].IP.Equal(want[i].IP) || got[i].MAC != want[i].MAC || got[i].Interface != want[i].Interface {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func entry(ip, m, iface string) Entry {
	e, _ := newEntry(ip, m, iface)
	return e
}

func TestParseLinux(t *testing.T) {
	in := `IP address       HW type     Flags       HW address            Mask     Device
192.168.1.1      0x1         0x2         a0:b1:c2:d3:e4:f5     *        wlan0
192.168.1.20     0x1         0x0         00:00:00:00:00:00     *        wlan0
192.168.1.30     0x1         0x2         da:a1:19:00:00:01     *        wlan0
`
	check(t, parseLinux(strings.NewReader(in)), []Entry{
		entry("192.168.1.1", "a0:b1:c2:d3:e4:f5", "wlan0"),
		entry("192.168.1.30", "da:a1:19:00:00:01", "wlan0"),
	})
}

func TestParseBSD(t *testing.T) {
	in := `? (192.168.1.1) at a0:b1:c2:d3:e4:f5 on en0 ifscope [ethernet]
? (192.168.1.9) at (incomplete) on en0 ifscope [ethernet]
? (192.168.1.40) at 4:5:6:7:8:9 on en0 ifscope [ethernet]
? (224.0.0.251) at 1:0:5e:0:0:fb on en0 ifscope permanent [ethernet]
? (192.168.1.255) at ff:ff:ff:ff:ff:ff on en0 ifscope [ethernet]
`
	check(t, parseBSD(strings.NewReader(in)), []Entry{
		entry("192.168.1.1", "a0:b1:c2:d3:e4:f5", "en0"),
		entry("192.168.1.40", "04:05:06:07:08:09", "en0"),
	})
}

func TestParseWindows(t *testing.T) {
	in := `
Interface: 192.168.1.5 --- 0xb
  Internet Address      Physical Address      Type
  192.168.1.1           a0-b1-c2-d3-e4-f5     dynamic
  192.168.1.255         ff-ff-ff-ff-ff-ff     static
  224.0.0.22            01-00-5e-00-00-16     static

Interface: 10.0.0.2 --- 0x4
  Internet Address      Physical Address      Type
  10.0.0.1              00-11-22-33-44-55     dynamic
`
	check(t, parseWindows(strings.NewReader(in)), []Entry{
		entry("192.168.1.1", "a0:b1:c2:d3:e4:f5", "192.168.1.5"),
		entry("10.0.0.1", "00:11:22:33:44:55", "10.0.0.2"),
	})
}
