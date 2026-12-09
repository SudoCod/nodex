package auth

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestLoadCreatesReusesAndResets(t *testing.T) {
	dir := t.TempDir()
	first, created, err := Load(dir, false)
	if err != nil || !created || len(first) != tokenLen {
		t.Fatalf("create: %q %v %v", first, created, err)
	}
	if runtime.GOOS != "windows" {
		st, _ := os.Stat(filepath.Join(dir, FileName))
		if st.Mode().Perm() != 0o600 {
			t.Errorf("token file mode %v, want 0600", st.Mode().Perm())
		}
	}
	again, created, err := Load(dir, false)
	if err != nil || created || again != first {
		t.Fatalf("reuse: %q %v %v", again, created, err)
	}
	reset, created, err := Load(dir, true)
	if err != nil || !created || reset == first {
		t.Fatalf("reset: %q %v %v", reset, created, err)
	}
}

func TestDamagedTokenIsReplaced(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, FileName), []byte("short"), 0o600)
	tok, created, err := Load(dir, false)
	if err != nil || !created || tok == "short" {
		t.Fatalf("got %q %v %v", tok, created, err)
	}
}

func TestEqual(t *testing.T) {
	tok, _ := generate()
	if !Equal(tok, tok) {
		t.Error("same token should match")
	}
	other, _ := generate()
	if Equal(other, tok) || Equal("", tok) || Equal(tok[:10], tok) || Equal("", "") {
		t.Error("mismatches should fail")
	}
}

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := NewLimiter(3, time.Minute)
	l.now = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if !l.Allowed("a") {
			t.Fatalf("attempt %d blocked too early", i)
		}
		l.Fail("a")
	}
	if l.Allowed("a") {
		t.Error("4th attempt should be blocked")
	}
	if !l.Allowed("b") {
		t.Error("other clients are unaffected")
	}
	now = now.Add(61 * time.Second)
	if !l.Allowed("a") {
		t.Error("should be allowed again after the window")
	}
}
