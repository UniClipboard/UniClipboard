package desktopprocess

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRetireLegacyTrayCleansStaleArtifacts(t *testing.T) {
	profile := t.TempDir()
	root, err := runtimeDir(profile)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"tray.sock", "tray.lock"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte("stale"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if !RetireLegacyTray(context.Background(), profile) {
		t.Fatal("expected RetireLegacyTray to clean stale tray artifacts")
	}
	for _, name := range []string{"tray.sock", "tray.lock"} {
		if _, err := os.Lstat(filepath.Join(root, name)); !os.IsNotExist(err) {
			t.Fatalf("expected %s removed, err=%v", name, err)
		}
	}
	if RetireLegacyTray(context.Background(), profile) {
		t.Fatal("expected second RetireLegacyTray call to return false")
	}
}
