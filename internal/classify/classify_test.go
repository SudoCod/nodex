package classify

import "testing"

func TestClassify(t *testing.T) {
	cases := []struct {
		name string
		in   Input
		typ  string
		conn string
	}{
		{"gateway", Input{IsGateway: true, Vendor: "Arcadyan Corporation"}, Router, Uplink},
		{"isp hub", Input{Vendor: "Vantiva Connected Home - Technologies Telco", Hostname: "EtisalatHub.lan"}, AccessPoint, Wired},
		{"iphone by hostname", Input{Vendor: "Apple, Inc.", Hostname: "Johns-iPhone"}, Phone, WiFi},
		{"macbook by hostname", Input{Vendor: "Apple, Inc.", Hostname: "Johns-MacBook-Pro.lan"}, Laptop, WiFi},
		{"apple without hostname", Input{Vendor: "Apple, Inc."}, Phone, WiFi},
		{"randomized", Input{RandomizedMAC: true}, Phone, WiFi},
		{"randomized laptop", Input{RandomizedMAC: true, Hostname: "work-laptop"}, Laptop, WiFi},
		{"printer", Input{Vendor: "Seiko Epson Corporation"}, Printer, NotKnown},
		{"hp printer hostname", Input{Vendor: "HP Inc.", Hostname: "HP3C2AF4"}, Printer, NotKnown},
		{"esp iot", Input{Vendor: "Espressif Inc."}, IoT, WiFi},
		{"nas", Input{Vendor: "Synology Incorporated"}, NAS, Wired},
		{"self on wifi", Input{IsSelf: true, Vendor: "Intel Corporate", SelfOnWiFi: true}, Laptop, WiFi},
		{"self wired desktop", Input{IsSelf: true, Hostname: "my-desktop"}, Desktop, Wired},
		{"unknown", Input{Vendor: "Shark Multimedia Inc."}, Unknown, NotKnown},
		{"tv", Input{Vendor: "LG Electronics"}, TV, NotKnown},
		{"console", Input{Hostname: "PS5-123"}, Console, NotKnown},
	}
	for _, c := range cases {
		r := Classify(c.in)
		if r.Type != c.typ || r.Connection != c.conn {
			t.Errorf("%s: got %s/%s, want %s/%s", c.name, r.Type, r.Connection, c.typ, c.conn)
		}
	}
}

func TestLabel(t *testing.T) {
	if Label(Laptop) != "Laptop" || Label(AccessPoint) != "Access point" || Label("") != "Unknown" {
		t.Error("unexpected labels")
	}
}
