// Package mdns asks devices on the local network to describe themselves
// using Multicast DNS (Bonjour / DNS-SD).
//
// Like the operating system's own Bonjour service, Nodex sends its questions
// from the mDNS port and devices answer on the mDNS multicast address. Host
// firewalls allow these answers by default. Nodex joins the mDNS group only
// for the few seconds of a browse, and reads only mDNS responses during that
// time. If the mDNS port can't be shared, it falls back to asking from an
// ordinary port, which makes devices answer by unicast (RFC 6762 §6.7).
package mdns

import (
	"context"
	"errors"
	"net"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// Device is what one host said about itself.
type Device struct {
	IP           string
	Hostname     string
	Name         string // friendly name, e.g. "Living Room TV"
	Model        string
	Manufacturer string
	Services     []string // e.g. "_airplay._tcp"
}

// Options controls a browse.
type Options struct {
	// Interface is the network interface to send queries on.
	Interface string
	// Rate is the maximum number of query packets per second.
	Rate float64
	// Allowed is checked immediately before every packet is sent. When it
	// returns false, the browse stops.
	Allowed func() bool
	// Wait is how long to collect replies after each query.
	Wait time.Duration
	// OnSend, if set, is called after each query packet is sent with the
	// number of questions in it.
	OnSend func(questions int)
}

const (
	maxServiceTypes    = 24
	questionsPerPacket = 12
	maxField           = 80
)

// ErrNotAllowed is returned when Options.Allowed stopped the browse.
var ErrNotAllowed = errors.New("mdns: not allowed")

var group = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// wellKnown service types are asked for directly in the first packet,
// alongside the service enumeration, because many devices only answer
// questions about the services they offer.
var wellKnown = []string{
	"_airplay._tcp.local.",
	"_raop._tcp.local.",
	"_googlecast._tcp.local.",
	"_ipp._tcp.local.",
	"_printer._tcp.local.",
	"_hap._tcp.local.",
	"_spotify-connect._tcp.local.",
	"_companion-link._tcp.local.",
	"_sonos._tcp.local.",
	"_smb._tcp.local.",
	"_androidtvremote2._tcp.local.",
}

// Browse sends at most 1 + ceil(24/12) = 3 query packets (12 questions each) and returns what
// hosts replied, keyed by their IP address. It also returns how many
// packets were sent.
func Browse(ctx context.Context, opts Options) (map[string]*Device, int, error) {
	if opts.Wait <= 0 {
		opts.Wait = 1500 * time.Millisecond
	}
	if opts.Rate <= 0 {
		opts.Rate = 1
	}
	conn, err := open(ctx, opts.Interface)
	if err != nil {
		return nil, 0, err
	}
	defer conn.Close()

	c := newCollector()
	sent := 0
	gap := time.Duration(float64(time.Second) / opts.Rate)
	ask := func(names []string) error {
		if sent > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(gap):
			}
		}
		if opts.Allowed != nil && !opts.Allowed() {
			return ErrNotAllowed
		}
		msg, err := query(names)
		if err != nil {
			return err
		}
		if _, err := conn.WriteToUDP(msg, group); err != nil {
			return err
		}
		sent++
		if opts.OnSend != nil {
			opts.OnSend(len(names))
		}
		c.readUntil(ctx, conn, time.Now().Add(opts.Wait))
		return ctx.Err()
	}

	first := append([]string{servicesEnum}, wellKnown...)
	if err := ask(first); err != nil {
		return c.result(), sent, err
	}
	asked := map[string]bool{}
	for _, t := range wellKnown {
		asked[t] = true
	}
	var types []string
	for _, t := range c.serviceTypes() {
		if !asked[t] {
			types = append(types, t)
		}
	}
	if len(types) > maxServiceTypes {
		types = types[:maxServiceTypes]
	}
	for i := 0; i < len(types); i += questionsPerPacket {
		end := min(i+questionsPerPacket, len(types))
		if err := ask(types[i:end]); err != nil {
			return c.result(), sent, err
		}
	}
	return c.result(), sent, nil
}

// open returns a socket for querying. It prefers the shared mDNS port with
// the group joined on the interface, and falls back to an ordinary port.
func open(ctx context.Context, ifname string) (*net.UDPConn, error) {
	ifi, _ := net.InterfaceByName(ifname)
	setup := func(c *net.UDPConn, join bool) error {
		pc := ipv4.NewPacketConn(c)
		if ifi != nil {
			_ = pc.SetMulticastInterface(ifi)
		}
		_ = pc.SetMulticastTTL(255)
		_ = pc.SetMulticastLoopback(false)
		if join {
			return pc.JoinGroup(ifi, group)
		}
		return nil
	}

	lc := net.ListenConfig{Control: reuse}
	if pc, err := lc.ListenPacket(ctx, "udp4", ":5353"); err == nil {
		c := pc.(*net.UDPConn)
		if err := setup(c, true); err == nil {
			return c, nil // closing the socket leaves the group
		}
		c.Close()
	}
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, err
	}
	_ = setup(c, false)
	return c, nil
}

// query builds a standard query with one PTR question per name.
func query(names []string) ([]byte, error) {
	b := dnsmessage.NewBuilder(make([]byte, 0, 512), dnsmessage.Header{})
	if err := b.StartQuestions(); err != nil {
		return nil, err
	}
	for _, n := range names {
		name, err := dnsmessage.NewName(n)
		if err != nil {
			return nil, err
		}
		if err := b.Question(dnsmessage.Question{Name: name, Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}); err != nil {
			return nil, err
		}
	}
	return b.Finish()
}

// collector gathers records from replies, attributing everything in a
// reply to the host that sent it.
type collector struct {
	types   map[string]bool
	devices map[string]*state
}

type state struct {
	hostname  string
	instances map[string]string // instance name -> service type
	txt       map[string]string
	services  map[string]bool
}

func newCollector() *collector {
	return &collector{types: map[string]bool{}, devices: map[string]*state{}}
}

func (c *collector) readUntil(ctx context.Context, conn *net.UDPConn, deadline time.Time) {
	buf := make([]byte, 9000)
	for ctx.Err() == nil {
		_ = conn.SetReadDeadline(deadline)
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			return // deadline reached or socket closed
		}
		if ip := addr.IP.To4(); ip != nil {
			c.parse(ip.String(), buf[:n])
		}
	}
}

func (c *collector) device(ip string) *state {
	d := c.devices[ip]
	if d == nil {
		d = &state{instances: map[string]string{}, txt: map[string]string{}, services: map[string]bool{}}
		c.devices[ip] = d
	}
	return d
}

const servicesEnum = "_services._dns-sd._udp.local."

func (c *collector) parse(src string, packet []byte) {
	var p dnsmessage.Parser
	h, err := p.Start(packet)
	if err != nil || !h.Response {
		return
	}
	if err := p.SkipAllQuestions(); err != nil {
		return
	}
	var records []dnsmessage.Resource
	for _, section := range []func() ([]dnsmessage.Resource, error){p.AllAnswers, p.AllAuthorities, p.AllAdditionals} {
		rs, err := section()
		if err != nil {
			break
		}
		records = append(records, rs...)
	}

	d := c.device(src)
	for _, rr := range records {
		name := strings.ToLower(rr.Header.Name.String())
		switch body := rr.Body.(type) {
		case *dnsmessage.PTRResource:
			target := body.PTR.String()
			if name == servicesEnum {
				if isServiceType(target) {
					c.types[strings.ToLower(target)] = true
					d.services[serviceName(target)] = true
				}
				continue
			}
			if isServiceType(name) {
				d.services[serviceName(name)] = true
				d.instances[target] = serviceName(name)
			}
		case *dnsmessage.SRVResource:
			if host := hostLabel(body.Target.String()); host != "" && d.hostname == "" {
				d.hostname = host
			}
		case *dnsmessage.TXTResource:
			for _, kv := range body.TXT {
				k, v, ok := strings.Cut(kv, "=")
				if ok && v != "" {
					d.txt[strings.ToLower(k)] = v
				}
			}
		case *dnsmessage.AResource:
			if net.IP(body.A[:]).String() == src {
				if host := hostLabel(rr.Header.Name.String()); host != "" {
					d.hostname = host
				}
			}
		}
	}
}

func (c *collector) serviceTypes() []string {
	types := make([]string, 0, len(c.types))
	for t := range c.types {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

func (c *collector) result() map[string]*Device {
	out := map[string]*Device{}
	for ip, s := range c.devices {
		if len(s.services) == 0 && s.hostname == "" && len(s.txt) == 0 {
			continue
		}
		d := &Device{IP: ip, Hostname: clean(s.hostname)}
		for svc := range s.services {
			d.Services = append(d.Services, svc)
		}
		sort.Strings(d.Services)
		d.Name = clean(friendlyName(s))
		d.Model = clean(firstOf(s.txt, "model", "md", "am", "ty", "usb_mdl", "product"))
		d.Model = strings.Trim(d.Model, "()")
		d.Manufacturer = clean(firstOf(s.txt, "manufacturer", "usb_mfg", "mfg"))
		out[ip] = d
	}
	return out
}

// friendlyName picks the most human-readable name a device announced.
func friendlyName(s *state) string {
	if fn := s.txt["fn"]; fn != "" { // Google Cast friendly name
		return fn
	}
	var candidates []string
	for inst, svc := range s.instances {
		label := instanceLabel(inst)
		if svc == "_raop._tcp" { // "A1B2C3D4E5F6@Living Room"
			if _, after, ok := strings.Cut(label, "@"); ok {
				label = after
			}
		}
		if label == "" || looksLikeID(label) {
			continue
		}
		candidates = append(candidates, label)
	}
	if len(candidates) == 0 {
		return ""
	}
	sort.Slice(candidates, func(i, j int) bool {
		if len(candidates[i]) != len(candidates[j]) {
			return len(candidates[i]) < len(candidates[j])
		}
		return candidates[i] < candidates[j]
	})
	return candidates[0]
}

func firstOf(m map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := m[k]; v != "" {
			return v
		}
	}
	return ""
}

func isServiceType(name string) bool {
	labels := strings.Split(strings.TrimSuffix(strings.ToLower(name), "."), ".")
	return len(labels) == 3 && strings.HasPrefix(labels[0], "_") &&
		(labels[1] == "_tcp" || labels[1] == "_udp") && labels[2] == "local"
}

// serviceName turns "_airplay._tcp.local." into "_airplay._tcp".
func serviceName(name string) string {
	return strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(name), "."), ".local")
}

// hostLabel turns "Johns-MacBook.local." into "Johns-MacBook".
func hostLabel(name string) string {
	name = strings.TrimSuffix(name, ".")
	if !strings.HasSuffix(strings.ToLower(name), ".local") {
		return ""
	}
	return unescape(name[:len(name)-len(".local")])
}

// instanceLabel returns the first label of an instance name, unescaped.
func instanceLabel(name string) string {
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		if name[i] == '\\' && i+1 < len(name) {
			b.WriteByte('\\')
			b.WriteByte(name[i+1])
			i++
			continue
		}
		if name[i] == '.' {
			break
		}
		b.WriteByte(name[i])
	}
	return unescape(b.String())
}

// unescape decodes DNS presentation escapes: \DDD and \X.
func unescape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' || i+1 >= len(s) {
			b.WriteByte(s[i])
			continue
		}
		if i+3 < len(s) {
			if v, err := strconv.Atoi(s[i+1 : i+4]); err == nil && v < 256 {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i+1])
		i++
	}
	return b.String()
}

// looksLikeID reports labels that are machine identifiers rather than names:
// UUIDs, MAC-like hex strings, and random tokens such as "Q7zLmP2xWk9RbA".
func looksLikeID(s string) bool {
	hex, upper, lower, digit := 0, false, false, false
	for _, r := range s {
		if unicode.Is(unicode.ASCII_Hex_Digit, r) || r == '-' || r == ':' {
			hex++
		}
		switch {
		case unicode.IsSpace(r) || r == '\'' || r == '_':
			return false // human names have spaces or apostrophes
		case unicode.IsUpper(r):
			upper = true
		case unicode.IsLower(r):
			lower = true
		case unicode.IsDigit(r):
			digit = true
		}
	}
	if len(s) >= 12 && hex == len(s) {
		return true
	}
	return len(s) >= 10 && upper && lower && digit && !strings.ContainsAny(s, "-.")
}

// clean removes control characters and limits the length of announced
// text, which comes from other devices and can contain anything.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > maxField {
		s = string(r[:maxField])
	}
	return s
}
