// Package lifecycle owns profile-scoped desktop service startup and shutdown.
// It contains no graphical dependencies so real-process acceptance needs no display.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/trayapi"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/serviceautostart"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
	"github.com/uniclipboard/unic/internal/startuptrace"
)

const maxDaemonLogBytes int64 = 2 << 20

type startupStatusKey struct{}

// WithStartupStatus lets a caller report categorical lifecycle records to its
// startup log. Timed phases use the separate startuptrace context observer.
func WithStartupStatus(ctx context.Context, record func(context.Context, string, string, string)) context.Context {
	return context.WithValue(ctx, startupStatusKey{}, record)
}

func startupStatus(ctx context.Context, phase, result, code string) {
	record, _ := ctx.Value(startupStatusKey{}).(func(context.Context, string, string, string))
	if record != nil {
		record(ctx, phase, result, code)
	}
}

func openDaemonLog(dir string) (*os.File, error) {
	path := filepath.Join(dir, "desktop-daemon.log")
	if info, err := os.Stat(path); err == nil && info.Size() >= maxDaemonLogBytes {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
}

// Process is a service started and owned by a desktop tray session.
// Closing its parent pipe also works if the desktop crashes or is force-killed.
type Process struct {
	cmd   *exec.Cmd
	owner *os.File
	done  chan struct{}
	err   error // published by closing done

	mu               sync.Mutex
	instance         servicelifecycle.Instance
	socket           string
	releaseAttempted bool
	detached         bool
}

// Sibling resolves the daemon from the same installation as the desktop.
func Sibling() (string, error) { return servicelaunch.Sibling() }

// AcquireService borrows a standalone service or starts a tray-owned service.
// A nil process means that the service remains independently owned. The caller
// must never stop that generation when the tray or a UI process exits.
// Admission runs while the profile transition lock is held. The optional
// acquired callback reports whether the ready generation was already running.
func AcquireService(ctx context.Context, dir, socket, executable string, admit func(string) error, acquired func(reused bool)) (_ *Process, resultErr error) {
	if err := servicelaunch.CheckExecutable(executable); err != nil {
		return nil, err
	}
	startupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	lock := startuptrace.Phase(startupCtx, "transition_lock")
	unlock, err := servicelaunch.LockContext(startupCtx, dir)
	lock(err)
	if err != nil {
		return nil, err
	}
	defer unlock()
	if admit != nil {
		admission := startuptrace.Phase(startupCtx, "profile_admission")
		err := admit(dir)
		admission(err)
		if err != nil {
			return nil, err
		}
	}
	c := trayapi.NewClient(socket)
	var endRetirement func(error)
	tracedSpawn := false
	defer func() {
		if endRetirement != nil {
			endRetirement(resultErr)
		}
	}()
	for {
		firstAttempt := endRetirement == nil
		var endProbe func(error)
		if firstAttempt {
			endProbe = startuptrace.Phase(startupCtx, "existing_service")
		}
		probe, stopProbe := context.WithTimeout(startupCtx, time.Second)
		existing, err := c.Service(probe)
		stopProbe()
		if endProbe != nil {
			if errors.Is(err, trayapi.ErrNoDaemon) {
				endProbe(nil)
			} else {
				endProbe(err)
			}
		}
		waitCode := "retiring"
		if err == nil {
			if existing.Directory != dir {
				startupStatus(startupCtx, "existing_service", "rejected", "profile_mismatch")
				return nil, errors.New("socket belongs to a different state directory")
			}
			switch existing.Mode {
			case servicelifecycle.ModeStandalone:
				if !existing.Retiring {
					startupStatus(startupCtx, "existing_service", "reused", "standalone")
					if acquired != nil {
						acquired(true)
					}
					return nil, nil
				}
			case servicelifecycle.ModeDesktop:
				if !existing.Retiring {
					startupStatus(startupCtx, "existing_service", "rejected", "desktop_owned")
					return nil, errors.New("a desktop already owns this service; retry after it exits")
				}
			case servicelifecycle.ModeCLITemporary:
				startupStatus(startupCtx, "existing_service", "rejected", "cli_temporary")
				return nil, errors.New("a unic command is using a temporary service; retry after it finishes")
			default:
				startupStatus(startupCtx, "existing_service", "rejected", "unknown_mode")
				return nil, errors.New("unrecognized service ownership mode")
			}
		} else if !errors.Is(err, trayapi.ErrNoDaemon) {
			return nil, fmt.Errorf("inspect existing unicd: %w", err)
		} else {
			// When the CLI login entry is enabled, Desktop can be the first
			// launcher. Start a standalone service so that a later login
			// entry can share it and Desktop Quit leaves it running.
			var endLoginCheck func(error)
			if !tracedSpawn {
				endLoginCheck = startuptrace.Phase(startupCtx, "cli_login_check")
			}
			enabled, loginErr := cliLoginEnabled(startupCtx, dir, socket)
			if endLoginCheck != nil {
				endLoginCheck(loginErr)
			}
			process, startErr := startProcess(startupCtx, dir, socket, executable, !enabled, !tracedSpawn)
			tracedSpawn = true
			var exit *exec.ExitError
			if !errors.As(startErr, &exit) || exit.ExitCode() != servicelifecycle.ExitDirectoryInUse {
				if startErr == nil && acquired != nil {
					acquired(false)
				}
				return process, startErr
			}
			waitCode = "directory_in_use"
		}
		if firstAttempt {
			endRetirement = startuptrace.Phase(startupCtx, "service_retirement")
			startupStatus(startupCtx, "service_retirement", "waiting", waitCode)
		}
		// A retiring generation may have closed its listener before Engine
		// releases the profile. Never remove its socket or send it a stop request.
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-startupCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("wait for service retirement: %w", startupCtx.Err())
		case <-timer.C:
		}
	}
}

func cliLoginEnabled(ctx context.Context, dir, socket string) (bool, error) {
	if socket != filepath.Join(dir, "unic.sock") {
		return false, nil
	}
	check, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	registration, err := serviceautostart.Inspect(check, dir)
	return err == nil && registration.Enabled, err
}

// Start serializes launcher transitions for one state directory.
// Normal mode replaces an existing service. Lightweight mode reuses a standalone service.
// A nil process means that only the standalone service remains.
func Start(ctx context.Context, dir, socket, executable string, normal bool) (*Process, error) {
	if err := servicelaunch.CheckExecutable(executable); err != nil {
		return nil, err
	}
	unlock, err := servicelaunch.Lock(dir)
	if err != nil {
		return nil, err
	}
	defer unlock()
	c := trayapi.NewClient(socket)
	probe, cancel := context.WithTimeout(ctx, time.Second)
	existing, err := c.Service(probe)
	cancel()
	if err == nil {
		if existing.Directory != dir {
			return nil, errors.New("socket belongs to a different state directory")
		}
		if !normal {
			switch existing.Mode {
			case servicelifecycle.ModeDesktop:
				return nil, errors.New("quit the normal desktop before starting lightweight mode")
			case servicelifecycle.ModeCLITemporary:
				return nil, errors.New("a unic command is using a temporary service; retry after it finishes")
			}
			return nil, nil
		}
		stopCtx, stopCancel := context.WithTimeout(ctx, 15*time.Second)
		defer stopCancel()
		if err := c.StopService(stopCtx, existing.ID); err != nil {
			return nil, err
		}
		// The daemon removes its socket after releasing the Engine lock.
		if err := servicelaunch.Wait(stopCtx, func() (bool, error) {
			_, err := os.Stat(socket)
			return errors.Is(err, os.ErrNotExist), nil
		}); err != nil {
			return nil, fmt.Errorf("wait for previous unicd shutdown: %w", err)
		}
	} else if !errors.Is(err, trayapi.ErrNoDaemon) {
		// An unrecognized listener is never killed or unlinked by the launcher.
		return nil, fmt.Errorf("inspect existing unicd: %w", err)
	}

	// A previous owner may have died after its socket closed but before Engine unlocked.
	startupCtx, startupCancel := context.WithTimeout(ctx, 30*time.Second)
	defer startupCancel()
	for {
		process, err := startProcess(startupCtx, dir, socket, executable, normal, false)
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != servicelifecycle.ExitDirectoryInUse {
			return process, err
		}
		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-startupCtx.Done():
			timer.Stop()
			return nil, fmt.Errorf("wait for state directory: %w", startupCtx.Err())
		case <-timer.C:
		}
	}
}

func startProcess(ctx context.Context, dir, socket, executable string, normal, traceStartup bool) (_ *Process, resultErr error) {
	c := trayapi.NewClient(socket)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var endSpawn func(error)
	if traceStartup {
		endSpawn = startuptrace.Phase(ctx, "service_spawn")
		defer func() {
			if endSpawn != nil {
				endSpawn(resultErr)
			}
		}()
	}
	cmd := exec.Command(executable)
	configureProcess(cmd)
	// Preserve the selected profile and socket instead of inheriting ambiguous defaults.
	cmd.Env = append(os.Environ(), "UNIC_HOME="+dir, "UNIC_SOCK="+socket)
	if traceStartup {
		cmd.Env = append(cmd.Env, "UNIC_DESKTOP_STARTUP_LOG=1")
	} else {
		cmd.Env = append(cmd.Env, "UNIC_DESKTOP_STARTUP_LOG=0")
	}
	log, err := openDaemonLog(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = log.Close() }()
	mode := servicelifecycle.ModeStandalone
	if normal {
		mode = servicelifecycle.ModeDesktop
	}
	_, _ = fmt.Fprintf(log, "%s [desktop] starting unicd mode=%s v=%s\n", time.Now().UTC().Format(time.RFC3339), mode, releaseinfo.Version)
	cmd.Stdout, cmd.Stderr = log, log
	p := &Process{cmd: cmd, done: make(chan struct{}), socket: socket}
	var read *os.File
	if normal {
		read, p.owner, err = os.Pipe()
		if err != nil {
			return nil, err
		}
		defer func() { _ = read.Close() }()
		cmd.Args = append(cmd.Args, "--desktop-owned")
		cmd.Stdin = read
	}
	err = cmd.Start()
	if endSpawn != nil {
		endSpawn(err)
		endSpawn = nil
	}
	if err != nil {
		if p.owner != nil {
			_ = p.owner.Close()
		}
		return nil, err
	}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	readyCtx, readyCancel := context.WithTimeout(ctx, 30*time.Second)
	defer readyCancel()
	var endReady func(error)
	if traceStartup {
		endReady = startuptrace.Phase(readyCtx, "service_ready")
	}
	reportedMismatch := false
	err = servicelaunch.Wait(readyCtx, func() (bool, error) {
		select {
		case <-p.done:
			if p.err != nil {
				return false, fmt.Errorf("unicd exited before readiness: %w; see desktop-daemon.log", p.err)
			}
			return false, errors.New("unicd exited before readiness; see desktop-daemon.log")
		default:
		}
		probeCtx, probeCancel := context.WithTimeout(readyCtx, time.Second)
		defer probeCancel()
		instance, err := c.Service(probeCtx)
		ready := err == nil && instance.PID == cmd.Process.Pid && instance.Directory == dir && instance.Mode == mode
		if ready {
			p.instance = instance
		} else if err == nil && traceStartup && !reportedMismatch {
			reportedMismatch = true
			startupStatus(readyCtx, "service_ready", "waiting", "identity_mismatch")
		}
		return ready, nil
	})
	if endReady != nil {
		endReady(err)
	}
	if err != nil {
		_ = p.Stop()
		return nil, err
	}
	if !normal {
		return nil, nil
	}
	return p, nil
}

// Done closes when the child terminates, including after an ownership release.
func (p *Process) Done() <-chan struct{} { return p.done }

// StopOnExit serializes Desktop exit with CLI login registration and startup.
// It preserves the owned generation if CLI login startup is enabled.
func (p *Process) StopOnExit(ctx context.Context) error {
	unlock, err := servicelaunch.LockContext(ctx, p.instance.Directory)
	if err != nil {
		return err
	}
	defer unlock()
	enabled, err := cliLoginEnabled(ctx, p.instance.Directory, p.socket)
	if enabled || (err != nil && serviceautostart.Reused(p.instance.Directory, p.instance.ID)) {
		return p.Detach(ctx)
	}
	return p.Stop()
}

// Detach releases this exact owned generation without restarting Engine. The
// exclusive pipe carries one fixed marker and EOF. Repeated calls only query
// the original generation. An uncertain release never authorizes Stop or kill.
func (p *Process) Detach(ctx context.Context) error {
	if p == nil {
		return nil // borrowed standalone services have no ownership to release
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.detached {
		return nil
	}
	var writeErr error
	if !p.releaseAttempted {
		if err := ctx.Err(); err != nil {
			return err
		}
		if p.owner == nil {
			return errors.New("service has no exclusive desktop owner pipe")
		}
		p.releaseAttempted = true
		_, writeErr = p.owner.Write([]byte(servicelifecycle.OwnerReleaseMarker))
		writeErr = errors.Join(writeErr, p.owner.Close())
		p.owner = nil
	}
	queryCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	err := servicelaunch.Wait(queryCtx, func() (bool, error) {
		select {
		case <-p.done:
			return false, errors.New("owned service exited before release confirmation")
		default:
		}
		probe, stopProbe := context.WithTimeout(queryCtx, time.Second)
		defer stopProbe()
		current, err := trayapi.NewClient(p.socket).Service(probe)
		if err != nil {
			return false, nil // an uncertain result permits only another query
		}
		if current.ID != p.instance.ID || current.PID != p.instance.PID || current.Directory != p.instance.Directory {
			return false, errors.New("service generation changed during ownership release")
		}
		if current.Retiring {
			return false, errors.New("owned service is retiring")
		}
		if current.Mode == servicelifecycle.ModeStandalone {
			p.detached = true
			return true, nil
		}
		if current.Mode != servicelifecycle.ModeDesktop {
			return false, errors.New("service ownership mode changed during release")
		}
		return false, nil
	})
	if err == nil {
		return nil // the exact generation's authoritative receipt resolves an uncertain write
	}
	return errors.Join(writeErr, err)
}

// Stop closes the owner pipe, waits for graceful shutdown, then bounds forced cleanup.
func (p *Process) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.detached {
		return nil
	}
	if p.releaseAttempted {
		return errors.New("service ownership release is unconfirmed; query the original generation")
	}
	if p.owner != nil {
		_ = p.owner.Close()
	} else {
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
		return p.err
	case <-time.After(12 * time.Second):
		_ = p.cmd.Process.Kill()
	}
	select {
	case <-p.done:
		return errors.New("unicd required forced shutdown")
	case <-time.After(5 * time.Second):
		return errors.New("unicd did not terminate")
	}
}
