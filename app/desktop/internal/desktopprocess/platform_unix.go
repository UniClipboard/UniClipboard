//go:build !windows

package desktopprocess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/unix"

	"github.com/uniclipboard/unic/internal/servicelaunch"
)

func samePath(a, b string) bool { return a == b }
func privateDir(path string) error {
	if err := os.Mkdir(path, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	return checkPrivateDir(path)
}
func checkPrivateDir(path string) error {
	var native unix.Stat_t
	if err := unix.Lstat(path, &native); err != nil {
		return err
	}
	if native.Mode&unix.S_IFMT != unix.S_IFDIR || native.Mode&0o077 != 0 {
		return errors.New("desktop runtime directory must be private and not a symlink")
	}
	if native.Uid != uint32(os.Geteuid()) {
		return errors.New("desktop runtime directory belongs to another user")
	}
	return nil
}
func lock(path string) (*roleLock, error) {
	fd, err := unix.Open(path, unix.O_CREAT|unix.O_RDWR|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0o600)
	if err != nil {
		return nil, err
	}
	if err = unix.Flock(fd, unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = unix.Close(fd)
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, ErrRunning
		}
		return nil, err
	}
	release := func() { _ = unix.Flock(fd, unix.LOCK_UN); _ = unix.Close(fd) }
	var locked unix.Stat_t
	if err := unix.Fstat(fd, &locked); err != nil {
		release()
		return nil, err
	}
	return &roleLock{release: release, check: func() error {
		var now unix.Stat_t
		if err := unix.Lstat(path, &now); err != nil {
			return err
		}
		if now.Dev != locked.Dev || now.Ino != locked.Ino {
			return errLockLost
		}
		return nil
	}}, nil
}

func endpoint(root string, role Role) string {
	path := filepath.Join(root, string(role)+".sock")
	if len(path) < len(unix.RawSockaddrUnix{}.Path) {
		return path
	}
	return hashedEndpoint(root, role)
}

func hashedEndpoint(root string, role Role) string {
	sum := sha256.Sum256([]byte(root))
	return fmt.Sprintf("/tmp/unic-desktop-%d/%s-%s.sock", os.Getuid(), hex.EncodeToString(sum[:16]), role)
}
func dialSocket(ctx context.Context, path string) (net.Conn, error) {
	var d net.Dialer
	if err := checkPrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("invalid desktop role endpoint")
	}
	return d.DialContext(ctx, "unix", path)
}

func dial(ctx context.Context, root string, role Role) (net.Conn, error) {
	path := endpoint(root, role)
	conn, err := dialSocket(ctx, path)
	// A released build may still own the profile lock at the old address.
	if !errors.Is(err, unix.ENOENT) && !errors.Is(err, unix.ECONNREFUSED) {
		return conn, err
	}
	old := hashedEndpoint(root, role)
	if path == old {
		return nil, err
	}
	return dialSocket(ctx, old)
}

func configureRoleProcess(cmd *exec.Cmd) { servicelaunch.ConfigureProcess(cmd) }

func statFileStamp(path string) (fileStamp, bool) {
	var st unix.Stat_t
	if err := unix.Stat(path, &st); err != nil {
		return fileStamp{}, false
	}
	return unixFileStamp(&st)
}

func fdFileStamp(f *os.File) (fileStamp, bool) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return fileStamp{}, false
	}
	return unixFileStamp(&st)
}

func isPeerClosedPlatform(err error) bool {
	return errors.Is(err, unix.ECONNRESET) || errors.Is(err, unix.EPIPE)
}
