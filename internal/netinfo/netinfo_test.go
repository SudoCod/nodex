package netinfo

import "testing"

func TestParseNmcli(t *testing.T) {
	out := "no:Neighbour:wlan0\nyes:Cafe\\:Guest:wlan0\n"
	if got := parseNmcli(out, "wlan0"); got != "Cafe:Guest" {
		t.Errorf("got %q", got)
	}
	if got := parseNmcli(out, "eth0"); got != "" {
		t.Errorf("wrong interface matched: %q", got)
	}
}

func TestSSIDPatterns(t *testing.T) {
	iw := "Connected to a0:b1:c2:d3:e4:f5 (on wlan0)\n\tSSID: Home Net\n\tfreq: 5180\n"
	if m := iwSSID.FindStringSubmatch(iw); m == nil || m[1] != "Home Net" {
		t.Errorf("iw: %v", m)
	}
	iwctl := "                                 Station: wlan0\n  State                 connected\n  Connected network     Home Net\n"
	if m := iwctlSSID.FindStringSubmatch(iwctl); m == nil || m[1] != "Home Net" {
		t.Errorf("iwctl: %v", m)
	}
	win := "    Name                   : Wi-Fi\r\n    SSID                   : Home Net\r\n    BSSID                  : a0:b1:c2:d3:e4:f5\r\n"
	if m := winSSID.FindStringSubmatch(win); m == nil || m[1] != "Home Net" {
		t.Errorf("windows: %v", m)
	}
}
