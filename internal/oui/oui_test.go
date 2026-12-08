package oui

import (
	"strings"
	"testing"
)

func TestParseAndLookup(t *testing.T) {
	in := `Registry,Assignment,Organization Name,Organization Address
MA-L,A0B1C2,"Example Networks, Inc.",1 Example Way US
MA-L,001122,Acme Corp ,Somewhere
`
	v, err := parse(strings.NewReader(in))
	if err != nil {
		t.Fatal(err)
	}
	d := &DB{vendors: v}
	if got := d.Lookup("a0:b1:c2:d3:e4:f5"); got != "Example Networks, Inc." {
		t.Errorf("got %q", got)
	}
	if got := d.Lookup("00:11:22:33:44:55"); got != "Acme Corp" {
		t.Errorf("got %q", got)
	}
	// Randomised (locally administered) addresses never have a vendor.
	if got := d.Lookup("a2:b1:c2:d3:e4:f5"); got != "" {
		t.Errorf("got %q for randomised MAC", got)
	}
}
