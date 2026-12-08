package policy

import "testing"

func TestParseMode(t *testing.T) {
	for _, m := range []string{ModeActive, ModePassive, ModeIgnored} {
		if got, ok := ParseMode(m); !ok || got != m {
			t.Errorf("ParseMode(%q) = %q, %v", m, got, ok)
		}
	}
	for _, bad := range []string{"", "ACTIVE", "active\n", "loud"} {
		if _, ok := ParseMode(bad); ok || ValidMode(bad) {
			t.Errorf("ParseMode(%q) accepted", bad)
		}
	}
}
