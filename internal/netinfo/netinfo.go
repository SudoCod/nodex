// Package netinfo detects the network this machine is currently connected to:
// the active interface, its address and subnet, the default gateway,
// DNS servers and (for Wi-Fi) the SSID.
package netinfo

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/jackpal/gateway"

	"github.com/SudoCod/nodex/internal/mac"
)

// Info describes the current network attachment.
type Info struct {
	Interface string     `json:"interface"`
	MAC       string     `json:"mac"`
	IP        net.IP     `json:"ip"`
	CIDR      *net.IPNet `json:"-"`
	Gateway   net.IP     `json:"gateway"`
	DNS       []string   `json:"dns"`
	SSID      string     `json:"ssid"`
}

// Subnet returns the network in CIDR notation, e.g. "192.168.1.0/24".
func (i *Info) Subnet() string {
	if i.CIDR == nil {
		return ""
	}
	return i.CIDR.String()
}

// Key identifies the attachment cheaply, so callers can notice when the
// machine moves to a different network without running a full scan.
func (i *Info) Key() string {
	return fmt.Sprintf("%s|%s|%s|%s", i.Interface, i.Subnet(), i.Gateway, i.SSID)
}

// ErrNoNetwork is returned when the machine has no IPv4 default route.
var ErrNoNetwork = errors.New("no active IPv4 network")

// Detect inspects the operating system and returns the current network.
func Detect(ctx context.Context) (*Info, error) {
	gw, err := gateway.DiscoverGateway()
	if err != nil || gw.To4() == nil {
		return nil, ErrNoNetwork
	}
	gw = gw.To4()

	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipnet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || !ipnet.Contains(gw) {
				continue
			}
			info := &Info{
				Interface: ifc.Name,
				IP:        ip4,
				CIDR:      &net.IPNet{IP: ip4.Mask(ipnet.Mask), Mask: ipnet.Mask},
				Gateway:   gw,
			}
			if m, ok := mac.Normalize(ifc.HardwareAddr.String()); ok {
				info.MAC = m
			}
			info.DNS = dnsServers()
			info.SSID = ssid(ctx, ifc.Name)
			return info, nil
		}
	}
	return nil, ErrNoNetwork
}

// dnsServers returns the configured resolvers (Unix only; best effort).
func dnsServers() []string {
	if runtime.GOOS == "windows" {
		return nil
	}
	f, err := os.Open("/etc/resolv.conf")
	if err != nil {
		return nil
	}
	defer f.Close()
	var servers []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) >= 2 && fields[0] == "nameserver" {
			servers = append(servers, fields[1])
		}
	}
	return servers
}

// run executes a helper command with a short timeout and returns its output,
// or "" if the command is missing or fails.
func run(ctx context.Context, name string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

var (
	winSSID   = regexp.MustCompile(`(?m)^\s*SSID\s*:\s*(.+?)\s*$`)
	iwSSID    = regexp.MustCompile(`(?m)^\s*SSID:\s*(.+?)\s*$`)
	iwctlSSID = regexp.MustCompile(`(?m)^\s*Connected network\s+(.+?)\s*$`)
)

// ssid returns the Wi-Fi network name, or "" for wired connections or when
// it cannot be determined.
func ssid(ctx context.Context, iface string) string {
	switch runtime.GOOS {
	case "linux":
		if s := strings.TrimSpace(run(ctx, "iwgetid", iface, "-r")); s != "" {
			return s
		}
		// --rescan no: report cached results instead of waiting for a scan.
		if s := parseNmcli(run(ctx, "nmcli", "-t", "-f", "active,ssid,device", "dev", "wifi", "list", "--rescan", "no"), iface); s != "" {
			return s
		}
		if m := iwSSID.FindStringSubmatch(run(ctx, "iw", "dev", iface, "link")); m != nil {
			return m[1]
		}
		if m := iwctlSSID.FindStringSubmatch(run(ctx, "iwctl", "station", iface, "show")); m != nil {
			return m[1]
		}
	case "darwin":
		out := strings.TrimSpace(run(ctx, "networksetup", "-getairportnetwork", iface))
		if s, ok := strings.CutPrefix(out, "Current Wi-Fi Network: "); ok {
			return s
		}
	case "windows":
		if m := winSSID.FindStringSubmatch(run(ctx, "netsh", "wlan", "show", "interfaces")); m != nil {
			return m[1]
		}
	}
	return ""
}

// parseNmcli extracts the active SSID from `nmcli -t -f active,ssid,device dev wifi`
// output ("yes:My\:Network:wlan0"), where ':' inside values is escaped as '\:'.
func parseNmcli(out, iface string) string {
	for _, line := range strings.Split(out, "\n") {
		fields := splitEscaped(line)
		if len(fields) == 3 && fields[0] == "yes" && (fields[2] == iface || fields[2] == "") {
			return fields[1]
		}
	}
	return ""
}

func splitEscaped(line string) []string {
	var fields []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case line[i] == ':':
			fields = append(fields, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	return append(fields, cur.String())
}
