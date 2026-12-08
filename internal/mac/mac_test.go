package mac

import "testing"

func TestNormalize(t *testing.T) {
	cases := []struct {
		in   string
		want string
		ok   bool
	}{
		{"A0-B1-C2-D3-E4-F5", "a0:b1:c2:d3:e4:f5", true},
		{"a0:b1:c2:d3:e4:f5", "a0:b1:c2:d3:e4:f5", true},
		{"a:b1:c2:3:e4:f5", "0a:b1:c2:03:e4:f5", true},
		{"a0b1.c2d3.e4f5", "a0:b1:c2:d3:e4:f5", true},
		{"00:00:00:00:00:00", "", false},
		{"(incomplete)", "", false},
		{"a0:b1:c2:d3:e4", "", false},
		{"zz:b1:c2:d3:e4:f5", "", false},
		{"a0b:1:c2:d3:e4:f5", "", false},
	}
	for _, c := range cases {
		got, ok := Normalize(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("Normalize(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestClassify(t *testing.T) {
	if !IsUnicast("a0:b1:c2:d3:e4:f5") {
		t.Error("expected unicast")
	}
	if IsUnicast("01:00:5e:00:00:fb") || IsUnicast("ff:ff:ff:ff:ff:ff") {
		t.Error("expected multicast/broadcast to be non-unicast")
	}
	if !IsLocallyAdministered("da:a1:19:00:00:01") {
		t.Error("expected locally administered")
	}
	if IsLocallyAdministered("a0:b1:c2:d3:e4:f5") {
		t.Error("expected globally unique")
	}
	if got := OUI("a0:b1:c2:d3:e4:f5"); got != "A0B1C2" {
		t.Errorf("OUI = %q", got)
	}
}
