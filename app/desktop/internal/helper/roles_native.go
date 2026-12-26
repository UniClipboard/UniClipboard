package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"slices"
	"time"

	"github.com/uniclipboard/unic/internal/desktopkeys"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/cuenative"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	"github.com/uniclipboard/unic/app/desktop/internal/resourcereport"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/internal/benchstartup"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/servicelaunch"
)

func runTray(settings *config.Manager, background bool) (resultErr error) {
	started := time.Now()
	benchstartup.Mark(benchstartup.TrayEntered)
	launcherStartup := os.Getenv("UNIC_DESKTOP_LAUNCHER_STARTUP") == "1"
	_ = os.Unsetenv("UNIC_DESKTOP_LAUNCHER_STARTUP")
	ctx, cancel := host.RoleContext()
	defer cancel()
	r, err := newTrayRuntime(ctx, cancel, settings)
	if err != nil {
		return err
	}
	ctx, closeLog := observability.WithStartupLog(ctx, r.dir, observability.StartupTray)
	defer closeLog()
	r.ctx = ctx
	endRole := observability.StartupPhase(ctx, "tray_role_start")
	defer func() {
		select {
		case <-r.nativeReady:
		default:
			endRole(resultErr)
		}
	}()
	r.quit = resident.Quit
	r.initOverlays()
	owner, err := desktopprocess.Acquire(ctx, r.dir, desktopprocess.Helper, r.nativeCommand)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	defer r.close()
	releasePortal := prepareShortcutPortal()
	if releasePortal != nil {
		defer releasePortal()
	}
	reporter := host.StartResourceReporter(ctx, "tray", r.socket, settings, "background")
	defer reporter.Close()
	notifier := r.bindApplication()
	hooks := resident.Callbacks{
		Notification: notifier.HandleClick,
		Closing: func() {
			if ctx.Err() == nil {
				r.markCloseAllViews()
				closeCtx, done := context.WithTimeout(ctx, 3*time.Second)
				_ = r.closeViews(closeCtx, desktopprocess.Update)
				done()
			}
			r.cancel()
		},
		Reopen: func() {
			if launcherStartup && !r.launcherHandled.Load() && time.Since(started) < 45*time.Second {
				host.NativeAsync(func(ctx context.Context) error { return r.openGUIForStartup(ctx, "", nil) })
				return
			}
			host.NativeAsync(r.openGUI)
		},
	}
	hooks.Ready = func() {
		r.startNative(reporter, notifier, endRole)
		// Relaunch preserves the original tray intent.
		// When spawned by the no-role launcher, that launcher delivers the
		// startup/background command directly, so skip duplicating it here.
		if !launcherStartup {
			go func() {
				command := "startup"
				if background {
					command = "background"
				}
				_, err := r.handler(ctx, command, nil)
				if err != nil {
					host.LogFailure()
				}
			}()
		}

		go r.supervise()
		go func() { <-ctx.Done(); resident.Quit() }()
	}
	return resident.Run(hooks)
}

// initOverlays installs the coordinators before the first IPC request can arrive.
func (r *trayRuntime) initOverlays() {
	ctx, settings := r.ctx, r.settings
	r.cue = cuehelper.New(r.client(), func() cuehelper.Preferences {
		value := settings.Current().Desktop
		r.mu.Lock()
		blocked := !r.state.Ready || r.paused || r.retiring
		r.mu.Unlock()
		if blocked {
			disabled := false
			value.Cue.Enabled = &disabled
		}
		return cuehelper.Preferences{DesktopCue: value.Cue, Language: value.Language, ColorMode: value.ColorMode}
	}, &resident.Keys, cuenative.Open)
	stackSyncCh := make(chan stackhelper.Snapshot, 8)
	r.stack = stackhelper.New(stackhelper.Options{
		Registrar: &resident.Keys, RunOnMain: resident.Post,
		Client: r.client(),
		Config: func() config.DesktopStack {
			return settings.Current().Desktop.Stack
		},
		ShortcutsFn: func() stackhelper.SessionShortcuts {
			return stackhelper.SessionShortcutsFromOverrides(settings.Current().Desktop.Shortcuts)
		},
		OnStateChange: func(snap stackhelper.Snapshot) {
			r.cue.SetSuppressed("floating_stack", snap.Active)
			// Keep Cue suppressed while the main thread determines the first window size.
			if snap.ShortcutsPending && snap.DisplayModePref != config.StackDisplayCue {
				return
			}
			select {
			case stackSyncCh <- snap:
			default:
				select {
				case <-stackSyncCh:
				default:
				}
				select {
				case stackSyncCh <- snap:
				default:
				}
			}
		},
	})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case snap := <-stackSyncCh:
				syncStackOverlay(ctx, r.dir, r.socket, snap)
			}
		}
	}()
}

// The Helper already holds the profile's background lock. An older
// standalone Cue can still be visible. Retire it once, outside the event
// thread, and wait for the real role lock before admitting a native window.
func (r *trayRuntime) runCues(ctx context.Context) {
	requested := false
	err := servicelaunch.Wait(ctx, func() (bool, error) {
		held, err := desktopprocess.StandaloneCueOwnsLock(r.dir)
		if err != nil || !held {
			return !held, err
		}
		if !requested {
			call, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			var notice cuehelper.SendNotice
			if desktopprocess.Call(call, r.dir, desktopprocess.Cue, "handoff", nil, &notice) == nil {
				requested = true
				if notice.OperationID != "" && r.cue.PendingSend() == nil {
					r.cue.NotifySend(notice)
				}
			}
		}
		return false, nil
	})
	if err == nil {
		r.cue.Run(ctx)
	}
}

func (r *trayRuntime) nativeCommand(call context.Context, command string, raw json.RawMessage) (any, error) {
	switch command {
	case "cue-refresh":
		r.cue.Wake()
		return nil, nil
	case "cue-status":
		return r.cue.Status(), nil
	case "take-opening":
		var req host.PanelActivation
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, err
		}
		return r.openingKeys.Take(req.Opening, req.Target)
	case "panel-visibility":
		var in struct {
			Visible bool `json:"visible"`
		}
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		r.cue.SetSuppressed("quick_panel", in.Visible)
		return nil, nil
	case "send-cue":
		var notice cuehelper.SendNotice
		if err := json.Unmarshal(raw, &notice); err != nil || (notice.OperationID == "" && notice.RequestID == "") {
			return nil, errors.New("missing send operation id")
		}
		r.cue.NotifySend(notice)
		return nil, nil
	case "stack-start":
		var req stackhelper.StartRequest
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &req); err != nil {
				return nil, err
			}
		}
		return r.stack.Start(call, req), nil
	case "stack-toggle":
		return r.stack.ToggleEmpty(call), nil
	case "stack-status":
		return r.stack.Status(), nil
	case "stack-applying":
		var id string
		if err := json.Unmarshal(raw, &id); err != nil {
			return false, err
		}
		return r.stack.Applying(id), nil
	case "stack-prev":
		return r.stack.Prev(), nil
	case "stack-next":
		return r.stack.Next(), nil
	case "stack-skip":
		return r.stack.Skip(), nil
	case "stack-paste":
		err := r.stack.PasteCurrent(call)
		return r.stack.Status(), err
	case "stack-exit":
		return r.stack.Exit(), nil
	default:
		return r.handler(call, command, raw)
	}
}

func (r *trayRuntime) bindApplication() *notifications.Service {
	settings := r.settings
	r.checkUpdates = r.checkForUpdates
	checkDesktopUpdates = func() {
		host.NativeAsync(func(ctx context.Context) error {
			_, err := r.checkForUpdates(ctx)
			return err
		})
	}
	r.updatePrefs = func(req host.UpdatePrefsRequest) host.UpdateStatus {
		base := r.currentUpdater()
		if !base.Supported {
			return base
		}
		ctx, cancel := context.WithTimeout(r.ctx, time.Second)
		defer cancel()
		prefs, err := r.client().SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{
			AutoCheckUpdate: req.AutoCheckUpdate, AutoDownloadUpdate: req.AutoDownloadUpdate,
		})
		if err != nil {
			return desktopUpdateStatus(ctx, r.socket, base)
		}
		return withDesktopUpdateStatus(base, prefs)
	}
	showDesktop = func() { host.NativeAsync(r.openGUI) }
	openDesktopRoute = func(route string) {
		host.NativeAsync(func(ctx context.Context) error { return r.openGUIAction(ctx, route) })
	}
	showQuickPanel = func() { host.NativeAsync(r.openPanel) }
	notifier := notifications.New(notifications.Options{
		Config:     func() config.Desktop { return settings.Current().Desktop },
		OnNavigate: openDesktopRoute,
		OnError:    func(error) { host.LogFailure() },
		OnEvent: func(ev api.Event) {
			r.cue.Observe(ev)
			r.stack.Observe(ev)
			r.observePanelCopy(ev)
		},
		PlayReceiveSound: resident.PlayReceiveChime,
		Deliverer:        resident.Notifier{},
	})
	r.testNotification = notifier.SendTest
	return notifier
}

func (r *trayRuntime) startNative(reporter *resourcereport.Reporter, notifier *notifications.Service, endRole func(error)) {
	ctx, settings := r.ctx, r.settings
	resident.SetAppearance(settings.Current().Desktop.ColorMode)
	nativePlatform := quickpanel.NewNative()
	adapter := host.DaemonClipboard{Daemon: r.client()}
	var stackClipboard stackhelper.ClipboardApplier = adapter
	if host.FixtureBoard != nil {
		stackClipboard = clipboardintegration.NewPanelClipboard(r.dir, host.FixtureBoard())
	} else if runtime.GOOS == "linux" {
		stackClipboard = host.StackClipboard{DaemonClipboard: adapter, Dir: r.dir}
	}
	r.stack.SetRuntime(nativePlatform, stackClipboard)
	stopShortcuts := r.bindShortcuts(nativePlatform)
	r.bindTargetCapture(nativePlatform)
	r.bindLogin()
	var trayCtrl *trayController
	r.watchEvents = func(events context.Context) {
		notifier.Watch(events, r.client(), func(summary notifications.PendingSummary) {
			resident.OnMain(func() {
				if events.Err() != nil || trayCtrl == nil {
					return
				}
				trayCtrl.updatePending(summary)
				resident.SetBadge(summary.Count)
			})
		})
	}

	r.updateOwnerChanged = func() {
		resident.OnMain(func() {
			if ctx.Err() == nil && trayCtrl != nil {
				trayCtrl.updateUpdateCheck(true)
			}
		})
	}
	benchstartup.Mark(benchstartup.TrayReady)
	endRole(nil)
	close(r.nativeReady)
	trayCtrl = setupTray(ctx, settings.Current().Desktop)
	trayCtrl.updateUpdateCheck(r.currentUpdater().Supported)
	stopWake := watchSystemWake(ctx, r.socket)
	go r.stack.Run(ctx)
	resident.OnWillQuit(func() {
		r.stack.Stop()
		closeStackCtx, closeStackCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		syncStackOverlay(closeStackCtx, r.dir, r.socket, stackhelper.Snapshot{Active: false})
		closeStackCancel()
		r.cue.Stop()
		if stopWake != nil {
			stopWake()
		}
		stopShortcuts()
		if closer, ok := nativePlatform.(interface{ Close() }); ok {
			closer.Close()
		}
	})
	r.watchSettings(trayCtrl, reporter)
	go r.watchPanelCopies()
}

func (r *trayRuntime) bindTargetCapture(nativePlatform quickpanel.Platform) {
	ctx := r.ctx
	r.capture = func() host.PanelActivation {
		result := make(chan host.PanelActivation, 1)
		resident.OnMain(func() {
			target, err := nativePlatform.Capture()
			a := host.PanelActivation{Target: target}
			if err != nil {
				a.Error = quickpanel.FailureCode(err)
			}
			result <- a
		})
		select {
		case a := <-result:
			return a
		case <-ctx.Done():
			return host.PanelActivation{Error: "target"}
		}
	}
}

func (r *trayRuntime) bindLogin() {
	ctx, settings := r.ctx, r.settings
	applyLogin := loginApply(ctx, r.dir)
	r.login = func(retry bool) (bool, string) {
		type result struct {
			enabled bool
			message string
		}
		done := make(chan result, 1)
		apply := func() {
			enabled, err := applyLogin(settings.Current().Desktop.LaunchAtLogin, retry)
			message := ""
			if err != nil {
				message = "登录启动设置未生效。请检查系统登录项权限。"
			}
			done <- result{enabled, message}
		}
		if runtime.GOOS != "darwin" {
			apply()
		} else {
			resident.OnMain(apply)
		}
		select {
		case state := <-done:
			return state.enabled, state.message
		case <-ctx.Done():
			return false, ""
		}
	}
}

func stackBindingsChanged(previous, current map[string][]string) bool {
	for _, id := range []string{desktopkeys.StackPrev, desktopkeys.StackNext, desktopkeys.StackPaste, desktopkeys.StackExit} {
		before, had := previous[id]
		after, has := current[id]
		if had != has || !slices.Equal(before, after) {
			return true
		}
	}
	return false
}

func (r *trayRuntime) watchSettings(trayCtrl *trayController, reporter *resourcereport.Reporter) {
	ctx, settings := r.ctx, r.settings
	apply := func() {
		r.shortcut(false)
		enabled, message := r.login(false)
		r.mu.Lock()
		r.state.LoginEnabled = enabled
		r.state.LoginError = message
		r.mu.Unlock()
	}
	settings.OnChange = func(previous, current config.Config, err error) {
		if err == nil {
			if previous.Desktop.Cue.EnabledOrDefault() != current.Desktop.Cue.EnabledOrDefault() ||
				previous.Desktop.Cue.Shortcut != current.Desktop.Cue.Shortcut ||
				previous.Desktop.Language != current.Desktop.Language ||
				previous.Desktop.ColorMode != current.Desktop.ColorMode {
				r.cue.Wake()
			}
			if previous.Desktop.Stack.DisplayModeOrDefault() != current.Desktop.Stack.DisplayModeOrDefault() ||
				previous.Desktop.Stack.InterceptPasteOrDefault() != current.Desktop.Stack.InterceptPasteOrDefault() ||
				(runtime.GOOS == "darwin" && stackBindingsChanged(previous.Desktop.Shortcuts, current.Desktop.Shortcuts)) {
				r.stack.RefreshConfig()
			}
			reporter.ApplySettings(current)
			if previous.Audit.Enabled != current.Audit.Enabled {
				go notifyAuditChange(ctx, r.dir)
			}
			resident.OnMain(func() {
				resident.SetAppearance(current.Desktop.ColorMode)
				trayCtrl.updateConfig(current.Desktop)
			})
			go apply()
		}
	}
	go apply()
	go func() { _ = settings.Watch(ctx) }()
}

const (
	supervisePollInterval = 2 * time.Second
	superviseRetryMax     = 30 * time.Second
)

func (r *trayRuntime) supervise() {
	r.superviseWith(supervisePollInterval, superviseRetryMax, r.start)
}

func (r *trayRuntime) superviseWith(poll, maxBackoff time.Duration, startFn func(context.Context, host.StartMode) error) {
	if poll <= 0 {
		poll = supervisePollInterval
	}
	if maxBackoff < poll {
		maxBackoff = poll
	}
	retryDelay := poll
	timer := time.NewTimer(poll)
	defer timer.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-timer.C:
			if r.superviseStep(startFn) {
				timer.Reset(retryDelay)
				retryDelay = min(retryDelay*2, maxBackoff)
			} else {
				retryDelay = poll
				timer.Reset(poll)
			}
		}
	}
}

func (r *trayRuntime) superviseStep(startFn func(context.Context, host.StartMode) error) (startFailed bool) {
	r.runtimeMu.Lock()
	service := r.service
	active := r.adapterCancel != nil
	wanted := r.wanted
	r.runtimeMu.Unlock()
	if !wanted {
		return false
	}
	if !active {
		ctx, cancel := context.WithTimeout(r.ctx, 35*time.Second)
		err := startFn(ctx, host.StartNormally)
		cancel()
		return err != nil
	}
	if !r.serviceFailed(service) {
		return false
	}
	_ = r.pause(false)
	ctx, cancel := context.WithTimeout(r.ctx, 35*time.Second)
	err := startFn(ctx, host.StartNormally)
	cancel()
	return err != nil
}

func (r *trayRuntime) serviceFailed(service *lifecycle.Process) bool {
	if service != nil {
		select {
		case <-service.Done():
			return true
		default:
			return false
		}
	}
	ctx, cancel := context.WithTimeout(r.ctx, time.Second)
	_, err := r.client().Service(ctx)
	cancel()
	return err != nil
}

func syncStackOverlay(ctx context.Context, dir, socket string, snap stackhelper.Snapshot) {
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if !snap.Active {
		_ = desktopprocess.Call(callCtx, dir, desktopprocess.Stack, "close", snap, nil)
		return
	}
	err := desktopprocess.Call(callCtx, dir, desktopprocess.Stack, "sync", snap, nil)
	if errors.Is(err, desktopprocess.ErrStaleBuild) {
		if retired, retireErr := desktopprocess.RetireStale(callCtx, dir, desktopprocess.Stack); retireErr == nil && retired {
			err = desktopprocess.ErrUnavailable
		}
	}
	if errors.Is(err, desktopprocess.ErrUnavailable) {
		if _, launchErr := desktopprocess.Launch(callCtx, dir, socket, desktopprocess.Stack); launchErr != nil {
			return
		}
		_ = desktopprocess.Call(callCtx, dir, desktopprocess.Stack, "sync", snap, nil)
	}
}
