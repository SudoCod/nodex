package netid

import "testing"

func TestFingerprint(t *testing.T) {
	a := Fingerprint("a0:b1:c2:d3:e4:f5", "192.168.1.0/24", "192.168.1.1", "Home")
	b := Fingerprint("a0:b1:c2:d3:e4:f5", "192.168.1.0/24", "192.168.1.1", "Home-5G")
	if a != b {
		t.Error("same router and subnet should give the same fingerprint regardless of SSID band")
	}
	c := Fingerprint("11:22:33:44:55:66", "192.168.1.0/24", "192.168.1.1", "Home")
	if a == c {
		t.Error("different routers must give different fingerprints")
	}
	d := Fingerprint("", "192.168.1.0/24", "192.168.1.1", "Cafe")
	e := Fingerprint("", "192.168.1.0/24", "192.168.1.1", "Hotel")
	if d == e {
		t.Error("fallback fingerprint should include the SSID")
	}
	if len(a) != 16 {
		t.Errorf("unexpected length %d", len(a))
	}
}
