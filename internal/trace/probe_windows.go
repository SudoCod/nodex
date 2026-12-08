//go:build windows

package trace

import (
	"context"
	"encoding/binary"
	"net"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	iphlpapi        = windows.NewLazySystemDLL("iphlpapi.dll")
	icmpCreateFile  = iphlpapi.NewProc("IcmpCreateFile")
	icmpCloseHandle = iphlpapi.NewProc("IcmpCloseHandle")
	icmpSendEcho    = iphlpapi.NewProc("IcmpSendEcho")
)

// ipOptionInformation is IP_OPTION_INFORMATION.
type ipOptionInformation struct {
	TTL         uint8
	TOS         uint8
	Flags       uint8
	OptionsSize uint8
	OptionsData uintptr
}

// icmpEchoReply is ICMP_ECHO_REPLY.
type icmpEchoReply struct {
	Address       uint32
	Status        uint32
	RoundTripTime uint32
	DataSize      uint16
	Reserved      uint16
	Data          uintptr
	Options       ipOptionInformation
}

const (
	ipSuccess             = 0
	ipTTLExpiredTransit   = 11013
	ipTTLExpiredReassem   = 11014
	ipDestNetUnreachable  = 11002
	ipDestHostUnreachable = 11003
)

// probeOS sends one ICMP echo with the given TTL through IcmpSendEcho,
// which needs no administrator rights.
func probeOS(ctx context.Context, target net.IP, ttl int, wait time.Duration) (net.IP, bool, time.Duration, error) {
	if err := icmpSendEcho.Find(); err != nil {
		return nil, false, 0, ErrUnsupported
	}
	h, _, callErr := icmpCreateFile.Call()
	if windows.Handle(h) == windows.InvalidHandle {
		return nil, false, 0, callErr
	}
	defer icmpCloseHandle.Call(h)

	data := []byte("nodex")
	opts := ipOptionInformation{TTL: uint8(ttl)}
	reply := make([]byte, int(unsafe.Sizeof(icmpEchoReply{}))+len(data)+8+64)
	dst := binary.LittleEndian.Uint32(target.To4()) // in_addr as laid out in memory
	n, _, _ := icmpSendEcho.Call(h, uintptr(dst),
		uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)),
		uintptr(unsafe.Pointer(&opts)),
		uintptr(unsafe.Pointer(&reply[0])), uintptr(len(reply)),
		uintptr(wait/time.Millisecond))
	_ = n // a TTL-expired answer may return 0 replies but still fill the buffer
	r := (*icmpEchoReply)(unsafe.Pointer(&reply[0]))
	if r.Address == 0 {
		return nil, false, 0, nil
	}
	from := make(net.IP, 4)
	binary.LittleEndian.PutUint32(from, r.Address)
	rtt := time.Duration(r.RoundTripTime) * time.Millisecond
	switch r.Status {
	case ipSuccess:
		return from, from.Equal(target.To4()), rtt, nil
	case ipTTLExpiredTransit, ipTTLExpiredReassem, ipDestNetUnreachable, ipDestHostUnreachable:
		return from, false, rtt, nil
	}
	return nil, false, 0, nil
}
