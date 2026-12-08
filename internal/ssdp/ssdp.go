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
}

const maxDescription = 64 << 10

// Describe fetches a device description. It only talks to ip itself, over
// plain HTTP, with no proxy, no redirects, a short timeout and a size limit.
func Describe(ctx context.Context, location string, ip net.IP) (*Description, error) {
	u, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	if u.Scheme != "http" || !net.ParseIP(u.Hostname()).Equal(ip) {
		return nil, fmt.Errorf("ssdp: refusing to fetch %q from %s", location, ip)
	}
	client := &http.Client{
		Timeout:   3 * time.Second,
		Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("ssdp: redirects are not followed")
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Nodex UPnP/1.1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("ssdp: %s", resp.Status)
	}
	return parseDescription(io.LimitReader(resp.Body, maxDescription))
}

func parseDescription(r io.Reader) (*Description, error) {
	var doc struct {
		Device struct {
			DeviceType   string `xml:"deviceType"`
			FriendlyName string `xml:"friendlyName"`
			Manufacturer string `xml:"manufacturer"`
			ModelName    string `xml:"modelName"`
			ModelNumber  string `xml:"modelNumber"`
		} `xml:"device"`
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
	return d, nil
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
