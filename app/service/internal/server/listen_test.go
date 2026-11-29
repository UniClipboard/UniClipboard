package server

import (
	"path/filepath"
	"strings"
	"testing"
)

// An overlong Unix socket path must fail with an actionable message instead of
// the platform's bare "bind: invalid argument".
func TestListenRejectsOverlongPath(t *testing.T) {
	limit := unixSocketPathLimit()
	if limit == 0 {
		t.Skip("this platform has no checkable socket path limit")
	}
	path := filepath.Join(t.TempDir(), strings.Repeat("d", limit)+".sock")
	ln, err := Listen(path)
	if err == nil {
		_ = ln.Close()
		t.Fatalf("Listen accepted a %d-byte path", len(path))
	}
	if !strings.Contains(err.Error(), "UNIC_SOCK") || !strings.Contains(err.Error(), "UNIC_HOME") {
		t.Fatalf("error does not point at a remedy: %v", err)
	}
}

func TestListenCreatesPrivateSocket(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.sock")
	if limit := unixSocketPathLimit(); limit > 0 && len(path) > limit {
		t.Skipf("temp directory path is too long for this platform (%d bytes)", len(path))
	}
	ln, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	if _, err := Listen(path); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("second listener on the same path: %v", err)
	}
}
