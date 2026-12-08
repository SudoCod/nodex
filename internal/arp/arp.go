// Package arp reads the operating system's ARP (IPv4 neighbour) table
// without needing elevated privileges.
package arp

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"

	"github.com/SudoCod/nodex/internal/mac"
)

// Entry is one resolved IPv4 → MAC mapping.
type Entry struct {
	IP        net.IP
	MAC       string // normalised, lowercase colon form
	Interface string // interface name (Linux, macOS) or local IP (Windows)
}

// Table returns the current ARP table of this machine.
// Incomplete, multicast and broadcast entries are omitted.
func Table(ctx context.Context) ([]Entry, error) {
	switch runtime.GOOS {
	case "linux", "android":
		f, err := os.Open("/proc/net/arp")
		if err != nil {
			return nil, err
		}
		defer f.Close()
		return parseLinux(f), nil
	case "windows":
		out, err := exec.CommandContext(ctx, "arp", "-a").Output()
		if err != nil {
			return nil, err
		}
		return parseWindows(strings.NewReader(string(out))), nil
	default: // macOS and the BSDs
		out, err := exec.CommandContext(ctx, "arp", "-an").Output()
		if err != nil {
			return nil, err
		}
		return parseBSD(strings.NewReader(string(out))), nil
	}
}

func newEntry(ipStr, macStr, iface string) (Entry, bool) {
	ip := net.ParseIP(ipStr).To4()
	if ip == nil || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
		return Entry{}, false
	}
	m, ok := mac.Normalize(macStr)
	if !ok || !mac.IsUnicast(m) {
		return Entry{}, false
	}
	return Entry{IP: ip, MAC: m, Interface: iface}, true
}

// parseLinux parses /proc/net/arp:
//
//	IP address       HW type     Flags       HW address            Mask     Device
//	192.168.1.1      0x1         0x2         a0:b1:c2:d3:e4:f5     *        wlan0
func parseLinux(r io.Reader) []Entry {
	var entries []Entry
	sc := bufio.NewScanner(r)
	first := true
	for sc.Scan() {
		if first {
			first = false
			continue
		}
		f := strings.Fields(sc.Text())
		if len(f) < 6 || f[2] == "0x0" { // 0x0 = incomplete
			continue
		}
		if e, ok := newEntry(f[0], f[3], f[5]); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

// ? (192.168.1.1) at a0:b1:c2:d3:e4:f5 on en0 ifscope [ethernet]
var bsdLine = regexp.MustCompile(`\((\d+\.\d+\.\d+\.\d+)\) at (\S+) on (\S+)`)

func parseBSD(r io.Reader) []Entry {
	var entries []Entry
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		m := bsdLine.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		if e, ok := newEntry(m[1], m[2], m[3]); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

var (
	// Interface: 192.168.1.5 --- 0xb
	winIface = regexp.MustCompile(`^Interface:\s+(\d+\.\d+\.\d+\.\d+)`)
	//   192.168.1.1           a0-b1-c2-d3-e4-f5     dynamic
	winEntry = regexp.MustCompile(`^\s+(\d+\.\d+\.\d+\.\d+)\s+([0-9a-fA-F]{2}(?:-[0-9a-fA-F]{2}){5})\s+`)
)

func parseWindows(r io.Reader) []Entry {
	var entries []Entry
	iface := ""
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := sc.Text()
		if m := winIface.FindStringSubmatch(line); m != nil {
			iface = m[1]
			continue
		}
		if m := winEntry.FindStringSubmatch(line); m != nil {
			if e, ok := newEntry(m[1], m[2], iface); ok {
				entries = append(entries, e)
			}
		}
	}
	return entries
}
