package desktopprocess

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func requirePeerPIDFD(t *testing.T) {
	t.Helper()
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.GetsockoptInt(pair[0], unix.SOL_SOCKET, unix.SO_PEERPIDFD)
	_ = unix.Close(pair[0])
	_ = unix.Close(pair[1])
	if errors.Is(err, unix.ENOPROTOOPT) {
		t.Skip("requires SO_PEERPIDFD")
	}
	if err != nil {
		t.Fatal(err)
	}
	_ = unix.Close(fd)
}

func TestHelperPackageUpgrade(t *testing.T) {
	requirePeerPIDFD(t)
	f := newRoleFixture(t)
	old := f.start(f.bin, "helper")
	if got := f.run(f.bin, "helper", "launch"); int(got["pid"].(float64)) != old.Process.Pid {
		t.Fatal("launch replaced a live helper")
	}
	replacement := filepath.Join(f.dir, "package")
	f.build(replacement, "v2")
	if err := os.Rename(replacement, f.bin); err != nil {
		t.Fatal(err)
	}
	if probe := f.run(f.bin, "helper", "probe-stale"); probe["stale"] != true {
		t.Fatalf("expected replaced helper: %v", probe)
	}
	profile := filepath.Join(f.dir, "profile")
	root := filepath.Join(profile, "desktop-runtime")
	if !hasRoleLockFile(old.Process.Pid, root, legacyTray) || hasRoleLockFile(os.Getpid(), root, legacyTray) {
		t.Fatal("wrong helper lock identity")
	}
	// Start two competing launchers behind the installation lock.
	// The second launcher must reuse the first one's successor.
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	unlock, err := HoldUpdateInstallation(ctx, profile)
	if err != nil {
		t.Fatal(err)
	}
	var cmd [2]*exec.Cmd
	var outputs [2]bytes.Buffer
	for i := range cmd {
		cmd[i] = exec.CommandContext(ctx, f.bin, "--role", "helper", "--command", "launch")
		cmd[i].Env = append(os.Environ(), "UNIC_HOME="+profile)
		cmd[i].Stdout = &outputs[i]
		cmd[i].Stderr = &outputs[i]
		if err := cmd[i].Start(); err != nil {
			unlock()
			t.Fatal(err)
		}
	}
	unlock()
	var pids [2]int
	for i, launcher := range cmd {
		if err := launcher.Wait(); err != nil {
			t.Errorf("launcher %d: %v: %s", i, err, outputs[i].String())
			continue
		}
		var info Info
		if err := json.Unmarshal(outputs[i].Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		pids[i] = info.PID
	}
	if pids[0] != 0 || pids[1] != 0 {
		t.Cleanup(func() { f.run(f.bin, "helper", "close") })
	}
	if pids[0] == 0 || pids[0] == old.Process.Pid || pids[0] != pids[1] {
		t.Fatalf("launchers did not converge: old %d, got %v", old.Process.Pid, pids)
	}
	if again := f.run(f.bin, "helper", "launch"); int(again["pid"].(float64)) != pids[0] {
		t.Fatal("second launch replaced successor")
	}
}

// A socket from another profile may point at exactly the same deleted
// installation. It must not be enough to authorize shutdown.
func TestHelperUpgradeRejectsForeignProfile(t *testing.T) {
	requirePeerPIDFD(t)
	f := newRoleFixture(t)
	old := f.start(f.bin, "helper")
	other := filepath.Join(f.dir, "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	root, err := runtimeDir(other)
	if err != nil {
		t.Fatal(err)
	}
	source := endpoint(filepath.Join(f.dir, "profile", "desktop-runtime"), Helper)
	if err := os.Link(source, endpoint(root, Helper)); err != nil {
		t.Fatal(err)
	}
	replacement := filepath.Join(f.dir, "package")
	f.build(replacement, "v2")
	if err := os.Rename(replacement, f.bin); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.bin, "--role", "helper", "--command", "launch")
	cmd.Env = append(os.Environ(), "UNIC_HOME="+other)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "profile lock") {
		t.Fatalf("expected profile mismatch, got %v: %s", err, out)
	}
	if !hasRoleLockFile(old.Process.Pid, filepath.Join(f.dir, "profile", "desktop-runtime"), legacyTray) {
		t.Fatal("other profile lost its helper")
	}
}

func TestUpgradeWaitsForViewExit(t *testing.T) {
	requirePeerPIDFD(t)
	t.Setenv("UNIC_TEST_DELAY_VIEW_EXIT", "1")
	f := newRoleFixture(t)
	old := f.start(f.bin, "gui")
	replacement := filepath.Join(f.dir, "package")
	f.build(replacement, "v2")
	if err := os.Rename(replacement, f.bin); err != nil {
		t.Fatal(err)
	}
	if got := f.run(f.bin, "gui", "retire-stale"); got["retired"] != true {
		t.Fatalf("retire: %v", got)
	}
	if hasRoleLockFile(old.Process.Pid, filepath.Join(f.dir, "profile", "desktop-runtime"), GUI) {
		t.Fatal("retirement returned while the old view still held gui.lock")
	}
	if err := old.Wait(); err != nil {
		t.Fatalf("view did not exit gracefully: %v", err)
	}
}

// The locked probe found a stale Helper, but it stopped listening before
// the launcher could reconnect. Its lock still blocks a new owner.
func TestHelperUpgradeDuringExit(t *testing.T) {
	dir := t.TempDir()
	root, err := runtimeDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	held, err := lock(filepath.Join(root, string(legacyTray)+".lock"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	_, err = releaseReplacedHelper(ctx, dir)
	held.release()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("missing listener with held lock: %v", err)
	}
	if info, err := releaseReplacedHelper(t.Context(), dir); err != nil || info.PID != 0 {
		t.Fatalf("exited Helper blocked replacement: %v, %v", info, err)
	}
	owner, err := Acquire(t.Context(), dir, Helper, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close() }()
	for _, probeErr := range []error{ErrUnavailable, errPeerExecutableUnavailable} {
		if info, err := helperAfterProbe(t.Context(), dir, probeErr); err != nil || info.PID != owner.Info().PID {
			t.Fatalf("did not reuse successor after %v: %v, %v", probeErr, info, err)
		}
	}
	if _, err := helperAfterProbe(t.Context(), dir, unix.EACCES); !errors.Is(err, unix.EACCES) {
		t.Fatalf("ignored access error: %v", err)
	}

	// A lock mismatch is fatal while the pinned process is alive. Once
	// that same process exits we can recheck without sending a signal.
	child := exec.CommandContext(t.Context(), "cat")
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	fd, err := unix.PidfdOpen(child.Process.Pid, 0)
	if err != nil {
		_ = input.Close()
		_ = child.Wait()
		if errors.Is(err, unix.ENOSYS) {
			return
		}
		t.Fatal(err)
	}
	defer func() { _ = unix.Close(fd) }()
	liveErr := missingPeerLock(fd)
	_ = input.Close()
	if err := child.Wait(); err != nil {
		t.Fatal(err)
	}
	if liveErr == nil || errors.Is(liveErr, unix.ESRCH) {
		t.Fatalf("live peer without profile lock: %v", liveErr)
	}
	if err := missingPeerLock(fd); !errors.Is(err, unix.ESRCH) {
		t.Fatalf("exited peer: %v", err)
	}
}
