// Package auth manages the dashboard's access token.
//
// The token is 256 random bits, created on first start and kept in a file in
// Nodex's data directory, readable only by its owner. Anyone who has it can
// use the dashboard from another machine, so it's treated like a password.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// FileName is the token file's name inside the data directory.
const FileName = "access-token"

// tokenLen is the length of an encoded token (32 bytes, base64url).
const tokenLen = 43

// Load returns the token stored in dir, creating one if there is none or
// if reset is true. created reports whether a new token was written.
func Load(dir string, reset bool) (token string, created bool, err error) {
	path := filepath.Join(dir, FileName)
	if !reset {
		data, err := os.ReadFile(path)
		switch {
		case err == nil:
			t := strings.TrimSpace(string(data))
			if valid(t) {
				return t, false, nil
			}
			// A damaged token file is replaced rather than trusted.
		case !errors.Is(err, os.ErrNotExist):
			return "", false, err
		}
	}
	t, err := generate()
	if err != nil {
		return "", false, err
	}
	if err := writePrivate(path, t+"\n"); err != nil {
		return "", false, fmt.Errorf("save access token: %w", err)
	}
	return t, true, nil
}

func generate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func valid(t string) bool {
	if len(t) != tokenLen {
		return false
	}
	_, err := base64.RawURLEncoding.DecodeString(t)
	return err == nil
}

// writePrivate replaces path atomically with a file only the owner can read.
func writePrivate(path, content string) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), FileName+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// Equal compares a presented token with the real one in constant time.
func Equal(presented, token string) bool {
	if token == "" || len(presented) != len(token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(token)) == 1
}

// Limiter slows down guessing: each client address gets a few failed
// attempts per window.
type Limiter struct {
	mu       sync.Mutex
	failures map[string][]time.Time
	max      int
	window   time.Duration
	now      func() time.Time
}

// NewLimiter allows max failed attempts per client within window.
func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{failures: map[string][]time.Time{}, max: max, window: window, now: time.Now}
}

// Allowed reports whether client may try again.
func (l *Limiter) Allowed(client string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(client)) < l.max
}

// Fail records a failed attempt.
func (l *Limiter) Fail(client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.failures[client] = append(l.recent(client), l.now())
}

// recent drops expired failures; callers hold mu.
func (l *Limiter) recent(client string) []time.Time {
	cutoff := l.now().Add(-l.window)
	kept := l.failures[client][:0]
	for _, t := range l.failures[client] {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.failures, client)
		return nil
	}
	l.failures[client] = kept
	return kept
}
