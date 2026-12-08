package identify

import (
	"slices"
	"testing"
)

func TestHost(t *testing.T) {
	tests := []struct {
		name     string
		services []string
		product  string
		code     string
		city     string
		uses     []string
	}{
		{"lhr48s27-in-f14.1e100.net", []string{"443"}, "Google front end", "LHR", "London", []string{"Web (HTTPS)"}},
		{"fra16s56-in-f3.1e100.net.", []string{"5228"}, "Google front end", "FRA", "Frankfurt", []string{"Push notifications (Google)"}},
		{"server-198-51-100-7.dxb52.r.cloudfront.net", []string{"443", "80"}, "Amazon CloudFront (CDN)", "DXB", "Dubai", []string{"Web (HTTPS)", "Web (HTTP)"}},
		{"ec2-198-51-100-7.eu-west-1.compute.amazonaws.com", nil, "Amazon EC2", "eu-west-1", "Dublin", nil},
		{"ec2-198-51-100-7.compute-1.amazonaws.com", nil, "Amazon EC2", "us-east-1", "N. Virginia", nil},
		{"a198-51-100-7.deploy.static.akamaitechnologies.com", nil, "Akamai (CDN)", "", "", []string{"Content delivery"}},
		{"mx1.example.com", []string{"25"}, "", "", "", []string{"Mail (SMTP)", "Mail"}},
		{"web01.example.com", nil, "", "", "", nil}, // "web" is not a location code
		{"lb.fra.example.com", nil, "", "FRA", "Frankfurt", nil},
		{"lb-198-51-100-7-iad.github.com", nil, "GitHub", "IAD", "Washington", nil},
		{"example.sin", nil, "", "", "", nil}, // a top-level domain is not a place
		{"be1.agg1.dxb1.example.net", nil, "", "DXB", "Dubai", nil},
		{"ae7.cr2.lhr2.example.net", nil, "", "LHR", "London", nil},
		{"", []string{"in:22"}, "", "", "", []string{"Remote shell (SSH) to this computer"}},
		{"", []string{"49999", "bogus"}, "", "", "", nil},
	}
	for _, tt := range tests {
		got := Host(tt.name, tt.services)
		if got.Product != tt.product {
			t.Errorf("%q: product %q, want %q", tt.name, got.Product, tt.product)
		}
		code, city := "", ""
		if got.Place != nil {
			code, city = got.Place.Code, got.Place.City
		}
		if code != tt.code || city != tt.city {
			t.Errorf("%q: place %q %q, want %q %q", tt.name, code, city, tt.code, tt.city)
		}
		if !slices.Equal(got.Uses, tt.uses) {
			t.Errorf("%q: uses %v, want %v", tt.name, got.Uses, tt.uses)
		}
	}
}
