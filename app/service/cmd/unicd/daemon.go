package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/uniclipboard/unic/app/service/internal/host"
	"github.com/uniclipboard/unic/app/service/internal/server"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/climigration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/releaseinfo"
	"github.com/uniclipboard/unic/internal/serviceautostart"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	"github.com/uniclipboard/unic/internal/servicelifecycle"
)

// Production service entry. No graphical runtime is loaded.
func runDaemon(mode servicelifecycle.Mode, login bool) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if !login {
		return serveDaemon(ctx, mode, cancel, func() {})
	}
	dir, err := paths.CanonicalDir()
	if err != nil {
		return err
	}
	sock, err := paths.ResolveSocket()
	if err != nil {
		return err
	}
	startup, stopStartup := context.WithTimeout(ctx, 30*time.Second)
	defer stopStartup()
	for {
		unlock, err := acquireLoginService(startup, dir, sock)
		if err != nil || unlock == nil {
			return err
		}
		err = serveDaemon(ctx, mode, cancel, func() {
			unlock()
			unlock = nil
			stopStartup()
		})
		if unlock == nil {
			return err
		}
		unlock()
		var engineError *engine.Error
		if !errors.As(err, &engineError) || engineError.Code != engineapi.CodeInUse {
			return err
		}
		// A previous generation may have closed its listener while Engine
		// still holds the directory lock. Keep its shutdown undisturbed.
		select {
		case <-startup.Done():
			return fmt.Errorf("wait for the unicd state directory: %w", startup.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// acquireLoginService holds the shared profile transition until this daemon
// starts listening. An existing persistent instance already satisfies login.
func acquireLoginService(startup context.Context, dir, sock string) (func(), error) {
	if err := climigration.Required(dir); err != nil {
		return nil, err
	}
	unlock, err := servicelaunch.LockContext(startup, dir)
	if err != nil {
		return nil, err
	}
	client := api.NewClient(sock)
	var exists bool
	err = servicelaunch.Wait(startup, func() (bool, error) {
		probe, done := context.WithTimeout(startup, time.Second)
		instance, err := client.Service(probe)
		done()
		if errors.Is(err, api.ErrNoDaemon) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		if instance.Directory != dir {
			return false, errors.New("local service belongs to a different profile")
		}
		switch instance.Mode {
		case servicelifecycle.ModeStandalone:
			exists = !instance.Retiring
			return exists, nil
		case servicelifecycle.ModeDesktop:
			if instance.Retiring {
				return false, nil
			}
			if err := serviceautostart.RecordReuse(dir, instance.ID); err != nil {
				return false, errors.New("cannot record reuse of the desktop-owned service")
			}
			exists = true
			return true, nil
		case servicelifecycle.ModeCLITemporary:
			return false, nil
		default:
			return false, errors.New("unrecognized local service mode")
		}
	})
	if err != nil || exists {
		unlock()
		if err != nil {
			return nil, fmt.Errorf("inspect unicd for login startup: %w", err)
		}
		return nil, nil
	}
	return unlock, nil
}

func serveDaemon(ctx context.Context, mode servicelifecycle.Mode, cancel context.CancelFunc, ready func()) (resultErr error) {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	if mode != servicelifecycle.ModeCLITemporary {
		if closeCrash, cerr := observability.InstallCrashOutput(dir, "unicd"); cerr == nil {
			defer closeCrash()
		}
	}
	// The Desktop launcher traces the first daemon process of an acquisition.
	// Lock retries leave their outcome to the tray's retirement phase.
	if os.Getenv("UNIC_DESKTOP_STARTUP_LOG") == "1" {
		var closeLog func()
		ctx, closeLog = observability.WithStartupLog(ctx, dir, observability.StartupDaemon)
		defer closeLog()
	}
	endConfig := observability.StartupPhase(ctx, "daemon_config")
	defer func() {
		if endConfig != nil {
			endConfig(resultErr)
		}
	}()
	sock, err := paths.Socket()
	if err != nil {
		return err
	}
	cfgPath, err := paths.Config()
	if err != nil {
		return err
	}
	configLog := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	settings, err := config.Open(cfgPath, func(format string, args ...any) {
		configLog.Warn(fmt.Sprintf(format, args...))
	})
	if err != nil {
		return err
	}
	luaDir, err := paths.LuaDir()
	if err != nil {
		return err
	}
	var generation [16]byte
	if _, err := rand.Read(generation[:]); err != nil {
		return err
	}
	var desktopVersion string
	if mode == servicelifecycle.ModeDesktop {
		desktopVersion = os.Getenv("UNIC_DESKTOP_VERSION")
	}
	lifecycle := servicelifecycle.New(servicelifecycle.Instance{
		ServiceVersion: releaseinfo.Version, DesktopVersion: desktopVersion,
		ID: hex.EncodeToString(generation[:]), PID: os.Getpid(), Directory: dir, Mode: mode,
	}, cancel)
	var started chan *host.Node
	switch mode {
	case servicelifecycle.ModeDesktop:
		// A valid release can arrive during assembly. Borrow the fully started
		// generation before changing membership. Invalid EOF still cancels at once.
		started = make(chan *host.Node, 1)
		go lifecycle.WatchOwner(desktopOwner, func() (func(), error) {
			select {
			case n := <-started:
				return n.PrepareStandalone(ctx)
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		})
	case servicelifecycle.ModeCLITemporary:
		go lifecycle.WatchInitialOwner(os.Stdin)
	}
	options := host.Options{Dir: dir, Settings: settings, LuaDir: luaDir, Observability: observability.ReleaseOptions(settings.Current().Telemetry.Endpoint), ServiceInfo: lifecycle.Info}
	if err := configureDaemon(&options); err != nil {
		return err
	}
	endConfig(nil)
	endConfig = nil
	endOpen := observability.StartupPhase(ctx, "host_open")
	n, err := host.Open(ctx, options)
	endOpen(err)
	if err != nil {
		return err
	}
	var ln net.Listener
	defer func() {
		if ln != nil {
			_ = ln.Close()
		}
		closeCtx, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		_ = n.Close(closeCtx)
		if ln != nil {
			_ = os.Remove(sock)
		}
	}()
	settings.OnChange = func(_, _ config.Config, err error) { n.ConfigChanged(err) }
	endEngine := observability.StartupPhase(ctx, "engine_start")
	err = n.Start(ctx)
	endEngine(err)
	if err != nil {
		return err
	}
	if started != nil {
		started <- n
	}
	endSocket := observability.StartupPhase(ctx, "socket_listen")
	ln, err = server.Listen(sock)
	endSocket(err)
	if err != nil {
		return err
	}
	// Remove the socket only after Engine releases its state-directory lock.
	if unixListener, ok := ln.(*net.UnixListener); ok {
		unixListener.SetUnlinkOnClose(false)
	}
	if err := n.ConfigureExternal(settings.Current().ExternalAPI); err != nil {
		settings.ApplyFailed(err)
	}
	go func() { _ = settings.Watch(ctx) }()
	endHTTP := observability.StartupPhase(ctx, "http_ready")
	mux := http.NewServeMux()
	lifecycle.Register(mux)
	mux.Handle("/", server.Handler(n, settings))
	mux.HandleFunc("GET /v1/external-api/token", showExternalAPIToken(n))
	mux.HandleFunc("POST /v1/external-api/token", ensureExternalAPIToken(n))
	mux.HandleFunc("POST /v1/external-api/token/rotate", rotateExternalAPIToken(n))
	waitClipboard := registerDesktopClipboard(ctx, mux, sock, lifecycle, n)
	registerDesktopNotifications(ctx, mux, n, settings, lifecycle)
	registerDesktopUpdate(ctx, mux, settings, lifecycle, dir, sock)
	defer func() {
		cancel()
		waitClipboard()
	}()
	daemonTestRoutes(ctx, mux, n, sock)
	server := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second}
	go func() { <-ctx.Done(); retireHold(); _ = server.Close() }()
	ready()
	if mode != servicelifecycle.ModeCLITemporary {
		var logger *slog.Logger
		if diag := n.Diagnostics(); diag != nil {
			logger = diag.Logger()
		}
		startHangWatchdog(ctx, dir, sock, logger)
	}
	endHTTP(nil)
	err = server.Serve(ln)
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}
