package desktopprocess

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/unix"

	"github.com/uniclipboard/unic/internal/servicelaunch"
)

// Called under install.lock. Only a stale build can authorize a retirement
// attempt. A disappearing peer warrants another observation, never a signal.
func helperAfterProbe(ctx context.Context, dir string, probeErr error) (Info, error) {
	switch {
	case errors.Is(probeErr, ErrStaleBuild):
		return releaseReplacedHelper(ctx, dir)
	case errors.Is(probeErr, ErrUnavailable), errors.Is(probeErr, errPeerExecutableUnavailable):
		return recheckExitingHelper(ctx, dir)
	default:
		return Info{}, probeErr
	}
}

// The launcher holds install.lock. Only the Helper can release its runtime
// and distinguish a borrowed standalone daemon from one it owns. Give it
// SIGTERM through the live endpoint's pidfd, never SIGKILL or a numeric PID.
func releaseReplacedHelper(ctx context.Context, dir string) (Info, error) {
	sender, err := identity(dir, Helper)
	if err != nil {
		return Info{}, err
	}
	expected, err := roleOwner(sender)
	if err != nil {
		return Info{}, err
	}
	root, err := runtimeDir(sender.Profile)
	if err != nil {
		return Info{}, err
	}
	conn, err := dial(ctx, root, Helper)
	if err == nil {
		err = retireUnlinked(ctx, conn, root, expected)
		_ = conn.Close()
	}
	if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ECONNREFUSED) &&
		!errors.Is(err, unix.ESRCH) && !errors.Is(err, unix.ECONNRESET) &&
		!errors.Is(err, errPeerExecutableUnavailable) {
		return Info{}, err
	}
	return recheckExitingHelper(ctx, dir)
}

// The old Helper can exit between the locked probe and peer lookup. Never
// replay the signal. Reuse a verified successor or wait for the lock to clear.
func recheckExitingHelper(ctx context.Context, dir string) (Info, error) {
	wait, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var current Info
	err := servicelaunch.Wait(wait, func() (bool, error) {
		if err := wait.Err(); err != nil {
			return false, err
		}
		info, err := Probe(wait, dir, Helper)
		if err == nil {
			current = info
			return true, nil
		}
		if errors.Is(err, errPeerExecutableUnavailable) {
			return false, nil // Still connected to an unverified peer.
		}
		if !errors.Is(err, ErrUnavailable) {
			return false, err
		}
		held, err := BackgroundRoleOwnsLock(dir)
		return !held, err
	})
	return current, err
}

// Closing the IPC listener does not release the role lock. Wait for the
// exact process to exit, even if its window ignores the first close request.
func retireUnlinked(ctx context.Context, conn net.Conn, root string, expected Info) error {
	fd, err := peerPIDFD(conn)
	if expected.Role == Helper && errors.Is(err, unix.EINVAL) {
		// Some kernels return EINVAL for an already reaped socket peer.
		return errPeerExecutableUnavailable
	}
	if err != nil {
		return fmt.Errorf("%w: cannot pin desktop peer: %w", ErrStaleBuild, err)
	}
	defer func() { _ = unix.Close(fd) }()
	path, pid, err := peerExecutable(conn, false)
	if err != nil {
		return err
	}
	if pid <= 0 || pid == os.Getpid() || path != expected.BinaryPath+" (deleted)" {
		return fmt.Errorf("%w: expected an unlinked desktop peer", ErrStaleBuild)
	}
	// A literal file name ending in " (deleted)" is not a package swap.
	var exe unix.Stat_t
	if err := unix.Stat(fmt.Sprintf("/proc/%d/exe", pid), &exe); err != nil {
		return fmt.Errorf("%w: stat desktop executable: %w", ErrStaleBuild, err)
	}
	if exe.Nlink != 0 {
		return fmt.Errorf("%w: desktop executable is still linked", ErrStaleBuild)
	}
	lockRole := expected.Role
	if lockRole == Helper {
		lockRole = legacyTray
	}
	if !hasRoleLockFile(pid, root, lockRole) {
		return missingPeerLock(fd)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := unix.PidfdSendSignal(fd, unix.SIGTERM, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	if expected.Role == Helper {
		return waitPeerExit(ctx, fd, 40*time.Second)
	}
	// Preserve the existing view-only escalation policy, using the same
	// kernel handle for both signals. Never escalate on caller cancellation.
	err = waitPeerExit(ctx, fd, 2*time.Second)
	if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
		return err
	}
	if current, lookupErr := processExecutable(pid); lookupErr != nil || current != path {
		return waitPeerExit(ctx, fd, 3*time.Second)
	}
	if err := unix.PidfdSendSignal(fd, unix.SIGKILL, nil, 0); err != nil && !errors.Is(err, unix.ESRCH) {
		return err
	}
	return waitPeerExit(ctx, fd, 3*time.Second)
}

func waitPeerExit(ctx context.Context, fd int, limit time.Duration) error {
	wait, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	return servicelaunch.Wait(wait, func() (bool, error) { return peerExited(fd) })
}

func peerExited(fd int) (bool, error) {
	events := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	_, err := unix.Poll(events, 0)
	if errors.Is(err, unix.EINTR) {
		return false, nil
	}
	return events[0].Revents&(unix.POLLIN|unix.POLLHUP) != 0, err
}

func missingPeerLock(fd int) error {
	// Only the kernel handle can distinguish exit from a live foreign owner.
	if exited, err := peerExited(fd); err == nil && exited {
		return unix.ESRCH
	}
	return errors.New("cannot verify replaced desktop peer's profile lock")
}

func peerPIDFD(conn net.Conn) (int, error) {
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		return -1, errors.New("expected Unix role socket")
	}
	raw, err := socket.SyscallConn()
	if err != nil {
		return -1, err
	}
	var fd int
	var sockErr error
	if err := raw.Control(func(s uintptr) {
		fd, sockErr = unix.GetsockoptInt(int(s), unix.SOL_SOCKET, unix.SO_PEERPIDFD)
	}); err != nil {
		return -1, err
	}
	return fd, sockErr
}

func hasRoleLockFile(pid int, root string, role Role) bool {
	lock, err := os.Lstat(filepath.Join(root, string(role)+".lock"))
	if err != nil || !lock.Mode().IsRegular() {
		return false
	}
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, entry := range entries {
		if file, err := os.Stat(filepath.Join(dir, entry.Name())); err == nil && os.SameFile(file, lock) {
			return true
		}
	}
	return false
}
