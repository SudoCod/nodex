package asn

import (
	"bytes"
	"compress/gzip"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Sample in the database's format, with documentation ranges.
const sample = "1.0.0.0\t1.0.0.255\t13335\tUS\tCLOUDFLARENET - Cloudflare, Inc.\n" +
	"198.51.100.0\t198.51.100.127\t64500\tGB\tEXAMPLE-NET Example Networks Ltd\n" +
	"198.51.100.128\t198.51.100.255\t0\tNone\tNot routed\n" +
	"203.0.113.0\t203.0.113.255\t64501\tNone\tEXAMPLE-ISP\x07 Example ISP\n" +
	"2001:db8::\t2001:db8:ffff:ffff:ffff:ffff:ffff:ffff\t64500\tGB\tEXAMPLE-NET Example Networks Ltd\n" +
	"garbage line\n" +
	"192.0.2.10\t192.0.2.1\t64502\tUS\treversed range\n"

func sampleDB(t *testing.T) *DB {
	t.Helper()
	tab, err := parse(strings.NewReader(sample))
	if err != nil {
		t.Fatal(err)
	}
	d := &DB{}
	d.set(tab)
	return d
}

func TestLookup(t *testing.T) {
	d := sampleDB(t)
	tests := []struct {
		ip      string
		asn     uint32
		name    string
		country string
	}{
		{"1.0.0.1", 13335, "CLOUDFLARENET - Cloudflare, Inc.", "US"},
		{"198.51.100.0", 64500, "EXAMPLE-NET Example Networks Ltd", "GB"},
		{"198.51.100.127", 64500, "EXAMPLE-NET Example Networks Ltd", "GB"},
		{"198.51.100.200", 0, "", ""}, // not routed
		{"203.0.113.9", 64501, "EXAMPLE-ISP Example ISP", ""},
		{"2001:db8::53", 64500, "EXAMPLE-NET Example Networks Ltd", "GB"},
		{"2001:db9::1", 0, "", ""},
		{"192.168.1.1", 0, "", ""}, // private: never looked up
		{"9.9.9.9", 0, "", ""},
	}
	for _, tt := range tests {
		o := d.Lookup(net.ParseIP(tt.ip))
		if tt.asn == 0 {
			if o != nil {
				t.Errorf("%s: got %+v, want none", tt.ip, o)
			}
			continue
		}
		if o == nil || o.ASN != tt.asn || o.Name != tt.name || o.Country != tt.country {
			t.Errorf("%s: got %+v", tt.ip, o)
		}
	}
	if d.Len() != 4 {
		t.Errorf("Len = %d, want 4 ranges", d.Len())
	}
}

func TestNilAndEmpty(t *testing.T) {
	var d *DB
	if d.Lookup(net.ParseIP("1.0.0.1")) != nil || d.Len() != 0 {
		t.Error("nil DB should know nothing")
	}
	if (&DB{}).Lookup(net.ParseIP("1.0.0.1")) != nil {
		t.Error("empty DB should know nothing")
	}
	if _, err := parse(strings.NewReader("nothing\n")); err == nil {
		t.Error("want error for a file without ranges")
	}
}

func TestReadFile(t *testing.T) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(sample))
	zw.Close()
	path := filepath.Join(t.TempDir(), fileName)
	if err := os.WriteFile(path, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	tab, err := readFile(path)
	if err != nil || len(tab.v4) != 3 || len(tab.v6) != 1 {
		t.Fatalf("got %+v, %v", tab, err)
	}
}

func TestCompany(t *testing.T) {
	tests := []struct{ name, company, key string }{
		{"GOOGLE - Google LLC", "Google LLC", "google"},
		{"GOOGLE-CLOUD-PLATFORM - Google LLC", "Google LLC", "google"},
		{"AMAZON-02 - Amazon.com, Inc.", "Amazon.com, Inc.", "amazoncom"},
		{"AMAZON-AES - Amazon.com Inc", "Amazon.com Inc", "amazoncom"},
		{"AKAMAI-ASN1 Akamai International B.V.", "Akamai International B.V.", "akamai international"},
		{"MICROSOFT-CORP-MSN-AS-BLOCK - Microsoft Corporation", "Microsoft Corporation", "microsoft"},
		{"CLOUDFLARENET - Cloudflare, Inc.", "Cloudflare, Inc.", "cloudflare"},
		{"Example Networks Ltd", "Example Networks Ltd", "example networks"},
		{"EXAMPLE-ISP Example ISP", "Example ISP", "example isp"},
		{"Exampletel-AS EXAMPLE TELECOMMUNICATIONS GROUP COMPANY (EXAMPLETEL GROUP) PJSC", "EXAMPLE TELECOMMUNICATIONS GROUP COMPANY (EXAMPLETEL GROUP) PJSC", "example telecommunications group company exampletel group pjsc"},
		{"EXAMPLE-INTERNET - EXAMPLE TELECOMMUNICATIONS GROUP COMPANY (EXAMPLETEL GROUP) PJSC", "EXAMPLE TELECOMMUNICATIONS GROUP COMPANY (EXAMPLETEL GROUP) PJSC", "example telecommunications group company exampletel group pjsc"},
		{"Jean-Pierre Networks", "Jean-Pierre Networks", "jean pierre networks"}, // a hyphenated word is not a handle
		{"IBM Cloud", "IBM Cloud", "ibm cloud"},                                  // a short all-caps word is not a handle
	}
	for _, tt := range tests {
		o := Owner{Name: tt.name}
		if got := o.Company(); got != tt.company {
			t.Errorf("Company(%q) = %q, want %q", tt.name, got, tt.company)
		}
		if got := o.CompanyKey(); got != tt.key {
			t.Errorf("CompanyKey(%q) = %q, want %q", tt.name, got, tt.key)
		}
	}
}
