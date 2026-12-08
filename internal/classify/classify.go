// Package classify guesses what kind of device a host is and how it is
// connected, from the little that unprivileged discovery reveals: vendor,
// hostname and whether its MAC address is randomised.
//
// Every result is a best guess. Later probes (mDNS, SSDP, open ports,
// DHCP fingerprints) will feed stronger signals into the same function.
package classify

import (
	"regexp"
	"strings"
)

// Device types.
const (
	Router      = "router"
	AccessPoint = "access_point"
	Laptop      = "laptop"
	Desktop     = "desktop"
	Phone       = "phone"
	Tablet      = "tablet"
	TV          = "tv"
	Printer     = "printer"
	Speaker     = "speaker"
	Camera      = "camera"
	Console     = "console"
	NAS         = "nas"
	IoT         = "iot"
	Unknown     = "unknown"
)

// Connection kinds.
const (
	WiFi     = "wifi"
	Wired    = "wired"
	Uplink   = "uplink" // the gateway's own link to the internet
	NotKnown = "unknown"
)

// Input is what we know about a device.
type Input struct {
	Vendor   string
	Hostname string
	// Name, Model and Services are what the device announced about itself
	// (mDNS, UPnP). They are the strongest signals.
	Name          string
	Model         string
	Services      []string
	RandomizedMAC bool
	IsGateway     bool
	IsSelf        bool
	// SelfOnWiFi is whether this machine reached the network over Wi-Fi.
	// Only used when IsSelf is set.
	SelfOnWiFi bool
}

// Result is the classification of a device.
type Result struct {
	Type string `json:"type"`
	// Connection is how the device most likely reaches the gateway.
	Connection string `json:"connection"`
	// ConnectionKnown is true when the connection was observed rather than guessed.
	ConnectionKnown bool `json:"connection_known"`
}

type rule struct {
	re  *regexp.Regexp
	typ string
}

func rules(pairs ...string) []rule {
	out := make([]rule, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, rule{regexp.MustCompile(`(?i)` + pairs[i]), pairs[i+1]})
	}
	return out
}

// Hostnames are the most specific signal, so they are checked first.
var hostnameRules = rules(
	`iphone|android|pixel|galaxy|^sm-|redmi|oneplus|xiaomi|huawei-|oppo|vivo-|realme|nokia|moto`, Phone,
	`ipad|tablet|^tab-|-tab\b|kindle|fire-hd`, Tablet,
	`macbook|laptop|notebook|thinkpad|latitude|xps|zenbook|vivobook|ideapad|surface|-lt\b|chromebook`, Laptop,
	`imac|mac-?mini|mac-?studio|mac-?pro|desktop|-pc\b|^pc-|workstation|tower|raspberrypi|ubuntu|debian|fedora`, Desktop,
	`\btv\b|-tv|tv-|bravia|roku|chromecast|fire-?tv|aftt|shield|appletv|apple-tv|webos|tizen`, TV,
	`print|epson|brother|canon|laserjet|officejet|deskjet|^hp[0-9a-f]{6}|^npi[0-9a-f]+|xerox|kyocera`, Printer,
	`echo|alexa|homepod|sonos|nest-?(audio|mini|hub)|google-?home|speaker|soundbar`, Speaker,
	`cam\b|camera|ipcam|doorbell|ring-|arlo|wyze|hikvision|dahua|reolink|blink`, Camera,
	`xbox|playstation|ps[345]\b|nintendo|switch\b|steamdeck`, Console,
	`\bnas\b|synology|diskstation|qnap|truenas|unraid|drobo`, NAS,
	`router|gateway|\bap\b|-ap\b|access-?point|extender|repeater|mesh|deco|eero|orbi|velop|unifi|hub\b|hub\.`, AccessPoint,
	`esp[-_]?[0-9a-f]{4,}|esp32|esp8266|tasmota|shelly|tuya|smartplug|plug|bulb|lamp|light|hue|wled|thermostat|sensor|vacuum|roomba|roborock`, IoT,
)

// Models announced by the device itself, e.g. "MacBookPro18,3", "AppleTV11,1".
var modelRules = rules(
	`^macbook`, Laptop,
	`^(imac|macmini|mac\d|macstudio|macpro)`, Desktop,
	`^iphone`, Phone,
	`^ipad`, Tablet,
	`^appletv`, TV,
	`^audioaccessory`, Speaker,
	`homepod|google home|nest (mini|audio|hub)|sonos|echo|speaker|soundbar`, Speaker,
	`chromecast|google tv|shield|roku|bravia|fire ?tv|\btv\b`, TV,
	`laserjet|officejet|deskjet|printer|\bmfc|\bhl-|\bdcp-|ecotank|pixma|workforce|imageclass`, Printer,
	`diskstation|\bds\d{3}|\bts-\d|\bnas\b`, NAS,
	`playstation|xbox|nintendo`, Console,
)

// Services a device announces. Checked in order; the first match wins.
var serviceRules = []struct {
	services []string
	typ      string
}{
	{[]string{"_ipp._tcp", "_ipps._tcp", "_printer._tcp", "_pdl-datastream._tcp", "upnp:Printer"}, Printer},
	{[]string{"upnp:InternetGatewayDevice", "upnp:WLANAccessPointDevice"}, AccessPoint},
	{[]string{"_spotify-connect._tcp", "_sonos._tcp"}, Speaker},
	{[]string{"_googlecast._tcp", "_androidtvremote2._tcp", "_roku-rcp._tcp", "_amzn-wplay._tcp", "upnp:MediaRenderer"}, TV},
	{[]string{"_adisk._tcp"}, NAS},
	{[]string{"_hap._tcp", "_matter._tcp", "_matterc._udp", "_hue._tcp"}, IoT},
	{[]string{"_rtsp._tcp"}, Camera},
}

func fromServices(services []string) string {
	has := make(map[string]bool, len(services))
	for _, s := range services {
		has[s] = true
	}
	// AirPlay audio without AirPlay video is a speaker (HomePod, AirPort).
	if has["_raop._tcp"] && !has["_airplay._tcp"] {
		return Speaker
	}
	for _, r := range serviceRules {
		for _, s := range r.services {
			if has[s] {
				return r.typ
			}
		}
	}
	return ""
}

var vendorRules = rules(
	// Network equipment
	`arcadyan|vantiva|technicolor|sagemcom|zte|netgear|ubiquiti|mikrotik|cisco|juniper|aruba|ruckus|eero|linksys|tp-?link|d-?link|tenda|zyxel|draytek|fortinet|askey|sercomm|calix|nokia shanghai|huawei technologies`, AccessPoint,
	// Phones and tablets
	`samsung|xiaomi|oneplus|oppo|vivo|realme|motorola|huawei device|honor|google|nothing technology`, Phone,
	// PCs and laptop Wi-Fi chipsets
	`intel corporate|liteon|azurewave|hon hai|foxconn|realtek|chicony|quanta|compal|wistron|dell|lenovo|hewlett|hp inc|asustek|micro-star|gigabyte|framework|raspberry pi`, Laptop,
	// TVs and streamers
	`roku|lg electronics|tcl|hisense|vizio|sony visual|skyworth|panasonic|sharp`, TV,
	`brother|canon|seiko epson|xerox|kyocera|lexmark|ricoh|konica`, Printer,
	`sonos|bose|harman|bang & olufsen|amazon technologies`, Speaker,
	`hikvision|dahua|wyze|arlo|ring llc|reolink|axis communications|hanwha`, Camera,
	`sony interactive|nintendo|valve`, Console,
	`synology|qnap|western digital|seagate|buffalo`, NAS,
	`espressif|tuya|shelly|allterco|signify|philips lighting|silicon lab|texas instruments|murata|nordic semi|ecobee|nest labs|irobot|roborock|ezviz|broadlink|sonoff|itead|shenzhen`, IoT,
	`apple`, Phone, // most Apple devices on a typical LAN are iPhones; hostnames refine this
)

func match(rs []rule, s string) string {
	if s == "" {
		return ""
	}
	for _, r := range rs {
		if r.re.MatchString(s) {
			return r.typ
		}
	}
	return ""
}

// Classify returns the best guess for a device.
func Classify(in Input) Result {
	var r Result
	switch {
	case in.IsGateway:
		r.Type = Router
	default:
		r.Type = match(modelRules, in.Model)
		if r.Type == "" {
			r.Type = fromServices(in.Services)
		}
		if r.Type == "" {
			r.Type = match(hostnameRules, in.Hostname)
		}
		if r.Type == "" {
			r.Type = match(hostnameRules, in.Name)
		}
		if r.Type == "" {
			r.Type = match(vendorRules, in.Vendor)
		}
		if r.Type == "" && in.RandomizedMAC {
			// Private Wi-Fi addresses are a phone/tablet/laptop OS feature;
			// phones are by far the most common.
			r.Type = Phone
		}
		if r.Type == "" {
			r.Type = Unknown
		}
		if in.IsSelf && (r.Type == Phone || r.Type == Unknown || r.Type == AccessPoint) {
			r.Type = Laptop
		}
	}

	switch {
	case in.IsGateway:
		r.Connection, r.ConnectionKnown = Uplink, true
	case in.IsSelf:
		r.Connection, r.ConnectionKnown = Wired, true
		if in.SelfOnWiFi {
			r.Connection = WiFi
		}
	case in.RandomizedMAC:
		// MAC randomisation only happens on Wi-Fi.
		r.Connection = WiFi
	default:
		r.Connection = guessConnection(r.Type)
	}
	return r
}

func guessConnection(typ string) string {
	switch typ {
	case Phone, Tablet, Laptop, Speaker, Camera, IoT:
		return WiFi
	case Desktop, NAS, AccessPoint, Router:
		return Wired
	default:
		return NotKnown
	}
}

// Label returns a human-readable name for a device type.
func Label(typ string) string {
	switch typ {
	case AccessPoint:
		return "Access point"
	case TV:
		return "TV / media"
	case NAS:
		return "NAS"
	case IoT:
		return "Smart device"
	default:
		if typ == "" {
			return "Unknown"
		}
		return strings.ToUpper(typ[:1]) + typ[1:]
	}
}
