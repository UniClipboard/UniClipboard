//go:build !windows

package desktopprocess_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// Exercise the compiled role and a fresh client process for each probe.
func checkRecovery(t *testing.T, profile string, pid int, call func(string, string) (map[string]any, error), receipt map[string]any) {
	t.Helper()
	root, err := filepath.EvalSymlinks(filepath.Join(profile, "desktop-runtime"))
	if err != nil {
		t.Fatal(err)
	}
	local := filepath.Join(root, "helper.sock")
	sum := sha256.Sum256([]byte(root))
	old := fmt.Sprintf("/tmp/unic-desktop-%d/%x-helper.sock", os.Getuid(), sum[:16])
	path := local
	if len(path) >= len(unix.RawSockaddrUnix{}.Path) {
		path = old
	}
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	for {
		if result, err := call("helper", "status"); err == nil {
			if result["pid"] != float64(pid) {
				t.Fatal("helper PID changed")
			}
			break
		}
		if time.Since(start) >= 3*time.Second {
			t.Fatal("socket did not recover within 3s")
		}
		time.Sleep(30 * time.Millisecond)
	}
	elapsed := time.Since(start)
	receipt["recovery_ms"] = elapsed.Milliseconds()
	after, err := os.Lstat(path)
	if err != nil || after.Mode().Perm() != 0o600 || after.Mode()&os.ModeSocket == 0 || os.SameFile(before, after) || elapsed >= 3*time.Second {
		t.Fatalf("invalid recovered endpoint after %s: %v", elapsed, err)
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte("reserved"), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2300 * time.Millisecond)
	if data, err := os.ReadFile(path); err != nil || string(data) != "reserved" {
		t.Fatal("replaced foreign file")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(13 * time.Second)
	for {
		if _, err := call("helper", "status"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("recovery after conflict timed out")
		}
		time.Sleep(100 * time.Millisecond)
	}
	receipt["foreign_file"] = "preserved"
}
