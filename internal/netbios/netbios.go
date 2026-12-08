// Package netbios asks a device for its NetBIOS name, the computer name
// Windows PCs, Samba servers and many NAS boxes answer to.
//
// Query sends a single NetBIOS Node Status request (the same packet as
// `nbtstat -A` or `nmblookup -A`) by unicast to UDP port 137 of one host,
// from an ordinary ephemeral port, and waits briefly for its reply. Nodex
// never listens on port 137 or broadcasts NetBIOS queries.
package netbios

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"
)

// Status is what a device said about itself.
type Status struct {
	// Name is the computer's own (workstation) name, e.g. "DESKTOP-AB12CD".
	Name string
	// Workgroup is its workgroup or domain, e.g. "WORKGROUP".
	Workgroup string
}

// DefaultWait is how long Query waits for a reply.
const DefaultWait = time.Second

// Port is the NetBIOS name service port.
const Port = 137

// ErrNoName is returned when the reply held no usable name.
var ErrNoName = errors.New("netbios: no name in reply")

// Query sends one Node Status request to ip and returns its answer. Hosts
// without NetBIOS usually don't answer, and Query returns a timeout error
// after wait (DefaultWait if zero).
func Query(ctx context.Context, ip net.IP, wait time.Duration) (*Status, error) {
	return query(ctx, ip, Port, wait)
}

func query(ctx context.Context, ip net.IP, port int, wait time.Duration) (*Status, error) {
	if wait <= 0 {
		wait = DefaultWait
	}
	ip4 := ip.To4()
	if ip4 == nil {
		return nil, fmt.Errorf("netbios: %s is not an IPv4 address", ip)
	}
	var id [2]byte
	if _, err := rand.Read(id[:]); err != nil {
		return nil, fmt.Errorf("netbios: transaction id: %w", err)
	}
	txid := binary.BigEndian.Uint16(id[:])

	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return nil, fmt.Errorf("netbios: listen: %w", err)
	}
	defer conn.Close()
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	if _, err := conn.WriteToUDP(Request(txid), &net.UDPAddr{IP: ip4, Port: port}); err != nil {
		return nil, fmt.Errorf("netbios: send: %w", err)
	}
	buf := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("netbios: no reply: %w", err)
		}
		if !from.IP.Equal(ip4) {
			continue // not from the host we asked
		}
		st, err := Parse(buf[:n], txid)
		if errors.Is(err, errOtherTransaction) {
			continue
		}
		return st, err
	}
}

// Request builds a Node Status request for the wildcard name "*".
func Request(txid uint16) []byte {
	p := make([]byte, 0, 50)
	p = binary.BigEndian.AppendUint16(p, txid)
	p = append(p, 0, 0) // flags: query, no recursion, unicast
	p = append(p, 0, 1, 0, 0, 0, 0, 0, 0)
	p = append(p, 32)
	p = append(p, encodeName("*")...)
	p = append(p, 0)
	p = append(p, 0, 0x21, 0, 1) // NBSTAT, IN
	return p
}

// encodeName applies the NetBIOS first-level encoding to a 16-byte name
// (padded with NULs for the wildcard).
func encodeName(name string) []byte {
	var raw [16]byte
	copy(raw[:], name)
	out := make([]byte, 0, 32)
	for _, b := range raw {
		out = append(out, 'A'+b>>4, 'A'+b&0x0f)
	}
	return out
}

var errOtherTransaction = errors.New("netbios: reply to another query")

const maxNames = 64

// Parse reads a Node Status response with the given transaction ID.
func Parse(p []byte, txid uint16) (*Status, error) {
	if len(p) < 12 {
		return nil, errors.New("netbios: short reply")
	}
	if binary.BigEndian.Uint16(p[0:2]) != txid {
		return nil, errOtherTransaction
	}
	flags := binary.BigEndian.Uint16(p[2:4])
	if flags&0x8000 == 0 {
		return nil, errors.New("netbios: not a response")
	}
	if rcode := flags & 0x000f; rcode != 0 {
		return nil, fmt.Errorf("netbios: error code %d", rcode)
	}
	if binary.BigEndian.Uint16(p[6:8]) == 0 {
		return nil, ErrNoName
	}
	off, err := skipName(p, 12)
	if err != nil {
		return nil, err
	}
	if off+10 > len(p) {
		return nil, errors.New("netbios: truncated answer")
	}
	if typ := binary.BigEndian.Uint16(p[off : off+2]); typ != 0x21 {
		return nil, fmt.Errorf("netbios: unexpected answer type %#x", typ)
	}
	rdlen := int(binary.BigEndian.Uint16(p[off+8 : off+10]))
	off += 10
	if off+rdlen > len(p) || rdlen < 1 {
		return nil, errors.New("netbios: truncated answer")
	}
	data := p[off : off+rdlen]
	count := int(data[0])
	if count > maxNames {
		count = maxNames
	}
	st := &Status{}
	var server string
	for i := range count {
		start := 1 + i*18
		if start+18 > len(data) {
			break
		}
		entry := data[start : start+18]
		name := clean(entry[:15])
		suffix := entry[15]
		group := binary.BigEndian.Uint16(entry[16:18])&0x8000 != 0
		if name == "" {
			continue
		}
		switch {
		case suffix == 0x00 && !group && st.Name == "":
			st.Name = name
		case suffix == 0x20 && !group && server == "":
			server = name
		case suffix == 0x00 && group && st.Workgroup == "":
			st.Workgroup = name
		}
	}
	// The data after the names (a unit ID, usually the MAC address) is
	// deliberately ignored.
	if st.Name == "" {
		st.Name = server
	}
	if st.Name == "" {
		return nil, ErrNoName
	}
	return st, nil
}

// skipName returns the offset just past the (possibly compressed) name
// starting at off.
func skipName(p []byte, off int) (int, error) {
	for off < len(p) {
		l := int(p[off])
		switch {
		case l == 0:
			return off + 1, nil
		case l&0xc0 == 0xc0:
			return off + 2, nil
		}
		off += 1 + l
	}
	return 0, errors.New("netbios: bad name")
}

// clean trims padding and keeps only printable ASCII, so nothing odd
// from the network reaches storage or the dashboard.
func clean(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		if c >= 0x21 && c <= 0x7e {
			sb.WriteByte(c)
		} else if c == ' ' {
			sb.WriteByte(' ')
		}
	}
	return strings.TrimSpace(sb.String())
}
