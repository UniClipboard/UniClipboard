//go:build !windows

package desktopprocess

import (
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"
)

var errLockLost = errors.New("desktop role lock lost")

const endpointInterval = 2 * time.Second

// Only Accept changes the active socket. Close serializes with repair but
// can always interrupt a blocked Accept. Accepted streams belong to Owner.
type roleListener struct {
	mu         sync.Mutex
	closing    atomic.Bool
	lock       *roleLock
	root, path string
	next       time.Time
	active     *net.UnixListener
	file       os.FileInfo
	retry      time.Duration
}

func listen(root string, role Role, held *roleLock) (net.Listener, error) {
	path := endpoint(root, role)
	if err := prepareEndpoint(root, path); err != nil {
		return nil, err
	}
	if err := removeStale(path, held); err != nil {
		return nil, err
	}
	l := &roleListener{root: root, path: path, lock: held}
	if err := l.bind(); err != nil {
		return nil, err
	}
	l.next = time.Now().Add(endpointInterval)
	if err := l.active.SetDeadline(l.next); err != nil {
		_ = l.Close()
		return nil, err
	}
	return l, nil
}

// Only initial acquisition may remove a stale endpoint after a crash.
func removeStale(path string, held *roleLock) error {
	if err := held.check(); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return errors.New("desktop role endpoint is not a socket")
	}
	conn, err := net.DialTimeout("unix", path, time.Second)
	if err == nil {
		_ = conn.Close()
		return errors.New("unrecognized live desktop role listener")
	}
	if !errors.Is(err, unix.ECONNREFUSED) {
		return err
	}
	if held.check() != nil || !sameEntry(path, fi) {
		return errors.New("desktop role endpoint changed")
	}
	return os.Remove(path)
}

func prepareEndpoint(root, path string) error {
	dir := filepath.Dir(path)
	if dir == root {
		return checkPrivateDir(dir)
	}
	return privateDir(dir)
}

func sameEntry(path string, expected os.FileInfo) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode()&os.ModeSocket != 0 && os.SameFile(expected, fi)
}

// Stage under a private random name no longer than the shortest role
// basename (cue.sock). Link publishes the prepared inode without replacing
// an entry that appeared while the listener was being created.
func (l *roleListener) bind() error {
	dir := filepath.Dir(l.path)
	stage := filepath.Join(dir, rand.Text()[:8])
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: stage, Net: "unix"})
	if err != nil {
		return err
	}
	ln.SetUnlinkOnClose(false)
	file, err := os.Lstat(stage)
	if err != nil || file.Mode()&os.ModeSocket == 0 {
		_ = ln.Close()
		return errors.New("desktop role staging socket unavailable")
	}
	defer func() {
		if sameEntry(stage, file) {
			_ = os.Remove(stage)
		}
	}()
	if err := l.publish(stage, file); err != nil {
		_ = ln.Close()
		return err
	}
	if l.active != nil {
		_ = l.active.Close()
	}
	l.active, l.file = ln, file
	return nil
}

func (l *roleListener) publish(stage string, file os.FileInfo) error {
	if err := os.Chmod(stage, 0o600); err != nil {
		return err
	}
	if err := checkPrivateDir(filepath.Dir(stage)); err != nil {
		return err
	}
	if err := l.lock.check(); err != nil {
		return err
	}
	if !sameEntry(stage, file) {
		return errors.New("desktop role staging socket changed")
	}
	if l.closing.Load() {
		return net.ErrClosed
	}
	return os.Link(stage, l.path)
}

func (l *roleListener) Addr() net.Addr { return &net.UnixAddr{Name: l.path, Net: "unix"} }

func (l *roleListener) Close() error {
	l.closing.Store(true)
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil {
		return nil
	}
	err := l.active.Close()
	l.active = nil
	if l.lock.check() == nil && checkPrivateDir(filepath.Dir(l.path)) == nil && sameEntry(l.path, l.file) {
		err = errors.Join(err, os.Remove(l.path))
	}
	return err
}

func (l *roleListener) Accept() (net.Conn, error) {
	for {
		l.mu.Lock()
		ln := l.active
		l.mu.Unlock()
		if ln == nil || l.closing.Load() {
			return nil, net.ErrClosed
		}
		if !time.Now().Before(l.next) {
			if err := l.check(); err != nil {
				return nil, err
			}
			continue
		}
		conn, err := ln.Accept()
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			return conn, err
		}
		// Recheck the absolute deadline at the top, including under load.
	}
}

func (l *roleListener) check() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.active == nil || l.closing.Load() {
		return net.ErrClosed
	}
	lockErr := l.lock.check()
	if errors.Is(lockErr, errLockLost) || os.IsNotExist(lockErr) {
		slog.Warn("desktop IPC role lock lost")
		_ = l.active.Close()
		l.active = nil
		// Each native role has its own process and handles SIGTERM via its
		// normal shutdown context. Never signal a PID read from a lock file.
		_ = unix.Kill(os.Getpid(), unix.SIGTERM)
		return net.ErrClosed
	}
	if lockErr == nil && l.restore() {
		if l.retry != 0 {
			slog.Info("desktop IPC endpoint available")
		}
		l.retry = 0
	} else {
		if l.retry == 0 {
			slog.Warn("desktop IPC endpoint blocked")
		}
		l.retry = min(10*time.Second, max(endpointInterval, 2*l.retry))
	}
	l.next = time.Now().Add(max(endpointInterval, l.retry))
	return l.active.SetDeadline(l.next)
}

func (l *roleListener) restore() bool {
	if err := prepareEndpoint(l.root, l.path); err != nil {
		return false
	}
	fi, err := os.Lstat(l.path)
	if err == nil {
		return fi.Mode()&os.ModeSocket != 0 && os.SameFile(l.file, fi)
	}
	if !os.IsNotExist(err) || l.lock.check() != nil {
		return false
	}
	if l.bind() != nil {
		return false
	}
	slog.Info("desktop IPC endpoint restored")
	return true
}
