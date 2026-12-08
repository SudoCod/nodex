// Package mac normalises and classifies hardware (MAC) addresses.
package mac

import (
	"strconv"
	"strings"
)

// Normalize converts a MAC address in any common notation
// ("A0-B1-C2-D3-E4-F5", "a0:b1:c2:d3:e4:f5", "a:b1:c2:d3:e4:f5", "a0b1.c2d3.e4f5")
// to lowercase colon form ("a0:b1:c2:d3:e4:f5").
// It reports false for malformed and all-zero addresses.
func Normalize(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == ':' || r == '-' || r == '.' })

	// Cisco dotted notation: aabb.ccdd.eeff
	if len(parts) == 3 && len(parts[0]) == 4 && len(parts[1]) == 4 && len(parts[2]) == 4 {
		joined := parts[0] + parts[1] + parts[2]
		parts = []string{joined[0:2], joined[2:4], joined[4:6], joined[6:8], joined[8:10], joined[10:12]}
	}
	if len(parts) != 6 {
		return "", false
	}

	allZero := true
	for i, p := range parts {
		if len(p) == 0 || len(p) > 2 {
			return "", false
		}
		v, err := strconv.ParseUint(p, 16, 8)
		if err != nil {
			return "", false
		}
		if v != 0 {
			allZero = false
		}
		if len(p) == 1 {
			parts[i] = "0" + p
		}
	}
	if allZero {
		return "", false
	}
	return strings.Join(parts, ":"), true
}

// firstOctet returns the first byte of a normalised MAC address.
func firstOctet(m string) (uint64, bool) {
	if len(m) < 2 {
		return 0, false
	}
	v, err := strconv.ParseUint(m[:2], 16, 8)
	return v, err == nil
}

// IsUnicast reports whether a normalised MAC is a unicast address
// (multicast/broadcast addresses have the least significant bit of the first octet set).
func IsUnicast(m string) bool {
	v, ok := firstOctet(m)
	return ok && v&0x01 == 0
}

// IsLocallyAdministered reports whether a normalised MAC has the
// locally-administered bit set. Phones and laptops use such addresses
// for MAC randomisation, so they carry no vendor information.
func IsLocallyAdministered(m string) bool {
	v, ok := firstOctet(m)
	return ok && v&0x02 != 0
}

// OUI returns the 24-bit organisationally unique identifier of a normalised
// MAC as six uppercase hex digits ("A0B1C2"), the format IEEE publishes.
func OUI(m string) string {
	if len(m) < 8 {
		return ""
	}
	return strings.ToUpper(strings.ReplaceAll(m[:8], ":", ""))
}
