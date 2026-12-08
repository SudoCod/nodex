// Package oui maps MAC address prefixes to hardware vendors using the
// IEEE MA-L registry. The registry is downloaded on first use and cached
// in the data directory, then refreshed when it is older than MaxAge.
package oui

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/SudoCod/nodex/internal/mac"
)

const (
	// SourceURL is the IEEE MA-L (OUI) registry in CSV form.
	SourceURL = "https://standards-oui.ieee.org/oui/oui.csv"
	// MaxAge is how long a cached registry is used before refreshing it.
	MaxAge   = 30 * 24 * time.Hour
	fileName = "oui.csv"
)

// DB is a thread-safe vendor lookup table.
type DB struct {
	mu      sync.RWMutex
	vendors map[string]string
}

// Lookup returns the vendor for a normalised MAC address, or "" if unknown.
func (d *DB) Lookup(m string) string {
	if d == nil || mac.IsLocallyAdministered(m) {
		return ""
	}
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.vendors[mac.OUI(m)]
}

// Len returns the number of known prefixes.
func (d *DB) Len() int {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return len(d.vendors)
}

func (d *DB) set(v map[string]string) {
	d.mu.Lock()
	d.vendors = v
	d.mu.Unlock()
}

// Load returns a DB backed by the cached registry in dir. If the cache is
// missing or stale, it is refreshed in the background; lookups return ""
// until the first copy is available. onUpdate, if not nil, is called after
// a background refresh succeeds.
func Load(ctx context.Context, dir string, log *slog.Logger, onUpdate func()) *DB {
	d := &DB{vendors: map[string]string{}}
	path := filepath.Join(dir, fileName)

	if v, err := readFile(path); err == nil {
		d.set(v)
	}
	if st, err := os.Stat(path); err != nil || time.Since(st.ModTime()) > MaxAge {
		go func() {
			if err := download(ctx, path); err != nil {
				log.Warn("could not download vendor database", "err", err)
				return
			}
			v, err := readFile(path)
			if err != nil {
				log.Warn("could not read vendor database", "err", err)
				return
			}
			d.set(v)
			log.Info("vendor database updated", "prefixes", len(v))
			if onUpdate != nil {
				onUpdate()
			}
		}()
	}
	return d
}

func readFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parse(f)
}

// parse reads the IEEE CSV: Registry,Assignment,Organization Name,Organization Address
func parse(r io.Reader) (map[string]string, error) {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	vendors := map[string]string{}
	for {
		rec, err := cr.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if len(rec) < 3 || len(rec[1]) != 6 {
			continue // header or malformed row
		}
		vendors[strings.ToUpper(rec[1])] = strings.TrimSpace(rec[2])
	}
	if len(vendors) == 0 {
		return nil, errors.New("no vendor entries found")
	}
	return vendors, nil
}

func download(ctx context.Context, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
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

	// Write to a temp file and validate before replacing the cache.
	tmp, err := os.CreateTemp(filepath.Dir(path), fileName+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, resp.Body); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if _, err := readFile(tmp.Name()); err != nil {
		return fmt.Errorf("invalid registry: %w", err)
	}
	return os.Rename(tmp.Name(), path)
}
