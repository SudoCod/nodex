// Package asn tells who owns a public IP address: the network (autonomous
// system) it belongs to, e.g. "AS13335 CLOUDFLARENET - Cloudflare, Inc.",
// and its country.
//
// It uses the public-domain iptoasn.com database, downloaded on first use,
// cached in the data directory and refreshed when older than MaxAge.
// Lookups are local: no address is ever sent anywhere to look it up.
package asn

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	// SourceURL is the iptoasn.com IPv4+IPv6 database (PDDL, public domain).
	SourceURL = "https://iptoasn.com/data/ip2asn-combined.tsv.gz"
	// MaxAge is how long a cached database is used before refreshing it.
	MaxAge   = 30 * 24 * time.Hour
	fileName = "ip2asn-combined.tsv.gz"
	// maxDownload bounds the compressed download.
	maxDownload = 64 << 20
)

// Owner is the network an address belongs to.
type Owner struct {
	ASN     uint32 `json:"asn"`
	Name    string `json:"name"`
	Country string `json:"country,omitempty"`
}

type range4 struct {
	start, end uint32
	owner      int32 // index into owners
}

type range6 struct {
	start, end [16]byte
	owner      int32
}

type table struct {
	v4     []range4
	v6     []range6
	owners []Owner
}

// DB is a thread-safe address-owner lookup table.
type DB struct {
	mu sync.RWMutex
	t  *table
}

// Lookup returns the owner of a public address, or nil if unknown or not
// public.
func (d *DB) Lookup(ip net.IP) *Owner {
	if d == nil || ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return nil
	}
	d.mu.RLock()
	t := d.t
	d.mu.RUnlock()
	if t == nil {
		return nil
	}
	if v4 := ip.To4(); v4 != nil {
		x := be32(v4)
		i := sort.Search(len(t.v4), func(i int) bool { return t.v4[i].end >= x })
		if i < len(t.v4) && t.v4[i].start <= x {
			o := t.owners[t.v4[i].owner]
			return &o
		}
		return nil
	}
	var x [16]byte
	copy(x[:], ip.To16())
	i := sort.Search(len(t.v6), func(i int) bool { return bytes.Compare(t.v6[i].end[:], x[:]) >= 0 })
	if i < len(t.v6) && bytes.Compare(t.v6[i].start[:], x[:]) <= 0 {
		o := t.owners[t.v6[i].owner]
		return &o
	}
	return nil
}

// Len returns the number of known address ranges.
func (d *DB) Len() int {
	if d == nil {
		return 0
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.t == nil {
		return 0
	}
	return len(d.t.v4) + len(d.t.v6)
}

func (d *DB) set(t *table) {
	d.mu.Lock()
	d.t = t
	d.mu.Unlock()
}

// Load returns a DB backed by the cached database in dir. If the cache is
// missing or stale it is refreshed in the background; lookups return nil
// until the first copy is available. onUpdate, if not nil, is called after
// a background refresh succeeds.
func Load(ctx context.Context, dir string, log *slog.Logger, onUpdate func()) *DB {
	d := &DB{}
	path := filepath.Join(dir, fileName)
	go func() {
		if t, err := readFile(path); err == nil {
			d.set(t)
			log.Debug("address-owner database loaded", "ranges", d.Len())
		}
		if st, err := os.Stat(path); err == nil && time.Since(st.ModTime()) <= MaxAge {
			return
		}
		if err := download(ctx, path); err != nil {
			log.Warn("could not download address-owner database", "err", err)
			return
		}
		t, err := readFile(path)
		if err != nil {
			log.Warn("could not read address-owner database", "err", err)
			return
		}
		d.set(t)
		log.Info("address-owner database updated", "ranges", d.Len())
		if onUpdate != nil {
			onUpdate()
		}
	}()
	return d
}

func readFile(path string) (*table, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	return parse(zr)
}

// parse reads the tab-separated database: range start, range end, AS
// number, country, description. Ranges without an AS ("Not routed") are
// skipped.
func parse(r io.Reader) (*table, error) {
	t := &table{}
	index := map[uint32]int32{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 5 {
			continue
		}
		n, err := strconv.ParseUint(f[2], 10, 32)
		if err != nil || n == 0 {
			continue
		}
		start, end := net.ParseIP(f[0]), net.ParseIP(f[1])
		if start == nil || end == nil {
			continue
		}
		num := uint32(n)
		idx, ok := index[num]
		if !ok {
			country := strings.TrimSpace(f[3])
			if len(country) != 2 || !isLetters(country) {
				country = "" // "None" or anything unexpected
			}
			idx = int32(len(t.owners))
			index[num] = idx
			t.owners = append(t.owners, Owner{ASN: num, Name: clean(f[4], 100), Country: country})
		}
		s4, e4 := start.To4(), end.To4()
		switch {
		case s4 != nil && e4 != nil:
			if be32(s4) <= be32(e4) {
				t.v4 = append(t.v4, range4{be32(s4), be32(e4), idx})
			}
		case s4 == nil && e4 == nil:
			var a, b [16]byte
			copy(a[:], start.To16())
			copy(b[:], end.To16())
			if bytes.Compare(a[:], b[:]) <= 0 {
				t.v6 = append(t.v6, range6{a, b, idx})
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(t.v4)+len(t.v6) == 0 {
		return nil, errors.New("no address ranges found")
	}
	sort.Slice(t.v4, func(i, j int) bool { return t.v4[i].start < t.v4[j].start })
	sort.Slice(t.v6, func(i, j int) bool { return bytes.Compare(t.v6[i].start[:], t.v6[j].start[:]) < 0 })
	return t, nil
}

func download(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, SourceURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "nodex")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %s", resp.Status)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	// Write to a temp file and validate before replacing the cache.
	tmp, err := os.CreateTemp(filepath.Dir(path), fileName+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if n > maxDownload {
		return errors.New("database larger than expected")
	}
	if _, err := readFile(tmp.Name()); err != nil {
		return fmt.Errorf("invalid database: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}

func isLetters(s string) bool {
	for _, r := range s {
		if r < 'A' || r > 'Z' {
			return false
		}
	}
	return true
}

func be32(b []byte) uint32 {
	return uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
}

// clean drops control characters and limits length, so nothing odd from
// the download reaches the dashboard.
func clean(s string, max int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	if r := []rune(s); len(r) > max {
		s = string(r[:max])
	}
	return s
}

// FromTSV builds a DB from database text, for tests and tools.
func FromTSV(r io.Reader) (*DB, error) {
	t, err := parse(r)
	if err != nil {
		return nil, err
	}
	d := &DB{}
	d.set(t)
	return d, nil
}

// Company is the organisation behind a network, without the network's
// own handle: "GOOGLE-CLOUD-PLATFORM - Google LLC" → "Google LLC",
// "AKAMAI-ASN1 Akamai International B.V." → "Akamai International B.V.".
func (o Owner) Company() string {
	name := strings.TrimSpace(o.Name)
	if i := strings.Index(name, " - "); i > 0 {
		return strings.TrimSpace(name[i+3:])
	}
	// A leading all-caps handle followed by the company name.
	if i := strings.IndexByte(name, ' '); i > 0 && isHandle(name[:i]) && i+1 < len(name) {
		return strings.TrimSpace(name[i+1:])
	}
	return name
}

// isHandle reports whether s looks like a network handle rather than a
// word of a company name: all caps ("AKAMAI-ASN1"), or hyphenated and
// ending in a network marker ("Exampletel-AS", "Example-NET").
func isHandle(s string) bool {
	upper, letters := 0, 0
	for _, r := range s {
		switch {
		case r >= 'A' && r <= 'Z':
			upper++
			letters++
		case r >= 'a' && r <= 'z':
			letters++
		case r >= '0' && r <= '9', r == '-', r == '_', r == '.':
		default:
			return false
		}
	}
	if letters == 0 {
		return false
	}
	if upper == letters {
		return len(s) > 1 && (strings.ContainsAny(s, "-_0123456789") || len(s) > 3)
	}
	l := strings.ToLower(s)
	for _, suffix := range []string{"-as", "-asn", "-net", "-ap", "-backbone"} {
		if strings.HasSuffix(l, suffix) {
			return true
		}
	}
	return false
}

// legalSuffixes are dropped when comparing company names, so "Amazon.com,
// Inc." and "Amazon.com Inc" are the same company.
var legalSuffixes = map[string]bool{
	"inc": true, "llc": true, "ltd": true, "limited": true, "corp": true, "corporation": true, "co": true,
	"bv": true, "gmbh": true, "plc": true, "sa": true, "ag": true, "pbc": true, "lp": true, "llp": true,
	"pte": true, "pty": true, "srl": true, "sas": true, "ab": true, "oy": true, "as": true, "nv": true,
}

// CompanyKey is a normalised company name for grouping networks of the
// same organisation.
func (o Owner) CompanyKey() string {
	var b strings.Builder
	for _, r := range strings.ToLower(o.Company()) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r > 127:
			b.WriteRune(r)
		case r == '.':
			// "B.V." → "bv", "Amazon.com" → "amazoncom"
		default:
			b.WriteByte(' ')
		}
	}
	words := strings.Fields(b.String())
	for len(words) > 1 && legalSuffixes[words[len(words)-1]] {
		words = words[:len(words)-1]
	}
	return strings.Join(words, " ")
}
