// Package netid derives a stable identifier for a network, so Nodex can
// recognise a network it has seen before when it reconnects.
package netid

import (
	"crypto/sha256"
	"encoding/hex"
)

// Fingerprint identifies a network.
//
// The gateway's MAC address is the strongest signal: it survives DHCP
// changes and is unique per router. Combined with the subnet it also
// separates multiple VLANs or SSIDs served by the same router.
// When the gateway MAC is unknown we fall back to the gateway IP, subnet
// and SSID, which is weaker (many home routers use 192.168.1.1).
func Fingerprint(gatewayMAC, subnet, gatewayIP, ssid string) string {
	key := "ip:" + gatewayIP + "|" + subnet + "|" + ssid
	if gatewayMAC != "" {
		key = "gw:" + gatewayMAC + "|" + subnet
	}
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:8])
}
