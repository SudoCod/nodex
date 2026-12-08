package ssdp

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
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
	d, err := parseDescription(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	want := Description{FriendlyName: "Living Room TV", Manufacturer: "Example Electronics", ModelName: "Example TV 55", ModelNumber: "EX55", DeviceType: "MediaRenderer"}
	if *d != want {
		t.Errorf("got %+v", *d)
	}
	if _, err := parseDescription(strings.NewReader("<root></root>")); err == nil {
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
