package lifecycle

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenDaemonLogRotatesWhenOversized(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "desktop-daemon.log")
	if err := os.WriteFile(path, make([]byte, maxDaemonLogBytes), 0600); err != nil {
		t.Fatalf("seed daemon log: %v", err)
	}
	f, err := openDaemonLog(dir)
	if err != nil {
		t.Fatalf("openDaemonLog: %v", err)
	}
	if _, err := f.WriteString("fresh-line\n"); err != nil {
		_ = f.Close()
		t.Fatalf("write: %v", err)
	}
	_ = f.Close()

	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat rotated log: %v", err)
	}
	if info.Size() >= maxDaemonLogBytes {
		t.Fatalf("expected fresh small log after rotation, got %d bytes", info.Size())
	}
	backup, err := os.Stat(path + ".1")
	if err != nil || backup.Size() != maxDaemonLogBytes {
		t.Fatalf("expected rotated backup of %d bytes, got err=%v", maxDaemonLogBytes, err)
	}
}
