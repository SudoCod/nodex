package main

import "testing"

func TestParseAddrs(t *testing.T) {
	tests := []struct {
		in        string
		addrs     int
		extra     int
		hostCheck bool
		wantErr   bool
	}{
		{in: "127.0.0.1:7878", addrs: 1, hostCheck: true},
		{in: "127.0.0.1:7878, 100.64.0.7:7878", addrs: 2, extra: 1, hostCheck: true},
		{in: "127.0.0.1:7878,[fd7a:115c:a1e0::7]:7878,127.0.0.1:7878", addrs: 2, extra: 1, hostCheck: true},
		{in: "0.0.0.0:7878", addrs: 1, hostCheck: false},
		{in: "127.0.0.1:7878,myhost.example:7878", addrs: 2, hostCheck: false},
		{in: "127.0.0.1", wantErr: true},
		{in: " , ", wantErr: true},
	}
	for _, tt := range tests {
		addrs, extra, hostCheck, err := parseAddrs(tt.in)
		if tt.wantErr {
			if err == nil {
				t.Errorf("%q: want error", tt.in)
			}
			continue
		}
		if err != nil || len(addrs) != tt.addrs || len(extra) != tt.extra || hostCheck != tt.hostCheck {
			t.Errorf("%q: got %v %v %v %v", tt.in, addrs, extra, hostCheck, err)
		}
	}
}
