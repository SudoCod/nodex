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
		{"apple tv by model", Input{Vendor: "Apple, Inc.", Model: "AppleTV11,1", Services: []string{"_airplay._tcp", "_raop._tcp"}}, TV, NotKnown},
		{"homepod by model", Input{Vendor: "Apple, Inc.", Model: "AudioAccessory5,1"}, Speaker, WiFi},
		{"mac by model", Input{Vendor: "Apple, Inc.", Model: "MacBookPro18,3"}, Laptop, WiFi},
		{"printer by service", Input{Vendor: "Some Corp", Services: []string{"_ipp._tcp", "_http._tcp"}}, Printer, NotKnown},
		{"speaker by raop only", Input{Vendor: "Apple, Inc.", Services: []string{"_raop._tcp"}}, Speaker, WiFi},
		{"cast tv", Input{Vendor: "Google, Inc.", Model: "Chromecast", Services: []string{"_googlecast._tcp"}}, TV, NotKnown},
		{"nest speaker", Input{Vendor: "Google, Inc.", Model: "Google Nest Mini", Services: []string{"_googlecast._tcp"}}, Speaker, WiFi},
		{"upnp renderer", Input{Vendor: "Shark Multimedia Inc.", Services: []string{"upnp:MediaRenderer"}}, TV, NotKnown},
		{"homekit", Input{Services: []string{"_hap._tcp"}}, IoT, WiFi},
		{"tv by friendly name", Input{Vendor: "Unknown Co", Name: "Living Room TV"}, TV, NotKnown},
		{"model beats vendor", Input{Vendor: "Intel Corporate", Model: "Example LaserJet 400"}, Printer, NotKnown},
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
