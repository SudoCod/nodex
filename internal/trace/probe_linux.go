//go:build linux

package trace

import (
	"context"
	"errors"
	"net"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const basePort = 33434

// probeOS sends one UDP datagram with the given TTL and reads the ICMP
// answer from the socket's error queue. It needs no privileges.
func probeOS(ctx context.Context, target net.IP, ttl int, wait time.Duration) (net.IP, bool, time.Duration, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_NONBLOCK|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return nil, false, 0, err
	}
	defer unix.Close(fd)
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_RECVERR, 1); err != nil {
		return nil, false, 0, err
	}
	if err := unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_TTL, ttl); err != nil {
		return nil, false, 0, err
	}
	sa := &unix.SockaddrInet4{Port: basePort + ttl}
	copy(sa.Addr[:], target.To4())
	start := time.Now()
	if err := unix.Sendto(fd, []byte("nodex"), 0, sa); err != nil {
		return nil, false, 0, err
	}

	deadline := start.Add(wait)
	buf := make([]byte, 512)
	oob := make([]byte, 512)
	for {
		left := time.Until(deadline)
		if left <= 0 || ctx.Err() != nil {
			return nil, false, 0, nil // no answer
		}
		fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN | unix.POLLERR}}
		n, err := unix.Poll(fds, int(min(left, 100*time.Millisecond)/time.Millisecond)+1)
		if err != nil && !errors.Is(err, unix.EINTR) {
			return nil, false, 0, err
		}
		if n == 0 {
			continue
		}
		if fds[0].Revents&unix.POLLIN != 0 {
			// The target itself answered the UDP datagram.
			if _, _, err := unix.Recvfrom(fd, buf, 0); err == nil {
				return target, true, time.Since(start), nil
			}
		}
		_, oobn, _, _, err := unix.Recvmsg(fd, buf, oob, unix.MSG_ERRQUEUE)
		if err != nil {
			if errors.Is(err, unix.EAGAIN) {
				continue
			}
			return nil, false, 0, err
		}
		from, typ, ok := parseErrQueue(oob[:oobn])
		if !ok {
			continue
		}
		rtt := time.Since(start)
		switch typ {
		case 11: // time exceeded: a router on the way
			return from, false, rtt, nil
		case 3: // destination unreachable: the target (port) or a router refusing
			return from, from.Equal(target), rtt, nil
		}
	}
}

// parseErrQueue reads the IP_RECVERR control message: a
// sock_extended_err followed by the address of the router that answered.
func parseErrQueue(oob []byte) (net.IP, uint8, bool) {
	msgs, err := unix.ParseSocketControlMessage(oob)
	if err != nil {
		return nil, 0, false
	}
	size := int(unsafe.Sizeof(unix.SockExtendedErr{}))
	for _, m := range msgs {
		if m.Header.Level != unix.IPPROTO_IP || m.Header.Type != unix.IP_RECVERR || len(m.Data) < size+8 {
			continue
		}
		ee := (*unix.SockExtendedErr)(unsafe.Pointer(&m.Data[0]))
		if ee.Origin != unix.SO_EE_ORIGIN_ICMP {
			continue
		}
		off := m.Data[size:] // struct sockaddr_in: family, port, address
		if family := uint16(off[0]) | uint16(off[1])<<8; family != unix.AF_INET {
			continue
		}
		return net.IPv4(off[4], off[5], off[6], off[7]).To4(), ee.Type, true
	}
	return nil, 0, false
}
