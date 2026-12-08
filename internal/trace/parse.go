package trace

import (
	"net"
	"strconv"
	"strings"
	"time"
)

// parseTracerouteLine finds the line for ttl in `traceroute -n -q 1`
// output, e.g. " 3  198.51.100.1  12.345 ms" or " 3  *".
func parseTracerouteLine(out string, ttl int) (net.IP, time.Duration, bool) {
	want := strconv.Itoa(ttl)
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 || f[0] != want {
			continue
		}
		ip := net.ParseIP(f[1])
		if ip == nil {
			return nil, 0, false // "*": no answer
		}
		var rtt time.Duration
		if len(f) >= 4 && f[3] == "ms" {
			if ms, err := strconv.ParseFloat(f[2], 64); err == nil {
				rtt = time.Duration(ms * float64(time.Millisecond))
			}
		}
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		return ip, rtt, true
	}
	return nil, 0, false
}
