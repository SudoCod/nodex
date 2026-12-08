// Package policy defines the user agreement version and the per-network
// discovery modes that gate what Nodex is allowed to do.
package policy

// Version identifies the current Terms of Use, Acceptable Use Policy and
// Privacy Notice (their text lives in web/ui/src/legal.ts). Changing the
// documents in a way users must agree to again means bumping this value in
// both places; users are then asked to accept again before Nodex resumes.
const Version = "2026-12-09"

// Network modes. A network starts as ModePending until the user decides.
const (
	// ModePending: the user hasn't decided yet. Nodex records only the
	// network's identity and sends nothing.
	ModePending = ""
	// ModeActive: the user confirmed they own the network or have the
	// owner's permission. Nodex reads local tables and probes slowly.
	ModeActive = "active"
	// ModePassive: Nodex only reads what this computer already knows and
	// sends no probes.
	ModePassive = "passive"
	// ModeIgnored: Nodex records nothing about devices on this network.
	ModeIgnored = "ignored"
)

// ValidMode reports whether m is a mode a user can choose.
func ValidMode(m string) bool {
	_, ok := ParseMode(m)
	return ok
}

// ParseMode returns the mode constant matching user input. Callers should
// use the returned constant, never the input, so untrusted text can't reach
// storage or logs.
func ParseMode(m string) (string, bool) {
	switch m {
	case ModeActive:
		return ModeActive, true
	case ModePassive:
		return ModePassive, true
	case ModeIgnored:
		return ModeIgnored, true
	}
	return "", false
}

// RecordsDevices reports whether devices are stored in this mode.
func RecordsDevices(m string) bool {
	return m == ModeActive || m == ModePassive
}

// Modes beyond the gateway (route tracing), chosen separately from the
// local network's mode. New networks start passive.
const (
	// UpstreamPassive: nothing is sent past the router.
	UpstreamPassive = "passive"
	// UpstreamActive: the user turned on route tracing beyond the gateway
	// for this network. It only applies while the network is monitored
	// (local mode active or passive).
	UpstreamActive = "active"
)

// ParseUpstreamMode returns the constant matching user input.
func ParseUpstreamMode(m string) (string, bool) {
	switch m {
	case UpstreamActive:
		return UpstreamActive, true
	case UpstreamPassive:
		return UpstreamPassive, true
	}
	return "", false
}
