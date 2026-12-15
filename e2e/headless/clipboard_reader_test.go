//go:build unic_e2e && (darwin || linux)

package headless

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	api "github.com/uniclipboard/unic/internal/localapi"
)

// Run with UNIC_READER_ARTIFACTS set to an empty receipt directory.
func TestClipboardReaderRecovery(t *testing.T) {
	out := os.Getenv("UNIC_READER_ARTIFACTS")
	if out == "" {
		t.Skip("set UNIC_READER_ARTIFACTS")
	}
	need(t, os.MkdirAll(out, 0o700))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	dir := t.TempDir()
	binary := filepath.Join(dir, "unicd")
	build := exec.CommandContext(ctx, "go", "build", "-tags", "unic_e2e", "-o", binary, "./app/service/cmd/unicd")
	build.Dir = "../.."
	if data, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", data, err)
	}
	socket := filepath.Join(dir, "u.sock")
	need(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[sync]\nenabled = false\n[telemetry]\nenabled = false\n"), 0o600))
	selectCopy := func(id string) {
		tmp := filepath.Join(dir, "next")
		need(t, os.WriteFile(tmp, []byte(id), 0o600))
		need(t, os.Rename(tmp, filepath.Join(dir, "generation")))
	}
	selectCopy("baseline")
	env := append(os.Environ(), "UNIC_HOME="+dir, "UNIC_SOCK="+socket, "UNIC_E2E_READER_DIR="+dir)
	daemon := start(t, binary, nil, env, filepath.Join(out, "daemon.log"))
	client := api.NewClient(socket)
	live := func() bool { s, err := client.Service(ctx); return err == nil && s.PID == daemon.cmd.Process.Pid }
	until(t, "daemon ready", live)
	need(t, client.EnableDesktopClipboard(ctx))
	pid := func(id string) int {
		var n int
		until(t, "reader "+id, func() bool {
			data, _ := os.ReadFile(filepath.Join(dir, "pid-"+id))
			n, _ = strconv.Atoi(string(data))
			return n > 0
		})
		return n
	}
	capture := func(id string, count int) int {
		selectCopy(id)
		until(t, "captured "+id, func() bool {
			page, err := client.ListHistory(ctx, "", "")
			if err != nil || len(page.Items) != count {
				return false
			}
			preview, err := client.HistoryPreview(ctx, page.Items[0])
			return err == nil && preview == id
		})
		return pid(id)
	}
	exited := func(n int) {
		until(t, "reader reaped", func() bool { return errors.Is(syscall.Kill(n, 0), syscall.ESRCH) })
	}
	first := pid("baseline")
	if capture("first", 1) != first {
		t.Fatal("reader was not reused")
	}
	selectCopy("hang")
	if pid("hang") != first {
		t.Fatal("wrong blocked reader")
	}
	startAt := time.Now()
	second := capture("second", 2)
	elapsed := time.Since(startAt)
	exited(first)
	if elapsed > 6*time.Second || second == first {
		t.Fatalf("timeout recovery took %s", elapsed)
	}
	selectCopy("crash")
	if pid("crash") != second {
		t.Fatal("wrong crashed reader")
	}
	third := capture("third", 3)
	exited(second)
	exited(third)
	last := capture("last", 4)
	if !live() || last == third {
		t.Fatal("idle recovery failed")
	}
	receipt := fmt.Sprintf("daemon=%d readers=%d,%d,%d,%d recovery=%s history=4\n", daemon.cmd.Process.Pid, first, second, third, last, elapsed)
	need(t, os.WriteFile(filepath.Join(out, "recovery.txt"), []byte(receipt), 0o600))
}
