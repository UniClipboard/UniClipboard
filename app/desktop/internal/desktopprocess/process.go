// Package desktopprocess provides private, profile-scoped Desktop role IPC.
// Engine and service code do not import this package.
package desktopprocess

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopimage"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

type Role string

const (
	Helper     Role = "helper"
	GUI        Role = "gui"
	QuickPanel Role = "quick-panel"
	Cue        Role = "cue"
	Stack      Role = "stack"
	Update     Role = "update"
	legacyTray Role = "tray"
)

// ErrRetiring means the role rejected a command before executing it.
var ErrRetiring = errors.New("desktop role retiring")

var ErrRunning = errors.New("desktop role already running")
var ErrUnavailable = errors.New("desktop role unavailable")
var ErrStaleBuild = errors.New("desktop role belongs to a previous build")

var roleCallTimeout = 30 * time.Second
var dialRole = dial

type Info struct {
	Role         Role      `json:"role"`
	PID          int       `json:"pid"`
	StartedAt    time.Time `json:"started_at"`
	Profile      string    `json:"profile"`
	BinaryPath   string    `json:"binary_path"`
	BinarySHA256 string    `json:"binary_sha256"`
}
type Handler func(context.Context, string, json.RawMessage) (any, error)

type afterReply struct {
	value any
	after func(written bool)
}

// ReplyAfter schedules after only when the response has been encoded and fully
// written to the connection. Encoding or write failure does not run after.
// The callback runs in a separate goroutine so it may close the role owner.
// A completed write acknowledges the command; it does not acknowledge that the
// callback has finished. Callers that need completion must probe the role.
func ReplyAfter(value any, after func()) any {
	return ReplyWithCompletion(value, func(written bool) {
		if written {
			after()
		}
	})
}

// ReplyWithCompletion reports whether writing the response succeeded.
func ReplyWithCompletion(value any, after func(written bool)) any {
	return afterReply{value: value, after: after}
}

type request struct {
	Identity Info            `json:"identity"`
	Command  string          `json:"command"`
	Payload  json.RawMessage `json:"payload"`
}
type response struct {
	Identity  Info            `json:"identity"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
	ErrorCode string          `json:"error_code,omitempty"`
}
type Owner struct {
	info         Info
	listener     net.Listener
	closeOnce    sync.Once
	closeErr     error
	stopListener func() bool
	unlock       func()
	cancel       context.CancelFunc
	once         sync.Once
	workers      sync.WaitGroup
}

type roleLock struct {
	release func()
	check   func() error
}

func validRole(role Role) bool {
	return role == Helper || role == GUI || role == QuickPanel || role == Cue || role == Stack || role == Update
}

func identity(dir string, role Role) (Info, error) {
	if !validRole(role) {
		return Info{}, errors.New("invalid desktop role")
	}
	profile, err := filepath.Abs(dir)
	if err != nil {
		return Info{}, err
	}
	profile, err = paths.EvalSymlinks(profile)
	if err != nil {
		return Info{}, err
	}
	program, hash, err := selfExecutable()
	if err != nil {
		return Info{}, err
	}
	return Info{Role: role, PID: os.Getpid(), StartedAt: time.Now().UTC(), Profile: profile, BinaryPath: program, BinarySHA256: hash}, nil
}

type fileStamp struct {
	dev       uint64
	ino       uint64
	size      int64
	mtimeSec  int64
	mtimeNsec int64
	ctimeSec  int64
	ctimeNsec int64
}

type imageDigests struct{ hash, build string }

var self struct {
	once sync.Once
	path string
	imageDigests
	stamp    fileStamp
	hasStamp bool
	err      error
}

func fileHash(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	sum := sha256.New()
	_, copyErr := io.Copy(sum, f)
	closeErr := f.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func hashFileWithStamp(path string) (imageDigests, fileStamp, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return imageDigests{}, fileStamp{}, false, err
	}
	stamp, ok := fdFileStamp(f)
	target := ""
	if Paired {
		target = runtime.GOOS
	}
	hash, build, copyErr := desktopimage.Digests(f, target)
	closeErr := f.Close()
	if err := errors.Join(copyErr, closeErr); err != nil {
		return imageDigests{}, fileStamp{}, false, err
	}
	if ok {
		if cur, curOK := statFileStamp(path); !curOK || cur != stamp {
			ok = false
		}
	}
	return imageDigests{hash, build}, stamp, ok, nil
}

func selfExecutable() (string, string, error) {
	self.once.Do(func() {
		self.path, self.err = os.Executable()
		if self.err != nil {
			return
		}
		self.path, self.err = paths.EvalSymlinks(self.path)
		if self.err != nil {
			return
		}
		self.imageDigests, self.stamp, self.hasStamp, self.err = hashFileWithStamp(self.path)
	})
	if self.err != nil {
		return "", "", self.err
	}
	if self.hasStamp {
		if cur, ok := statFileStamp(self.path); ok && cur == self.stamp {
			return self.path, self.hash, nil
		}
	}
	hash, err := fileHash(self.path)
	if err != nil {
		return "", "", err
	}
	if hash != self.hash {
		return "", "", errors.New("desktop executable changed; restart the application")
	}
	return self.path, self.hash, nil
}

var errPeerExecutableUnavailable = errors.New("desktop IPC peer executable unavailable")

// The server obtains sender identity from the OS before decoding a request.
// The client already knows which image is allowed to own the requested role.
func verifyPeer(conn net.Conn, server bool, expected *Info) (int, error) {
	rawPath, pid, err := peerExecutable(conn, server)
	if err != nil {
		return 0, errPeerExecutableUnavailable
	}
	path, err := paths.EvalSymlinks(rawPath)
	if err != nil || ((!server || !Paired) && !samePath(path, expected.BinaryPath)) {
		if !server && isReplacedExecutable(rawPath, expected.BinaryPath) {
			return 0, fmt.Errorf("%w: desktop IPC peer executable replaced", ErrStaleBuild)
		}
		return 0, errors.New("desktop IPC peer executable mismatch")
	}
	if Paired {
		if err := verifyInstalledPeer(expected, path, server); err != nil {
			return 0, err
		}
		return pid, nil
	}
	if self.hasStamp && expected.BinarySHA256 == self.hash && samePath(path, self.path) {
		if cur, ok := statFileStamp(path); ok && cur == self.stamp {
			return pid, nil
		}
	}
	hash, err := fileHash(path)
	if err != nil || hash != expected.BinarySHA256 {
		if !server {
			return 0, fmt.Errorf("%w: desktop IPC peer build mismatch", ErrStaleBuild)
		}
		return 0, errors.New("desktop IPC peer build mismatch")
	}
	return pid, nil
}

func canonicalPeerPath(path string) string {
	if resolved, err := paths.EvalSymlinks(path); err == nil {
		return resolved
	}
	dir := filepath.Dir(path)
	if resolvedDir, err := paths.EvalSymlinks(dir); err == nil {
		return filepath.Join(resolvedDir, filepath.Base(path))
	}
	return filepath.Clean(path)
}

func isMovedAsideName(peerBase, expectedBase string) bool {
	prefix := "." + expectedBase + ".old-"
	if len(peerBase) <= len(prefix) || !samePath(peerBase[:len(prefix)], prefix) {
		return false
	}
	for i := len(prefix); i < len(peerBase); i++ {
		if peerBase[i] < '0' || peerBase[i] > '9' {
			return false
		}
	}
	return true
}

// isReplacedExecutable reports whether peerPath is a previous build of
// expectedPath that an in-place or staged updater moved aside or unlinked.
// Unrecognized executables in the same directory return false.
func isReplacedExecutable(peerPath, expectedPath string) bool {
	if peerPath == "" || expectedPath == "" {
		return false
	}
	expected := canonicalPeerPath(expectedPath)
	if trimmed, ok := strings.CutSuffix(peerPath, " (deleted)"); ok {
		if samePath(canonicalPeerPath(trimmed), expected) {
			return true
		}
	}
	peer := canonicalPeerPath(peerPath)
	if samePath(filepath.Dir(peer), filepath.Dir(expected)) {
		if isMovedAsideName(filepath.Base(peer), filepath.Base(expected)) {
			return true
		}
	}
	// macOS staged updates move <App>.app into .<App>.app.update-<id>/old
	// beside the bundle while old child roles may still be running.
	if macOSBundleOldExecutable(peer, expected) {
		return true
	}
	return false
}

func macOSBundleOldExecutable(peer, expected string) bool {
	if !samePath(filepath.Base(peer), filepath.Base(expected)) {
		return false
	}
	// Expected: <parent>/<Name>.app/Contents/MacOS/<bin>
	macOSDir := filepath.Dir(expected)
	contentsDir := filepath.Dir(macOSDir)
	bundleDir := filepath.Dir(contentsDir)
	if filepath.Base(macOSDir) != "MacOS" || filepath.Base(contentsDir) != "Contents" || !strings.HasSuffix(bundleDir, ".app") {
		return false
	}
	peerMacOS := filepath.Dir(peer)
	peerContents := filepath.Dir(peerMacOS)
	peerOld := filepath.Dir(peerContents)
	peerWork := filepath.Dir(peerOld)
	if filepath.Base(peerMacOS) != "MacOS" || filepath.Base(peerContents) != "Contents" || filepath.Base(peerOld) != "old" {
		return false
	}
	if !samePath(filepath.Dir(peerWork), filepath.Dir(bundleDir)) {
		return false
	}
	prefix := "." + filepath.Base(bundleDir) + ".update-"
	return strings.HasPrefix(filepath.Base(peerWork), prefix) && len(filepath.Base(peerWork)) > len(prefix)
}
func sameIdentity(a, b Info) bool {
	return a.Profile == b.Profile && a.Role == b.Role && samePath(a.BinaryPath, b.BinaryPath) && a.BinarySHA256 == b.BinarySHA256
}

func runtimeDir(profile string) (string, error) {
	path := filepath.Join(profile, "desktop-runtime")
	if err := privateDir(path); err != nil {
		return "", err
	}
	return path, nil
}

// HoldUpdateInstallation serializes an executable swap with Desktop startup.
func HoldUpdateInstallation(ctx context.Context, dir string) (func(), error) {
	root, err := runtimeDir(dir)
	if err != nil {
		return nil, err
	}
	var held *roleLock
	err = servicelaunch.Wait(ctx, func() (bool, error) {
		candidate, lockErr := lock(filepath.Join(root, "install.lock"))
		if errors.Is(lockErr, ErrRunning) {
			return false, nil
		}
		held = candidate
		return lockErr == nil, lockErr
	})
	if err != nil {
		return nil, err
	}
	return held.release, nil
}

// Acquire holds a kernel lock for the entire role lifetime. It never trusts a PID file.
// ErrRunning is returned only after the existing endpoint passes identity checks.
func Acquire(ctx context.Context, dir string, role Role, handler Handler) (*Owner, error) {
	info, err := identity(dir, role)
	if err != nil {
		return nil, err
	}
	if Paired {
		owner, err := roleOwner(info)
		if err != nil {
			return nil, err
		}
		if !sameIdentity(owner, info) {
			return nil, errors.New("wrong executable for desktop role")
		}
	}
	root, err := runtimeDir(info.Profile)
	if err != nil {
		return nil, err
	}
	lockRole := role
	if role == Helper {
		// Old and new builds must contend on the same kernel lock.
		lockRole = legacyTray
	}
	lockPath := filepath.Join(root, string(lockRole)+".lock")
	held, err := lock(lockPath)
	if role == QuickPanel && errors.Is(err, ErrRunning) {
		waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err = servicelaunch.Wait(waitCtx, func() (bool, error) {
			// The previous owner may have closed its listener during retirement.
			if _, probeErr := Probe(waitCtx, dir, role); probeErr == nil {
				return false, ErrRunning
			} else if !errors.Is(probeErr, ErrUnavailable) {
				return false, probeErr
			}
			var lockErr error
			held, lockErr = lock(lockPath)
			if errors.Is(lockErr, ErrRunning) {
				return false, nil
			}
			return lockErr == nil, lockErr
		})
	} else if role == Helper && errors.Is(err, ErrRunning) {
		held, err = acquireHelperAfterUpgrade(ctx, root, lockPath, info)
		if err != nil {
			return nil, err
		}
	}
	if err != nil {
		if role != QuickPanel && errors.Is(err, ErrRunning) {
			// The winning launcher may still be opening its endpoint.
			ready, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			probeErr := servicelaunch.Wait(ready, func() (bool, error) {
				_, err := Probe(ready, dir, role)
				if errors.Is(err, ErrUnavailable) {
					return false, nil
				}
				return err == nil, err
			})
			if probeErr != nil {
				return nil, probeErr
			}
		}
		return nil, err
	}
	ln, err := listen(root, role, held)
	if err != nil {
		held.release()
		return nil, err
	}
	ownerCtx, cancel := context.WithCancel(ctx)
	owner := &Owner{info: info, listener: ln, unlock: held.release, cancel: cancel}
	owner.stopListener = context.AfterFunc(ownerCtx, func() { _ = owner.closeListener() })
	owner.workers.Add(1)
	go func() {
		defer owner.workers.Done()
		limit := make(chan struct{}, 32)
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			select {
			case limit <- struct{}{}:
			default:
				_ = conn.Close()
				continue
			}
			owner.workers.Add(1)
			go func() {
				defer owner.workers.Done()
				defer func() { <-limit }()
				defer func() { _ = conn.Close() }()
				stop := context.AfterFunc(ownerCtx, func() { _ = conn.Close() })
				defer stop()
				_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
				sender := info
				peerPID, peerErr := verifyPeer(conn, true, &sender)
				if peerErr != nil {
					return
				}
				decoder := json.NewDecoder(io.LimitReader(conn, 1<<20))
				var req request
				if err := decoder.Decode(&req); err != nil {
					return
				}
				reply := response{Identity: info}
				var after func(bool)
				switch {
				case !sameIdentity(req.Identity, sender) || req.Identity.PID != peerPID:
					reply.Error = "desktop IPC identity mismatch"
				case req.Command == "__probe":
					reply.Result, _ = json.Marshal(info)
				case handler == nil:
					reply.Error = "desktop role command unavailable"
				default:
					value, err := handler(ownerCtx, req.Command, req.Payload)
					if err != nil {
						reply.Error = err.Error()
						if errors.Is(err, ErrUnavailable) {
							reply.ErrorCode = "unavailable"
						} else if errors.Is(err, servicelaunch.ErrBackgroundApproval) {
							reply.ErrorCode = "background_approval"
						} else if errors.Is(err, ErrRetiring) {
							reply.ErrorCode = "retiring"
						}
					} else {
						if deferred, ok := value.(afterReply); ok {
							value, after = deferred.value, deferred.after
						}
						reply.Result, err = json.Marshal(value)
						if err != nil {
							reply.Error = "desktop IPC result encoding failed"
						}
					}
				}
				if err := json.NewEncoder(conn).Encode(reply); after != nil {
					go after(err == nil && reply.Error == "")
				}
			}()
		}
	}()
	return owner, nil
}

func acquireHelperAfterUpgrade(ctx context.Context, root, lockPath string, info Info) (*roleLock, error) {
	ready, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	legacy := info
	legacy.Role = legacyTray
	if Paired {
		var e error
		if legacy, e = roleOwner(legacy); e != nil {
			return nil, e
		}
	}
	var held *roleLock
	err := servicelaunch.Wait(ready, func() (bool, error) {
		candidate, err := lock(lockPath)
		if !errors.Is(err, ErrRunning) {
			held = candidate
			return err == nil, err
		}
		if _, err := Probe(ready, info.Profile, Helper); !errors.Is(err, ErrUnavailable) {
			if err == nil {
				return false, ErrRunning
			}
			return false, err
		}
		conn, err := dial(ready, root, legacyTray)
		if err != nil {
			return false, nil // A launcher may still be opening its endpoint.
		}
		defer func() { _ = conn.Close() }()
		retired, err := retireStalePeer(ready, conn, root, legacy)
		if err == nil && !retired {
			err = errors.New("the previous desktop background role is still running")
		}
		return false, err // Wait for the actual lock release after retirement.
	})
	return held, err
}

// BackgroundRoleOwnsLock reports whether a helper or a legacy tray owns the profile.
func BackgroundRoleOwnsLock(dir string) (bool, error) {
	return ownsRoleLock(dir, legacyTray)
}

// StandaloneCueOwnsLock covers startup and shutdown gaps in the Cue listener.
func StandaloneCueOwnsLock(dir string) (bool, error) {
	return ownsRoleLock(dir, Cue)
}

func ownsRoleLock(dir string, role Role) (bool, error) {
	root, err := runtimeDir(dir)
	if err != nil {
		return false, err
	}
	held, err := lock(filepath.Join(root, string(role)+".lock"))
	if errors.Is(err, ErrRunning) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	held.release()
	return false, nil
}

// Info identifies this role owner. StartedAt is the role acquisition timestamp.
func (o *Owner) Info() Info { return o.info }
func (o *Owner) closeListener() error {
	o.closeOnce.Do(func() { o.closeErr = o.listener.Close() })
	return o.closeErr
}

// Drain stops admission and lets accepted requests send their final replies.
func (o *Owner) Drain() {
	_ = o.closeListener()
	o.workers.Wait()
}

func (o *Owner) Close() error {
	var err error
	o.once.Do(func() {
		if o.stopListener != nil {
			o.stopListener()
		}
		err = o.closeListener()
		o.cancel()
		o.workers.Wait()
		o.unlock()
	})
	return err
}

// Call sends one bounded command. The receiver and sender must belong to the same
// profile and verified build. The private endpoint is the access boundary.
func Call(ctx context.Context, dir string, role Role, command string, payload, result any) error {
	_, err := callOnce(ctx, dir, role, command, payload, result)
	return err
}

func callOnce(ctx context.Context, dir string, role Role, command string, payload, result any) (bool, error) {
	deadline := time.Now().Add(roleCallTimeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	sender, err := identity(dir, role)
	if err != nil {
		return false, err
	}
	info, err := roleOwner(sender)
	if err != nil {
		return false, err
	}
	root, err := runtimeDir(info.Profile)
	if err != nil {
		return false, err
	}
	conn, err := dialRole(ctx, root, role)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return false, ctxErr
		}
		return false, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	peerPID, err := verifyPeer(conn, false, &info)
	if err != nil {
		return false, classifyPanelDisconnect(ctx, dir, role, command, 0, err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return true, err
	}
	if len(raw) > 1<<19 {
		return true, errors.New("desktop IPC payload too large")
	}
	if err := json.NewEncoder(conn).Encode(request{Identity: sender, Command: command, Payload: raw}); err != nil {
		return true, classifyPanelDisconnect(ctx, dir, role, command, peerPID, connIOError(ctx, deadline, err))
	}
	var reply response
	if err := json.NewDecoder(io.LimitReader(conn, 1<<20)).Decode(&reply); err != nil {
		return true, classifyPanelDisconnect(ctx, dir, role, command, peerPID, connIOError(ctx, deadline, err))
	}
	if !sameIdentity(info, reply.Identity) || reply.Identity.PID != peerPID {
		if reply.Identity.Profile == info.Profile && reply.Identity.Role == info.Role && samePath(reply.Identity.BinaryPath, info.BinaryPath) && reply.Identity.BinarySHA256 != info.BinarySHA256 && reply.Identity.PID == peerPID {
			return false, fmt.Errorf("%w: desktop IPC owner build mismatch", ErrStaleBuild)
		}
		return false, errors.New("desktop IPC owner identity mismatch")
	}
	if reply.Error != "" {
		if reply.ErrorCode == "background_approval" {
			return true, servicelaunch.ErrBackgroundApproval
		}
		if reply.ErrorCode == "retiring" {
			return true, ErrRetiring
		}
		if reply.ErrorCode == "unavailable" {
			return true, fmt.Errorf("%w: %s", ErrUnavailable, reply.Error)
		}
		return true, errors.New(reply.Error)
	}
	if result != nil && len(reply.Result) != 0 {
		return true, json.Unmarshal(reply.Result, result)
	}
	return true, nil
}

// connIOError reports the call deadline or cancellation instead of the
// connection error it caused. The AfterFunc that closes a stalled connection
// makes reads return net.ErrClosed; surfacing the context error prevents Probe
// from treating that expiration as a transient peer close and retrying.
func connIOError(ctx context.Context, deadline time.Time, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	// The connection deadline and the context deadline are equal. The timer
	// goroutine that records context.DeadlineExceeded can lose the race against
	// a read that observes the same deadline, so compare the clock as well.
	// Apply the deadline mapping only to errors the deadline or the stalled
	// connection close caused (net.ErrClosed and read timeouts). Live peer
	// closes such as io.EOF must still reach Probe unchanged.
	if (!isPeerClosed(err) || errors.Is(err, net.ErrClosed)) && !time.Now().Before(deadline) {
		return context.DeadlineExceeded
	}
	return err
}

// A connection still waiting in the accept queue can break when the panel
// closes its listener. Check that the original owner left before retrying an
// opening or dismissal whose reply could have been lost.
func classifyPanelDisconnect(ctx context.Context, dir string, role Role, command string, peerPID int, err error) error {
	if role != QuickPanel || ctx.Err() != nil {
		return err
	}
	peerUnknown := errors.Is(err, errPeerExecutableUnavailable)
	if !peerUnknown && !isPeerClosed(err) {
		return err
	}
	switch command {
	case "status", "activate", "focus", "favorites", "prewarm", "close", "quit":
	default:
		return err
	}
	current, probeErr := Probe(ctx, dir, role)
	if errors.Is(probeErr, ErrUnavailable) || (probeErr == nil && current.PID != peerPID) {
		return errors.Join(ErrUnavailable, err)
	}
	return err
}

func isPeerClosed(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	return isPeerClosedPlatform(err)
}

func Probe(ctx context.Context, dir string, role Role) (Info, error) {
	for attempt := 0; ; attempt++ {
		var result Info
		verified, err := callOnce(ctx, dir, role, "__probe", nil, &result)
		if err == nil {
			return result, nil
		}
		// A closing window can exit between the PID and executable lookups.
		// Reconnect once for a fully verified probe. Never replay the quit.
		recheck := attempt == 0 && (role == GUI || role == QuickPanel) && errors.Is(err, errPeerExecutableUnavailable)
		if ctx.Err() != nil || (!recheck && (!verified || !isPeerClosed(err))) {
			return Info{}, err
		}
		select {
		case <-ctx.Done():
			return Info{}, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// RetireStale terminates an orphaned previous-build view role that still owns
// this profile's private IPC endpoint after an executable replacement. It
// refuses unrecognized executables and never touches a live current-build role.
func RetireStale(ctx context.Context, dir string, role Role) (bool, error) {
	if role != GUI && role != QuickPanel && role != Cue && role != Stack && role != Update {
		return false, errors.New("stale retirement is limited to view roles")
	}
	sender, err := identity(dir, role)
	if err != nil {
		return false, err
	}
	info, err := roleOwner(sender)
	if err != nil {
		return false, err
	}
	root, err := runtimeDir(info.Profile)
	if err != nil {
		return false, err
	}
	conn, err := dial(ctx, root, role)
	if err != nil {
		return false, nil
	}
	retired, err := retireStalePeer(ctx, conn, root, info)
	_ = conn.Close()
	if err != nil || !retired {
		return retired, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err = servicelaunch.Wait(waitCtx, func() (bool, error) {
		_, probeErr := Probe(waitCtx, dir, role)
		if errors.Is(probeErr, ErrUnavailable) {
			return true, nil
		}
		return false, nil
	})
	return err == nil, err
}

// Launch starts the installed executable for a detached role. Concurrent
// launches converge on the role lock. It never activates or toggles an existing role.
func Launch(ctx context.Context, dir, socket string, role Role, args ...string) (Info, error) {
	return LaunchEnv(ctx, dir, socket, role, os.Environ(), args...)
}

// LaunchEnv starts a role with the caller's environment. The selected profile
// and service socket always override inherited values.
func LaunchEnv(ctx context.Context, dir, socket string, role Role, environment []string, args ...string) (Info, error) {
	info, _, err := LaunchEnvWithExit(ctx, dir, socket, role, environment, args...)
	return info, err
}

// LaunchEnvWithExit returns the exit signal of a child it starts. An
// already-running role has no exit signal.
func LaunchEnvWithExit(ctx context.Context, dir, socket string, role Role, environment []string, args ...string) (Info, <-chan struct{}, error) {
	if err := ctx.Err(); err != nil {
		return Info{}, nil, err
	}
	existing, probeErr := Probe(ctx, dir, role)
	if probeErr == nil {
		return existing, nil, nil
	}
	// A concurrent upgrade launcher may have already stopped the old
	// Helper between connecting and looking up its executable. Re-probe
	// under install.lock before deciding whether anything can be replaced.
	recheck := role == Helper && runtime.GOOS == "linux" &&
		(errors.Is(probeErr, ErrStaleBuild) || errors.Is(probeErr, errPeerExecutableUnavailable))
	if !errors.Is(probeErr, ErrUnavailable) && !recheck {
		return Info{}, nil, probeErr
	}
	if role == Helper {
		unlock, err := HoldUpdateInstallation(ctx, dir)
		if err != nil {
			return Info{}, nil, err
		}
		defer unlock()
		// Another launcher can create the tray while we wait for the lock.
		if existing, err := Probe(ctx, dir, role); err == nil {
			return existing, nil, nil
		} else if !errors.Is(err, ErrUnavailable) || recheck {
			current, err := helperAfterProbe(ctx, dir, err)
			if err != nil || current.PID != 0 {
				return current, nil, err
			}
		}
	}
	program, err := Executable(role)
	if err != nil {
		return Info{}, nil, err
	}
	cmd := exec.Command(program, append([]string{"--role", string(role)}, args...)...)
	configureRoleProcess(cmd)
	env := make([]string, 0, len(environment)+2)
	for _, entry := range environment {
		if !strings.HasPrefix(entry, "UNIC_HOME=") && !strings.HasPrefix(entry, "UNIC_SOCK=") {
			env = append(env, entry)
		}
	}
	cmd.Env = append(env, "UNIC_HOME="+dir, "UNIC_SOCK="+socket)
	root, err := runtimeDir(dir)
	if err != nil {
		return Info{}, nil, err
	}
	log, err := os.OpenFile(filepath.Join(root, string(role)+".log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return Info{}, nil, err
	}
	cmd.Stdout, cmd.Stderr = log, log
	if err := ctx.Err(); err != nil {
		_ = log.Close()
		return Info{}, nil, err
	}
	err = cmd.Start()
	_ = log.Close()
	if err != nil {
		return Info{}, nil, err
	}
	done := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(done)
	}()
	var info Info
	startup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err = servicelaunch.Wait(startup, func() (bool, error) {
		var probeErr error
		info, probeErr = Probe(startup, dir, role)
		if probeErr == nil {
			return true, nil
		}
		if !errors.Is(probeErr, ErrUnavailable) {
			return false, probeErr
		}
		select {
		case <-done:
			if waitErr != nil {
				return false, fmt.Errorf("desktop role exited before readiness: %w", waitErr)
			}
			return false, errors.New("desktop role exited before readiness")
		default:
		}
		return false, nil
	})
	if err != nil {
		_ = cmd.Process.Kill()
		return info, nil, err
	}
	if info.PID != cmd.Process.Pid {
		return info, nil, nil
	}
	return info, done, nil
}

// Executable resolves an installed role without searching PATH or accepting a path
// from the environment, profile or IPC payload.
func Executable(role Role) (string, error) {
	if !validRole(role) {
		return "", errors.New("invalid desktop role")
	}
	if !Paired {
		return os.Executable()
	}
	target, err := roleOwner(Info{Role: role})
	return target.BinaryPath, err
}
