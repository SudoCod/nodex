package mdns

import (
	"net"
	"reflect"
	"testing"

	"golang.org/x/net/dns/dnsmessage"
)

func name(s string) dnsmessage.Name { return dnsmessage.MustNewName(s) }

func hdr(n string, t dnsmessage.Type) dnsmessage.ResourceHeader {
	return dnsmessage.ResourceHeader{Name: name(n), Type: t, Class: dnsmessage.ClassINET, TTL: 120}
}

type rr struct {
	h    dnsmessage.ResourceHeader
	body any
}

// reply builds an mDNS response packet.
func reply(t *testing.T, answers, additionals []rr) []byte {
	t.Helper()
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{Response: true, Authoritative: true})
	add := func(r rr) error {
		switch body := r.body.(type) {
		case dnsmessage.PTRResource:
			return b.PTRResource(r.h, body)
		case dnsmessage.SRVResource:
			return b.SRVResource(r.h, body)
		case dnsmessage.TXTResource:
			return b.TXTResource(r.h, body)
		case dnsmessage.AResource:
			return b.AResource(r.h, body)
		}
		t.Fatalf("unsupported record %T", r.body)
		return nil
	}
	if err := b.StartAnswers(); err != nil {
		t.Fatal(err)
	}
	for _, r := range answers {
		if err := add(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := b.StartAdditionals(); err != nil {
		t.Fatal(err)
	}
	for _, r := range additionals {
		if err := add(r); err != nil {
			t.Fatal(err)
		}
	}
	msg, err := b.Finish()
	if err != nil {
		t.Fatal(err)
	}
	return msg
}

func a(ip string) dnsmessage.AResource {
	var r dnsmessage.AResource
	copy(r.A[:], net.ParseIP(ip).To4())
	return r
}

func TestCollector(t *testing.T) {
	c := newCollector()

	// Service enumeration replies.
	c.parse("192.0.2.10", reply(t, []rr{
		{hdr(servicesEnum, dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("_airplay._tcp.local.")}},
		{hdr(servicesEnum, dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("_raop._tcp.local.")}},
	}, nil))
	c.parse("192.0.2.20", reply(t, []rr{
		{hdr(servicesEnum, dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("_googlecast._tcp.local.")}},
	}, nil))
	if got := c.serviceTypes(); !reflect.DeepEqual(got, []string{"_airplay._tcp.local.", "_googlecast._tcp.local.", "_raop._tcp.local."}) {
		t.Fatalf("service types = %v", got)
	}

	// An Apple TV answering the AirPlay and RAOP browse.
	c.parse("192.0.2.10", reply(t, []rr{
		{hdr("_airplay._tcp.local.", dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("Living Room._airplay._tcp.local.")}},
		{hdr("_raop._tcp.local.", dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("A0B1C2D3E4F5@Living Room._raop._tcp.local.")}},
	}, []rr{
		{hdr("Living Room._airplay._tcp.local.", dnsmessage.TypeSRV), dnsmessage.SRVResource{Port: 7000, Target: name("Living-Room.local.")}},
		{hdr("Living Room._airplay._tcp.local.", dnsmessage.TypeTXT), dnsmessage.TXTResource{TXT: []string{"model=AppleTV11,1", "srcvers=670.6"}}},
		{hdr("Living-Room.local.", dnsmessage.TypeA), a("192.0.2.10")},
	}))

	// A Chromecast with a friendly name in TXT.
	c.parse("192.0.2.20", reply(t, []rr{
		{hdr("_googlecast._tcp.local.", dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("Chromecast-0a1b2c3d4e5f6a7b8c9d._googlecast._tcp.local.")}},
	}, []rr{
		{hdr("Chromecast-0a1b2c3d4e5f6a7b8c9d._googlecast._tcp.local.", dnsmessage.TypeTXT),
			dnsmessage.TXTResource{TXT: []string{"md=Chromecast", "fn=Bedroom TV\x07", "ve=05"}}},
	}))

	// A printer, and a host that answers for a different IP (ignored).
	c.parse("192.0.2.30", reply(t, []rr{
		{hdr("_ipp._tcp.local.", dnsmessage.TypePTR), dnsmessage.PTRResource{PTR: name("Office Printer._ipp._tcp.local.")}},
	}, []rr{
		{hdr("Office Printer._ipp._tcp.local.", dnsmessage.TypeTXT),
			dnsmessage.TXTResource{TXT: []string{"ty=Example LaserJet 400", "usb_MFG=Example", "product=(LaserJet 400)"}}},
		{hdr("other-host.local.", dnsmessage.TypeA), a("192.0.2.99")},
	}))

	got := c.result()
	want := map[string]*Device{
		"192.0.2.10": {IP: "192.0.2.10", Hostname: "Living-Room", Name: "Living Room", Model: "AppleTV11,1",
			Services: []string{"_airplay._tcp", "_raop._tcp"}},
		"192.0.2.20": {IP: "192.0.2.20", Name: "Bedroom TV", Model: "Chromecast", Services: []string{"_googlecast._tcp"}},
		"192.0.2.30": {IP: "192.0.2.30", Name: "Office Printer", Model: "Example LaserJet 400", Manufacturer: "Example",
			Services: []string{"_ipp._tcp"}},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d devices: %+v", len(got), got)
	}
	for ip, w := range want {
		if g := got[ip]; !reflect.DeepEqual(g, w) {
			t.Errorf("%s:\n got  %+v\n want %+v", ip, g, w)
		}
	}
}

func TestIgnoresQueriesAndGarbage(t *testing.T) {
	c := newCollector()
	q, err := query([]string{"_http._tcp.local."})
	if err != nil {
		t.Fatal(err)
	}
	c.parse("192.0.2.1", q)                  // a query, not a response
	c.parse("192.0.2.2", []byte{1, 2, 3, 4}) // malformed
	if len(c.result()) != 0 {
		t.Errorf("expected nothing, got %+v", c.result())
	}
}

func TestQueryPacket(t *testing.T) {
	msg, err := query([]string{"_airplay._tcp.local.", "_ipp._tcp.local."})
	if err != nil {
		t.Fatal(err)
	}
	var p dnsmessage.Parser
	h, err := p.Start(msg)
	if err != nil || h.Response {
		t.Fatalf("bad header %+v %v", h, err)
	}
	qs, err := p.AllQuestions()
	if err != nil || len(qs) != 2 || qs[0].Type != dnsmessage.TypePTR {
		t.Fatalf("questions = %+v %v", qs, err)
	}
}

func TestHelpers(t *testing.T) {
	if unescape(`Living\032Room`) != "Living Room" || unescape(`a\.b`) != "a.b" {
		t.Error("unescape")
	}
	for _, id := range []string{"0a1b2c3d4e5f6a7b", "I1QxTUX8n14AAA", "3F2504E0-4F89-11D3-9A0C-0305E82C3301"} {
		if !looksLikeID(id) {
			t.Errorf("looksLikeID(%q) = false", id)
		}
	}
	for _, name := range []string{"Living Room", "John's iPhone", "Office-Printer-2", "HomePod"} {
		if looksLikeID(name) {
			t.Errorf("looksLikeID(%q) = true", name)
		}
	}
	if !isServiceType("_ipp._tcp.local.") || isServiceType("Office._ipp._tcp.local.") {
		t.Error("isServiceType")
	}
}
