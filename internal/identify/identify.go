// Package identify works out what it can about an internet host from
// what Nodex already knows (its hostname and the ports used), without
// sending anything: which product or service it is, what it's used for,
// and where it is, from the location codes providers put in host names.
package identify

import (
	"regexp"
	"strconv"
	"strings"
)

// Place is where a host is, as far as its name tells.
type Place struct {
	Code    string `json:"code"`              // e.g. "LHR", "eu-west-1"
	City    string `json:"city"`              // e.g. "London"
	Country string `json:"country,omitempty"` // ISO 3166 code, e.g. "GB"
}

// Info is everything identified about a host.
type Info struct {
	Product string   `json:"product,omitempty"` // e.g. "Google front end", "Amazon CloudFront (CDN)"
	Uses    []string `json:"uses,omitempty"`    // e.g. "Web (HTTPS)", "Push notifications"
	Place   *Place   `json:"place,omitempty"`
}

// Host identifies a host from its reverse-DNS name and the services seen
// ("443", or "in:22" for connections to this computer).
func Host(hostname string, services []string) Info {
	name := strings.ToLower(strings.TrimSuffix(hostname, "."))
	info := Info{Product: product(name), Place: place(name)}
	seen := map[string]bool{}
	for _, s := range services {
		if u := use(s); u != "" && !seen[u] {
			seen[u] = true
			info.Uses = append(info.Uses, u)
		}
	}
	if u := nameUse(name); u != "" && !seen[u] {
		info.Uses = append(info.Uses, u)
	}
	return info
}

var products = []struct {
	suffix, name string
}{
	{".1e100.net", "Google front end"},
	{".googleusercontent.com", "Google Cloud"},
	{".bc.googleusercontent.com", "Google Cloud (Compute Engine)"},
	{".cloudfront.net", "Amazon CloudFront (CDN)"},
	{".compute.amazonaws.com", "Amazon EC2"},
	{".compute-1.amazonaws.com", "Amazon EC2"},
	{".amazonaws.com", "Amazon Web Services"},
	{".akamaitechnologies.com", "Akamai (CDN)"},
	{".akamaiedge.net", "Akamai (CDN)"},
	{".akamai.net", "Akamai (CDN)"},
	{".fbcdn.net", "Meta (CDN)"},
	{".facebook.com", "Meta"},
	{".msedge.net", "Microsoft (edge)"},
	{".azureedge.net", "Microsoft Azure (CDN)"},
	{".cloudapp.azure.com", "Microsoft Azure"},
	{".windows.net", "Microsoft Azure"},
	{".fastly.net", "Fastly (CDN)"},
	{".github.com", "GitHub"},
	{".githubusercontent.com", "GitHub"},
	{".apple.com", "Apple"},
	{".aaplimg.com", "Apple (CDN)"},
	{".icloud.com", "Apple iCloud"},
	{".linodeusercontent.com", "Akamai Cloud (Linode)"},
	{".your-server.de", "Hetzner"},
	{".hetzner.com", "Hetzner"},
	{".ovh.net", "OVHcloud"},
	{".digitalocean.com", "DigitalOcean"},
	{".vultrusercontent.com", "Vultr"},
	{".spotify.com", "Spotify"},
	{".netflix.com", "Netflix"},
	{".nflxvideo.net", "Netflix (Open Connect)"},
	{".whatsapp.net", "WhatsApp"},
	{".telegram.org", "Telegram"},
	{".zoom.us", "Zoom"},
	{".discord.gg", "Discord"},
	{".slack.com", "Slack"},
	{".tailscale.com", "Tailscale (coordination and relays)"},
	{".anthropic.com", "Anthropic"},
	{".openai.com", "OpenAI"},
}

func product(name string) string {
	best := ""
	bestLen := 0
	for _, p := range products {
		if strings.HasSuffix("."+name, p.suffix) && len(p.suffix) > bestLen {
			best, bestLen = p.name, len(p.suffix)
		}
	}
	return best
}

var ports = map[int]string{
	20: "File transfer (FTP)", 21: "File transfer (FTP)", 22: "Remote shell (SSH)", 23: "Telnet",
	25: "Mail (SMTP)", 53: "DNS", 80: "Web (HTTP)", 110: "Mail (POP3)", 123: "Time (NTP)",
	143: "Mail (IMAP)", 443: "Web (HTTPS)", 465: "Mail (SMTP)", 587: "Mail (SMTP)",
	853: "DNS over TLS", 993: "Mail (IMAP)", 995: "Mail (POP3)", 1194: "VPN (OpenVPN)",
	1883: "IoT messaging (MQTT)", 3389: "Remote desktop", 3478: "Calls (STUN/TURN)",
	5222: "Chat (XMPP)", 5223: "Push notifications (Apple)", 5228: "Push notifications (Google)",
	5349: "Calls (STUN/TURN)", 8080: "Web (HTTP)", 8443: "Web (HTTPS)", 8883: "IoT messaging (MQTT)",
	9418: "Git", 19302: "Calls (STUN)", 51820: "VPN (WireGuard)",
}

func use(service string) string {
	inbound := strings.HasPrefix(service, "in:")
	p, err := strconv.Atoi(strings.TrimPrefix(service, "in:"))
	if err != nil {
		return ""
	}
	u := ports[p]
	if u == "" {
		return ""
	}
	if inbound {
		return u + " to this computer"
	}
	return u
}

var nameUses = []struct {
	re  *regexp.Regexp
	use string
}{
	{regexp.MustCompile(`(^|[.-])(mx|smtp|mail|imap|pop3?)\d*[.-]`), "Mail"},
	{regexp.MustCompile(`(^|[.-])(ns|dns|resolver)\d*[.-]`), "DNS"},
	{regexp.MustCompile(`(^|[.-])(ntp|time)\d*[.-]`), "Time (NTP)"},
	{regexp.MustCompile(`(^|[.-])(push|courier|mtalk|gateway\.push)\d*[.-]`), "Push notifications"},
	{regexp.MustCompile(`(^|[.-])(cdn|edge|static|media|video|img|images)\d*[.-]`), "Content delivery"},
	{regexp.MustCompile(`(^|[.-])(vpn)\d*[.-]`), "VPN"},
}

func nameUse(name string) string {
	for _, n := range nameUses {
		if n.re.MatchString(name) {
			return n.use
		}
	}
	return ""
}

var (
	awsRegion = regexp.MustCompile(`\.([a-z]{2}-[a-z]+-\d)\.compute\.amazonaws\.com$`)
	// A location code is a whole label (or hyphen-separated part of one):
	// three letters, optionally followed by a site number, as in
	// "lhr48s27-in-f14.1e100.net", "fra56.r.cloudfront.net", "lb.fra.example.com".
	labelCode = regexp.MustCompile(`^([a-z]{3})(?:\d{1,3}(?:[a-z]\d+)?)?$`)
)

func place(name string) *Place {
	if name == "" {
		return nil
	}
	if strings.HasSuffix(name, ".compute-1.amazonaws.com") {
		return regionPlace("us-east-1")
	}
	if m := awsRegion.FindStringSubmatch(name); m != nil {
		return regionPlace(m[1])
	}
	// Never look at the top-level domain.
	labels := strings.Split(name, ".")
	if len(labels) > 1 {
		labels = labels[:len(labels)-1]
	}
	for _, label := range labels {
		for _, part := range strings.Split(label, "-") {
			m := labelCode.FindStringSubmatch(part)
			if m == nil {
				continue
			}
			if p, ok := airports[strings.ToUpper(m[1])]; ok {
				p.Code = strings.ToUpper(m[1])
				return &p
			}
		}
	}
	return nil
}

func regionPlace(region string) *Place {
	if p, ok := awsRegions[region]; ok {
		p.Code = region
		return &p
	}
	return &Place{Code: region}
}

// awsRegions maps AWS region names to where they are.
var awsRegions = map[string]Place{
	"us-east-1": {City: "N. Virginia", Country: "US"}, "us-east-2": {City: "Ohio", Country: "US"},
	"us-west-1": {City: "N. California", Country: "US"}, "us-west-2": {City: "Oregon", Country: "US"},
	"ca-central-1": {City: "Montréal", Country: "CA"}, "sa-east-1": {City: "São Paulo", Country: "BR"},
	"eu-west-1": {City: "Dublin", Country: "IE"}, "eu-west-2": {City: "London", Country: "GB"},
	"eu-west-3": {City: "Paris", Country: "FR"}, "eu-central-1": {City: "Frankfurt", Country: "DE"},
	"eu-central-2": {City: "Zurich", Country: "CH"}, "eu-north-1": {City: "Stockholm", Country: "SE"},
	"eu-south-1": {City: "Milan", Country: "IT"}, "eu-south-2": {City: "Spain", Country: "ES"},
	"me-south-1": {City: "Bahrain", Country: "BH"}, "me-central-1": {City: "UAE", Country: "AE"},
	"il-central-1": {City: "Tel Aviv", Country: "IL"}, "af-south-1": {City: "Cape Town", Country: "ZA"},
	"ap-south-1": {City: "Mumbai", Country: "IN"}, "ap-south-2": {City: "Hyderabad", Country: "IN"},
	"ap-southeast-1": {City: "Singapore", Country: "SG"}, "ap-southeast-2": {City: "Sydney", Country: "AU"},
	"ap-southeast-3": {City: "Jakarta", Country: "ID"}, "ap-southeast-4": {City: "Melbourne", Country: "AU"},
	"ap-northeast-1": {City: "Tokyo", Country: "JP"}, "ap-northeast-2": {City: "Seoul", Country: "KR"},
	"ap-northeast-3": {City: "Osaka", Country: "JP"}, "ap-east-1": {City: "Hong Kong", Country: "HK"},
}

// airports are the IATA codes providers commonly use to name sites.
var airports = map[string]Place{
	"AMS": {City: "Amsterdam", Country: "NL"}, "ARN": {City: "Stockholm", Country: "SE"},
	"ATL": {City: "Atlanta", Country: "US"}, "AUH": {City: "Abu Dhabi", Country: "AE"},
	"BAH": {City: "Bahrain", Country: "BH"}, "BCN": {City: "Barcelona", Country: "ES"},
	"BKK": {City: "Bangkok", Country: "TH"}, "BLR": {City: "Bangalore", Country: "IN"},
	"BNE": {City: "Brisbane", Country: "AU"}, "BOM": {City: "Mumbai", Country: "IN"},
	"BOS": {City: "Boston", Country: "US"}, "BRU": {City: "Brussels", Country: "BE"},
	"BUD": {City: "Budapest", Country: "HU"}, "CAI": {City: "Cairo", Country: "EG"},
	"CDG": {City: "Paris", Country: "FR"}, "CGK": {City: "Jakarta", Country: "ID"},
	"CMB": {City: "Colombo", Country: "LK"}, "CPH": {City: "Copenhagen", Country: "DK"},
	"CPT": {City: "Cape Town", Country: "ZA"}, "DEL": {City: "Delhi", Country: "IN"},
	"DEN": {City: "Denver", Country: "US"}, "DFW": {City: "Dallas", Country: "US"},
	"DOH": {City: "Doha", Country: "QA"}, "DUB": {City: "Dublin", Country: "IE"},
	"DUS": {City: "Düsseldorf", Country: "DE"}, "DXB": {City: "Dubai", Country: "AE"},
	"EWR": {City: "Newark", Country: "US"}, "EZE": {City: "Buenos Aires", Country: "AR"},
	"FCO": {City: "Rome", Country: "IT"}, "FRA": {City: "Frankfurt", Country: "DE"},
	"GIG": {City: "Rio de Janeiro", Country: "BR"}, "GRU": {City: "São Paulo", Country: "BR"},
	"HAM": {City: "Hamburg", Country: "DE"}, "HEL": {City: "Helsinki", Country: "FI"},
	"HKG": {City: "Hong Kong", Country: "HK"}, "HND": {City: "Tokyo", Country: "JP"},
	"HYD": {City: "Hyderabad", Country: "IN"}, "IAD": {City: "Washington", Country: "US"},
	"ICN": {City: "Seoul", Country: "KR"}, "IST": {City: "Istanbul", Country: "TR"},
	"JED": {City: "Jeddah", Country: "SA"}, "JFK": {City: "New York", Country: "US"},
	"JNB": {City: "Johannesburg", Country: "ZA"}, "KHI": {City: "Karachi", Country: "PK"},
	"KIX": {City: "Osaka", Country: "JP"}, "KUL": {City: "Kuala Lumpur", Country: "MY"},
	"KWI": {City: "Kuwait City", Country: "KW"}, "LAX": {City: "Los Angeles", Country: "US"},
	"LGA": {City: "New York", Country: "US"}, "LHR": {City: "London", Country: "GB"},
	"LIS": {City: "Lisbon", Country: "PT"}, "LOS": {City: "Lagos", Country: "NG"},
	"LUX": {City: "Luxembourg", Country: "LU"}, "MAA": {City: "Chennai", Country: "IN"},
	"MAD": {City: "Madrid", Country: "ES"}, "MAN": {City: "Manchester", Country: "GB"},
	"MCT": {City: "Muscat", Country: "OM"}, "MEL": {City: "Melbourne", Country: "AU"},
	"MEX": {City: "Mexico City", Country: "MX"}, "MIA": {City: "Miami", Country: "US"},
	"MLE": {City: "Malé", Country: "MV"}, "MNL": {City: "Manila", Country: "PH"},
	"MRS": {City: "Marseille", Country: "FR"}, "MUC": {City: "Munich", Country: "DE"},
	"MXP": {City: "Milan", Country: "IT"}, "NBO": {City: "Nairobi", Country: "KE"},
	"NRT": {City: "Tokyo", Country: "JP"}, "ORD": {City: "Chicago", Country: "US"},
	"OSL": {City: "Oslo", Country: "NO"}, "OTP": {City: "Bucharest", Country: "RO"},
	"PDX": {City: "Portland", Country: "US"}, "PHX": {City: "Phoenix", Country: "US"},
	"PRG": {City: "Prague", Country: "CZ"}, "RUH": {City: "Riyadh", Country: "SA"},
	"SCL": {City: "Santiago", Country: "CL"}, "SEA": {City: "Seattle", Country: "US"},
	"SFO": {City: "San Francisco", Country: "US"}, "SIN": {City: "Singapore", Country: "SG"},
	"SJC": {City: "San Jose", Country: "US"}, "SOF": {City: "Sofia", Country: "BG"},
	"SYD": {City: "Sydney", Country: "AU"}, "TLV": {City: "Tel Aviv", Country: "IL"},
	"TPE": {City: "Taipei", Country: "TW"}, "TXL": {City: "Berlin", Country: "DE"},
	"BER": {City: "Berlin", Country: "DE"}, "VIE": {City: "Vienna", Country: "AT"},
	"WAW": {City: "Warsaw", Country: "PL"}, "YUL": {City: "Montréal", Country: "CA"},
	"YVR": {City: "Vancouver", Country: "CA"}, "YYZ": {City: "Toronto", Country: "CA"},
	"ZRH": {City: "Zurich", Country: "CH"},
}
