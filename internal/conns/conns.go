// Package conns reads this computer's own TCP connection table (what
// `netstat` shows) to learn which remote hosts it talks to. It sends
// nothing.
package conns

import (
	"bufio"
	"context"
	"encoding/hex"
	"io"
	"net"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Conn is one TCP connection of this computer.
type Conn struct {
	Local      net.IP
	LocalPort  int
	Remote     net.IP
	RemotePort int
}

// Outbound reports whether this computer most likely opened the
// connection: the remote side uses the lower (service) port.
func (c Conn) Outbound() bool { return c.RemotePort < c.LocalPort }

// Service is the port that identifies what the connection is for, e.g.
// "443" for an outbound HTTPS connection, or "in:22" when a remote host
// connected to this computer's SSH server.
func (c Conn) Service() string {
	if c.Outbound() {
		return strconv.Itoa(c.RemotePort)
	}
	return "in:" + strconv.Itoa(c.LocalPort)
}

const timeout = 5 * time.Second

// Table returns this computer's current TCP connections that have a
// remote end (listening sockets are left out).
func Table(ctx context.Context) ([]Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	switch runtime.GOOS {
	case "linux", "android":
		var out []Conn
		for _, path := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
			f, err := os.Open(path)
			if err != nil {
				continue // e.g. no IPv6
			}
			out = append(out, parseLinux(f)...)
			f.Close()
		}
		return out, nil
	case "windows":
		b, err := exec.CommandContext(ctx, "netstat", "-an", "-p", "TCP").Output()
		if err != nil {
			return nil, err
		}
		b6, err := exec.CommandContext(ctx, "netstat", "-an", "-p", "TCPv6").Output()
		if err == nil {
			b = append(b, b6...)
		}
		return parseNetstat(strings.NewReader(string(b)), splitColon), nil
	default: // macOS and the BSDs
		b, err := exec.CommandContext(ctx, "netstat", "-an", "-p", "tcp").Output()
		if err != nil {
			return nil, err
		}
		return parseNetstat(strings.NewReader(string(b)), splitDot), nil
	}
}

// Linux TCP states worth keeping: established and the closing states of
// a connection that just ended.
var linuxStates = map[string]bool{
	"01": true, // ESTABLISHED
	"04": true, // FIN_WAIT1
	"05": true, // FIN_WAIT2
	"06": true, // TIME_WAIT
	"08": true, // CLOSE_WAIT
}

func parseLinux(r io.Reader) []Conn {
	var out []Conn
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || !linuxStates[f[3]] {
			continue
		}
		lip, lport, ok1 := hexAddr(f[1])
		rip, rport, ok2 := hexAddr(f[2])
		if ok1 && ok2 && keep(rip, rport) {
			out = append(out, Conn{Local: lip, LocalPort: lport, Remote: rip, RemotePort: rport})
		}
	}
	return out
}

// hexAddr decodes /proc/net/tcp addresses: the IP is stored as 32-bit
// words in host (little-endian) byte order, the port in big-endian hex.
func hexAddr(s string) (net.IP, int, bool) {
	ipHex, portHex, ok := strings.Cut(s, ":")
	if !ok {
		return nil, 0, false
	}
	raw, err := hex.DecodeString(ipHex)
	if err != nil || (len(raw) != 4 && len(raw) != 16) {
		return nil, 0, false
	}
	for i := 0; i < len(raw); i += 4 {
		raw[i], raw[i+1], raw[i+2], raw[i+3] = raw[i+3], raw[i+2], raw[i+1], raw[i]
	}
	port, err := strconv.ParseUint(portHex, 16, 16)
	if err != nil {
		return nil, 0, false
	}
	ip := net.IP(raw)
	if v4 := ip.To4(); v4 != nil {
		ip = v4 // IPv4-mapped IPv6
	}
	return ip, int(port), true
}

// parseNetstat reads `netstat -an` output. State names are not used
// because Windows translates them; a connection is any line with a remote
// address and port.
func parseNetstat(r io.Reader, split func(string) (string, string, bool)) []Conn {
	var out []Conn
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 4 || !strings.HasPrefix(strings.ToLower(f[0]), "tcp") {
			continue
		}
		// Windows: Proto Local Foreign State; BSD: Proto Recv-Q Send-Q Local Foreign State.
		li, ri := 1, 2
		if len(f) >= 6 {
			li, ri = 3, 4
		}
		lip, lport, ok1 := parseHostPort(f[li], split)
		rip, rport, ok2 := parseHostPort(f[ri], split)
		if ok1 && ok2 && keep(rip, rport) {
			out = append(out, Conn{Local: lip, LocalPort: lport, Remote: rip, RemotePort: rport})
		}
	}
	return out
}

func parseHostPort(s string, split func(string) (string, string, bool)) (net.IP, int, bool) {
	host, port, ok := split(s)
	if !ok {
		return nil, 0, false
	}
	host = strings.Trim(host, "[]")
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i] // zone, e.g. fe80::1%en0
	}
	ip := net.ParseIP(host)
	p, err := strconv.Atoi(port)
	if ip == nil || err != nil || p < 0 || p > 65535 {
		return nil, 0, false
	}
	if v4 := ip.To4(); v4 != nil {
		ip = v4
	}
	return ip, p, true
}

// splitColon splits Windows "203.0.113.9:443" and "[2001:db8::1]:443".
func splitColon(s string) (string, string, bool) {
	i := strings.LastIndexByte(s, ':')
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

// splitDot splits BSD "203.0.113.9.443" and "2001:db8::1.443".
func splitDot(s string) (string, string, bool) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return "", "", false
	}
	return s[:i], s[i+1:], true
}

func keep(remote net.IP, port int) bool {
	return port != 0 && !remote.IsUnspecified() && !remote.IsLoopback()
}
