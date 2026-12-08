// Package ssdp finds UPnP devices (routers, TVs, media players, printers)
// and reads the description they publish about themselves.
//
// Search sends a single M-SEARCH for root devices from an ordinary port;
// devices reply by unicast. Nodex never joins the SSDP multicast group.
package ssdp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/ipv4"
)

// Response is one device's reply to a search.
type Response struct {
	IP       string
	Location string // URL of the device description, on the device itself
	Server   string
}

// Options controls a search.
type Options struct {
	Interface string
	// Allowed is checked immediately before the packet is sent.
	Allowed func() bool
	// Wait is how long to collect replies.
	Wait time.Duration
}

// ErrNotAllowed is returned when Options.Allowed refused the search.
var ErrNotAllowed = errors.New("ssdp: not allowed")

var group = &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}

// Request is the one packet Search sends.
const Request = "M-SEARCH * HTTP/1.1\r\n" +
	"HOST: 239.255.255.250:1900\r\n" +
	"MAN: \"ssdp:discover\"\r\n" +
	"MX: 2\r\n" +
	"ST: upnp:rootdevice\r\n" +
	"USER-AGENT: Nodex UPnP/1.1\r\n\r\n"

// Search sends one M-SEARCH and returns the replies, keyed by IP.
func Search(ctx context.Context, opts Options) (map[string]*Response, int, error) {
	if opts.Wait <= 0 {
		opts.Wait = 3 * time.Second
	}
	if opts.Allowed != nil && !opts.Allowed() {
		return nil, 0, ErrNotAllowed
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()
	pc := ipv4.NewPacketConn(conn)
	if ifi, err := net.InterfaceByName(opts.Interface); err == nil {
		_ = pc.SetMulticastInterface(ifi)
	}
	_ = pc.SetMulticastTTL(2)
	_ = pc.SetMulticastLoopback(false)

	if _, err := conn.WriteToUDP([]byte(Request), group); err != nil {
		return nil, 0, err
	}

	out := map[string]*Response{}
	buf := make([]byte, 4096)
	deadline := time.Now().Add(opts.Wait)
	for ctx.Err() == nil {
		_ = conn.SetReadDeadline(deadline)
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			break
		}
		ip := addr.IP.To4()
		if ip == nil {
			continue
		}
		if r, ok := parseResponse(ip, buf[:n]); ok {
			out[r.IP] = r
		}
	}
	return out, 1, nil
}

// parseResponse reads an SSDP reply. The description URL is only kept if
// it points at the device that replied.
func parseResponse(src net.IP, packet []byte) (*Response, bool) {
	resp, err := http.ReadResponse(bufio.NewReader(bytes.NewReader(packet)), nil)
	if err != nil {
		return nil, false
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	r := &Response{IP: src.String(), Server: clean(resp.Header.Get("Server"))}
	if loc, err := url.Parse(resp.Header.Get("Location")); err == nil && loc.Scheme == "http" && loc.Hostname() == r.IP {
		r.Location = loc.String()
	}
	return r, true
}

// Description is what a device says about itself in its UPnP description.
type Description struct {
	FriendlyName string
	Manufacturer string
	ModelName    string
	ModelNumber  string
	DeviceType   string // short form, e.g. "MediaRenderer"
	// WAN is the router's internet-connection service, if the device is
	// an internet gateway that publishes one.
	WAN *WANService
}

// WANService is the control endpoint of a gateway's WANIPConnection or
// WANPPPConnection service.
type WANService struct {
	Type       string // full service type, e.g. "urn:schemas-upnp-org:service:WANIPConnection:1"
	ControlURL string // absolute URL on the gateway itself
}

const maxDescription = 64 << 10

// safeClient talks only plain HTTP, through no proxy, follows no
// redirects and gives up quickly.
func safeClient() *http.Client {
	return &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("ssdp: redirects are not followed")
		},
	}
}

// onDevice parses rawURL and checks that it is plain HTTP to ip itself.
func onDevice(rawURL string, ip net.IP) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" || !net.ParseIP(u.Hostname()).Equal(ip) {
		return nil, fmt.Errorf("ssdp: refusing to contact %q for %s", rawURL, ip)
	}
	return u, nil
}

// Describe fetches a device description. It only talks to ip itself, over
// plain HTTP, with no proxy, no redirects, a short timeout and a size limit.
func Describe(ctx context.Context, location string, ip net.IP) (*Description, error) {
	u, err := onDevice(location, ip)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Nodex UPnP/1.1")
	resp, err := safeClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ssdp: %s", resp.Status)
	}
	d, err := parseDescription(io.LimitReader(resp.Body, maxDescription), u)
	if err != nil {
		return nil, err
	}
	if d.WAN != nil {
		if _, err := onDevice(d.WAN.ControlURL, ip); err != nil {
			d.WAN = nil // a control URL pointing elsewhere is never used
		}
	}
	return d, nil
}

type xmlService struct {
	ServiceType string `xml:"serviceType"`
	ControlURL  string `xml:"controlURL"`
}

type xmlDevice struct {
	DeviceType   string       `xml:"deviceType"`
	FriendlyName string       `xml:"friendlyName"`
	Manufacturer string       `xml:"manufacturer"`
	ModelName    string       `xml:"modelName"`
	ModelNumber  string       `xml:"modelNumber"`
	Services     []xmlService `xml:"serviceList>service"`
	Devices      []xmlDevice  `xml:"deviceList>device"`
}

// maxDepth bounds how deep nested devices are searched.
const maxDepth = 4

func findWAN(d *xmlDevice, depth int) *xmlService {
	if depth > maxDepth {
		return nil
	}
	for i := range d.Services {
		t := d.Services[i].ServiceType
		if strings.HasPrefix(t, "urn:schemas-upnp-org:service:WANIPConnection:") ||
			strings.HasPrefix(t, "urn:schemas-upnp-org:service:WANPPPConnection:") {
			return &d.Services[i]
		}
	}
	for i := range d.Devices {
		if s := findWAN(&d.Devices[i], depth+1); s != nil {
			return s
		}
	}
	return nil
}

// parseDescription reads a description fetched from base.
func parseDescription(r io.Reader, base *url.URL) (*Description, error) {
	var doc struct {
		URLBase string    `xml:"URLBase"`
		Device  xmlDevice `xml:"device"`
	}
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	d := &Description{
		FriendlyName: clean(doc.Device.FriendlyName),
		Manufacturer: clean(doc.Device.Manufacturer),
		ModelName:    clean(doc.Device.ModelName),
		ModelNumber:  clean(doc.Device.ModelNumber),
		DeviceType:   clean(shortType(doc.Device.DeviceType)),
	}
	if *d == (Description{}) {
		return nil, errors.New("ssdp: empty description")
	}
	if s := findWAN(&doc.Device, 0); s != nil && base != nil {
		ref := base
		if doc.URLBase != "" {
			if b, err := url.Parse(strings.TrimSpace(doc.URLBase)); err == nil {
				ref = base.ResolveReference(b)
			}
		}
		if c, err := url.Parse(strings.TrimSpace(s.ControlURL)); err == nil && s.ControlURL != "" {
			d.WAN = &WANService{Type: strings.TrimSpace(s.ServiceType), ControlURL: ref.ResolveReference(c).String()}
		}
	}
	return d, nil
}

// maxSOAPReply limits how much of a SOAP reply is read.
const maxSOAPReply = 16 << 10

// ExternalIP asks a gateway for the address it uses on the internet side,
// with one UPnP GetExternalIPAddress request to the gateway itself.
func ExternalIP(ctx context.Context, wan WANService, ip net.IP) (net.IP, error) {
	u, err := onDevice(wan.ControlURL, ip)
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(wan.Type, "urn:schemas-upnp-org:service:WAN") || strings.ContainsAny(wan.Type, "<>&\"\r\n") {
		return nil, fmt.Errorf("ssdp: unexpected service type %q", wan.Type)
	}
	body := `<?xml version="1.0"?>` +
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">` +
		`<s:Body><u:GetExternalIPAddress xmlns:u="` + wan.Type + `"/></s:Body></s:Envelope>`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"`+wan.Type+`#GetExternalIPAddress"`)
	req.Header.Set("User-Agent", "Nodex UPnP/1.1")
	resp, err := safeClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ssdp: %s", resp.Status)
	}
	return parseExternalIP(io.LimitReader(resp.Body, maxSOAPReply))
}

func parseExternalIP(r io.Reader) (net.IP, error) {
	dec := xml.NewDecoder(r)
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("ssdp: no external address in reply: %w", err)
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "NewExternalIPAddress" {
			continue
		}
		var v string
		if err := dec.DecodeElement(&v, &se); err != nil {
			return nil, err
		}
		ip := net.ParseIP(strings.TrimSpace(v))
		if ip == nil || ip.IsUnspecified() {
			return nil, errors.New("ssdp: gateway reported no external address")
		}
		return ip, nil
	}
}

// shortType turns "urn:schemas-upnp-org:device:MediaRenderer:1" into "MediaRenderer".
func shortType(t string) string {
	parts := strings.Split(t, ":")
	if len(parts) >= 5 && parts[2] == "device" {
		return parts[3]
	}
	return ""
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > 80 {
		s = string(r[:80])
	}
	return s
}
