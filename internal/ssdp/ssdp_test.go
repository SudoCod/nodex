package ssdp

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestParseResponse(t *testing.T) {
	src := net.ParseIP("192.0.2.40")
	ok := "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nLOCATION: http://192.0.2.40:49152/desc.xml\r\n" +
		"SERVER: Linux/5.4 UPnP/1.0 Example/1.0\r\nST: upnp:rootdevice\r\nUSN: uuid:x::upnp:rootdevice\r\n\r\n"
	r, good := parseResponse(src, []byte(ok))
	if !good || r.Location != "http://192.0.2.40:49152/desc.xml" || r.Server != "Linux/5.4 UPnP/1.0 Example/1.0" {
		t.Fatalf("got %+v %v", r, good)
	}

	// A description URL on another host must be dropped.
	other := strings.Replace(ok, "192.0.2.40:49152", "198.51.100.7", 1)
	if r, _ := parseResponse(src, []byte(other)); r.Location != "" {
		t.Errorf("kept foreign location %q", r.Location)
	}
	if _, good := parseResponse(src, []byte("garbage")); good {
		t.Error("accepted garbage")
	}
}

const sample = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>Living Room TV</friendlyName>
    <manufacturer>Example Electronics</manufacturer>
    <modelName>Example TV 55</modelName>
    <modelNumber>EX55</modelNumber>
    <serialNumber>SHOULD-NOT-BE-STORED</serialNumber>
  </device>
</root>`

func TestParseDescription(t *testing.T) {
	d, err := parseDescription(strings.NewReader(sample), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Description{FriendlyName: "Living Room TV", Manufacturer: "Example Electronics", ModelName: "Example TV 55", ModelNumber: "EX55", DeviceType: "MediaRenderer"}
	if *d != want {
		t.Errorf("got %+v", *d)
	}
	if _, err := parseDescription(strings.NewReader("<root></root>"), nil); err == nil {
		t.Error("expected error for empty description")
	}
}

func TestDescribeSafety(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/desc.xml":
			fmt.Fprint(w, sample)
		case "/redirect":
			http.Redirect(w, r, "/desc.xml", http.StatusFound)
		case "/huge":
			fmt.Fprint(w, `<root><device><friendlyName>`+strings.Repeat("x", 200<<10)+`</friendlyName></device></root>`)
		}
	}))
	defer srv.Close()
	ip := net.ParseIP("127.0.0.1")
	ctx := context.Background()

	if d, err := Describe(ctx, srv.URL+"/desc.xml", ip); err != nil || d.FriendlyName != "Living Room TV" {
		t.Fatalf("describe: %+v %v", d, err)
	}
	if _, err := Describe(ctx, srv.URL+"/redirect", ip); err == nil {
		t.Error("followed a redirect")
	}
	if _, err := Describe(ctx, srv.URL+"/huge", ip); err == nil {
		t.Error("read past the size limit")
	}
	if _, err := Describe(ctx, srv.URL+"/desc.xml", net.ParseIP("192.0.2.1")); err == nil {
		t.Error("fetched from a host other than the device")
	}
	if _, err := Describe(ctx, strings.Replace(srv.URL, "http", "https", 1)+"/desc.xml", ip); err == nil {
		t.Error("accepted a non-http scheme")
	}
}

func TestRequestIsSingleSmallPacket(t *testing.T) {
	if len(Request) > 200 || !strings.Contains(Request, "ST: upnp:rootdevice") {
		t.Errorf("unexpected request:\n%s", Request)
	}
}

const gatewaySample = `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType>
    <friendlyName>Example Router</friendlyName>
    <manufacturer>Example Networks</manufacturer>
    <deviceList>
      <device>
        <deviceType>urn:schemas-upnp-org:device:WANDevice:1</deviceType>
        <friendlyName>WAN</friendlyName>
        <deviceList>
          <device>
            <deviceType>urn:schemas-upnp-org:device:WANConnectionDevice:1</deviceType>
            <friendlyName>WAN connection</friendlyName>
            <serviceList>
              <service>
                <serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType>
                <controlURL>/ctl/IPConn</controlURL>
              </service>
            </serviceList>
          </device>
        </deviceList>
      </device>
    </deviceList>
  </device>
</root>`

func TestParseDescriptionFindsWANService(t *testing.T) {
	base, _ := url.Parse("http://192.0.2.1:5000/rootDesc.xml")
	d, err := parseDescription(strings.NewReader(gatewaySample), base)
	if err != nil {
		t.Fatal(err)
	}
	if d.DeviceType != "InternetGatewayDevice" || d.WAN == nil {
		t.Fatalf("got %+v", d)
	}
	if d.WAN.ControlURL != "http://192.0.2.1:5000/ctl/IPConn" || d.WAN.Type != "urn:schemas-upnp-org:service:WANIPConnection:1" {
		t.Errorf("WAN = %+v", d.WAN)
	}
	if d, _ := parseDescription(strings.NewReader(sample), base); d.WAN != nil {
		t.Errorf("TV has a WAN service: %+v", d.WAN)
	}
}

func TestExternalIP(t *testing.T) {
	var action, ctype string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		action, ctype = r.Header.Get("SOAPAction"), r.Header.Get("Content-Type")
		switch r.URL.Path {
		case "/ctl/IPConn":
			fmt.Fprint(w, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>`+
				`<u:GetExternalIPAddressResponse xmlns:u="urn:schemas-upnp-org:service:WANIPConnection:1">`+
				`<NewExternalIPAddress>203.0.113.77</NewExternalIPAddress></u:GetExternalIPAddressResponse></s:Body></s:Envelope>`)
		case "/empty":
			fmt.Fprint(w, `<s:Envelope><s:Body><NewExternalIPAddress></NewExternalIPAddress></s:Body></s:Envelope>`)
		case "/redirect":
			http.Redirect(w, r, "http://198.51.100.1/", http.StatusFound)
		}
	}))
	defer srv.Close()
	local := net.ParseIP("127.0.0.1")
	svc := "urn:schemas-upnp-org:service:WANIPConnection:1"

	ip, err := ExternalIP(context.Background(), WANService{Type: svc, ControlURL: srv.URL + "/ctl/IPConn"}, local)
	if err != nil || ip.String() != "203.0.113.77" {
		t.Fatalf("got %v, %v", ip, err)
	}
	if action != `"`+svc+`#GetExternalIPAddress"` || !strings.HasPrefix(ctype, "text/xml") {
		t.Errorf("SOAPAction %q, Content-Type %q", action, ctype)
	}
	for _, tc := range []struct {
		name string
		wan  WANService
	}{
		{"empty answer", WANService{Type: svc, ControlURL: srv.URL + "/empty"}},
		{"redirect", WANService{Type: svc, ControlURL: srv.URL + "/redirect"}},
		{"other host", WANService{Type: svc, ControlURL: "http://198.51.100.1/ctl"}},
		{"https", WANService{Type: svc, ControlURL: strings.Replace(srv.URL, "http", "https", 1) + "/ctl/IPConn"}},
		{"odd service type", WANService{Type: `urn:schemas-upnp-org:service:WANIPConnection:1"/><x`, ControlURL: srv.URL + "/ctl/IPConn"}},
	} {
		if ip, err := ExternalIP(context.Background(), tc.wan, local); err == nil {
			t.Errorf("%s: got %v, want error", tc.name, ip)
		}
	}
}
