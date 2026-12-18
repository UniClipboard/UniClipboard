package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/board"
	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/waylandbinds"
	"github.com/uniclipboard/unic/internal/benchstartup"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

const desktopProductName = "Unic"

// Packaging sets this to the product display name. The default preserves the
// development login registration and stays distinct from packaged applications.
var desktopAppName = "UniClipboard Development"
var newDesktopBoard = func() clipboardintegration.Board { return board.MyGo{} }

var desktopLaunchBackground bool
var launcherLogin func(context.Context) func(bool, bool) (bool, error)

func configureNativeRole(dir string, colorMode string) {
	mygo.App.SetName(desktopAppName)
	mygo.App.SetVersion(releaseinfo.Version + "-build." + releaseinfo.BuildNumber)
	mygo.App.SetPath(mygo.PathUserData, dir)
	mygo.Theme.SetSource(mygo.ThemeSource(colorMode))
	if runtime.GOOS == "darwin" {
		mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	}
}
func nativeAsync(work func(context.Context) error) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
		defer cancel()
		if work(ctx) != nil {
			logHostFailure()
		}
	}()
}

func runTray(settings *config.Manager) (resultErr error) {
	started := time.Now()
	benchstartup.Mark(benchstartup.TrayEntered)
	launcherStartup := os.Getenv("UNIC_DESKTOP_LAUNCHER_STARTUP") == "1"
	_ = os.Unsetenv("UNIC_DESKTOP_LAUNCHER_STARTUP")
	ctx, cancel := roleContext()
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
	r.quit = mygo.App.Quit
	serviceClient := r.client()
	cueCoord := cuehelper.New(r.dir, r.socket, serviceClient, func() config.DesktopCue {
		value := settings.Current().Desktop.Cue
		r.mu.Lock()
		blocked := r.paused || r.retiring
		r.mu.Unlock()
		if blocked {
			disabled := false
			value.Enabled = &disabled
		}
		return value
	})
	stackSyncCh := make(chan stackhelper.Snapshot, 8)
	stackCoord := stackhelper.New(stackhelper.Options{
		Client: serviceClient,
		Config: func() config.DesktopStack {
			return settings.Current().Desktop.Stack
		},
		ShortcutsFn: func() stackhelper.SessionShortcuts {
			return stackhelper.SessionShortcutsFromOverrides(settings.Current().Desktop.Shortcuts)
		},
		OnStateChange: func(snap stackhelper.Snapshot) {
			cueCoord.SetSuppressed("floating_stack", snap.Active)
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
	owner, err := desktopprocess.Acquire(ctx, r.dir, desktopprocess.Helper, func(call context.Context, command string, raw json.RawMessage) (any, error) {
		switch command {
		case "cue-visible", "cue-hidden":
			var in cuehelper.Visibility
			if err := json.Unmarshal(raw, &in); err != nil || in.CueID == "" {
				return nil, errors.New("missing cue_id")
			}
			if command == "cue-hidden" {
				cueCoord.Hidden(in.CueID)
			} else {
				cueCoord.Wake()
			}
			return nil, nil
		case "panel-visibility":
			var in struct {
				Visible bool `json:"visible"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				return nil, err
			}
			cueCoord.SetSuppressed("quick_panel", in.Visible)
			return nil, nil
		case "stack-start":
			var req stackhelper.StartRequest
			if len(raw) > 0 {
				if err := json.Unmarshal(raw, &req); err != nil {
					return nil, err
				}
			}
			return stackCoord.Start(call, req), nil
		case "stack-toggle":
			return stackCoord.ToggleEmpty(call), nil
		case "stack-status":
			return stackCoord.Status(), nil
		case "stack-prev":
			return stackCoord.Prev(), nil
		case "stack-next":
			return stackCoord.Next(), nil
		case "stack-skip":
			return stackCoord.Skip(), nil
		case "stack-paste":
			err := stackCoord.PasteCurrent(call)
			return stackCoord.Status(), err
		case "stack-exit":
			return stackCoord.Exit(), nil
		default:
			return r.handler(call, command, raw)
		}
	})
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	defer r.close()
	portalAvailable, releasePortal := prepareShortcutPortal()
	if releasePortal != nil {
		defer releasePortal()
	}
	reporter := startRoleResourceReporter(ctx, "tray", r.socket, settings, "background")
	defer reporter.Close()
	configureNativeRole(r.dir, settings.Current().Desktop.ColorMode)
	r.checkUpdates = r.checkForUpdates
	checkDesktopUpdates = func() {
		nativeAsync(func(ctx context.Context) error {
			_, err := r.checkForUpdates(ctx)
			return err
		})
	}
	r.updatePrefs = func(req updatePrefsRequest) updateStatus {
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
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if ctx.Err() == nil {
			r.markCloseAllViews()
			closeCtx, done := context.WithTimeout(ctx, 3*time.Second)
			_ = r.closeViews(closeCtx, desktopprocess.Update)
			done()
		}
		cancel()
	})
	mygo.App.OnQuit(func() { r.close(); _ = owner.Close() })
	showDesktop = func() { nativeAsync(r.openGUI) }
	openDesktopRoute = func(route string) {
		nativeAsync(func(ctx context.Context) error { return r.openGUIAction(ctx, route) })
	}
	showQuickPanel = func() { nativeAsync(r.openPanel) }
	toggleQuickPanel := func() { nativeAsync(r.togglePanel) }
	notifier := notifications.New(notifications.Options{
		Config:     func() config.Desktop { return settings.Current().Desktop },
		OnNavigate: openDesktopRoute,
		OnError:    func(error) { logHostFailure() },
		OnEvent: func(ev api.Event) {
			cueCoord.Observe(ev)
			stackCoord.Observe(ev)
			r.observePanelCopy(ev)
		},
		PlayReceiveSound: notifications.PlayReceiveChime,
	})
	r.testNotification = notifier.SendTest
	mygo.App.OnNotificationClick(notifier.HandleClick)
	if runtime.GOOS == "darwin" {
		mygo.App.OnActivate(func(bool) {
			// Launch Services can reopen the new tray while its launcher is
			// still sending the foreground or background request.
			if launcherStartup && !r.launcherHandled.Load() && time.Since(started) < 45*time.Second {
				nativeAsync(func(ctx context.Context) error { return r.openGUIForStartup(ctx, "", nil) })
				return
			}
			nativeAsync(r.openGUI)
		})
	}
	mygo.App.WhenReady(func() {
		nativePlatform := quickpanel.NewNative()
		var stackClipboard stackhelper.ClipboardApplier
		if useDaemonClipboard {
			adapter := daemonClipboard{daemon: serviceClient}
			if runtime.GOOS == "linux" {
				adapter.fallback = clipboardintegration.NewPanelClipboard(r.dir, newDesktopBoard())
			}
			stackClipboard = adapter
		} else {
			stackClipboard = clipboardintegration.NewPanelClipboard(r.dir, newDesktopBoard())
		}
		stackCoord.SetRuntime(nativePlatform, stackClipboard)
		wayland := waylandDisplay()
		portal := wayland || (portalAvailable && os.Getenv("WAYLAND_DISPLAY") != "")
		if portal {
			// Under the Wayland GlobalShortcuts portal, dynamic register/unregister
			// cycles recreate the portal session and reopen desktop confirmation
			// dialogs. Keep Cue pointer/command triggers and fall Floating Stack
			// back to its clickable control bar instead.
			cueCoord.SetGlobalShortcutsDisabled(true)
			stackCoord.SetRegistrar(disabledShortcutRegistrar{})
		}
		shortcuts := globalShortcuts{
			ctx:                ctx,
			portal:             portal,
			preferredLanguages: mygo.App.PreferredLanguages,
		}
		var listeningModifier string
		var winVRuntimeReady bool
		var stopModifier context.CancelFunc
		shortcutHandlers := map[string]func(){
			desktopkeys.TogglePanel: toggleQuickPanel,
			desktopkeys.ShowMain:    showDesktop,
			desktopkeys.ShowFavorites: func() {
				nativeAsync(func(ctx context.Context) error { return r.openPanelFiltered(ctx, true) })
			},
			desktopkeys.ToggleStack: func() {
				go func() { _ = stackCoord.ToggleEmpty(ctx) }()
			},
		}
		r.capture = func() panelActivation {
			result := make(chan panelActivation, 1)
			mygo.RunOnMain(func() {
				target, err := nativePlatform.Capture()
				a := panelActivation{Target: target}
				if err != nil {
					a.Error = quickpanel.FailureCode(err)
				}
				result <- a
			})
			select {
			case a := <-result:
				return a
			case <-ctx.Done():
				return panelActivation{Error: "target"}
			}
		}
		applyLogin := desktopLoginRegistration(r.dir).Apply
		useLauncher := launcherLogin != nil && os.Getenv("UNIC_DESKTOP_PROFILE_KIND") == "default"
		if useLauncher {
			applyLogin = launcherLogin(ctx)
		}
		r.shortcut = func(retry bool) shortcutStatus {
			done := make(chan shortcutStatus, 1)
			mygo.RunOnMain(func() {
				desktop := settings.Current().Desktop
				requested := desktop.QuickPanelShortcutForPlatform()
				if values, ok := desktop.Shortcuts[desktopkeys.TogglePanel]; ok {
					requested = strings.Join(values, " / ")
				}
				r.mu.Lock()
				paused := r.paused
				runtimeReady := r.state.Ready
				r.mu.Unlock()
				message := ""
				modifier := desktop.QuickPanelDoubleTap
				if paused {
					modifier = ""
				}
				if modifier != listeningModifier || (retry && modifier != "") {
					if stopModifier != nil {
						stopModifier()
						stopModifier = nil
					}
					listeningModifier = ""
					if modifier != "" {
						listenerContext, cancelListener := context.WithCancel(ctx)
						doubleTapQuickPanel := func() {
							nativeAsync(func(ctx context.Context) error {
								return r.openPanelActionTrigger(ctx, panelActionToggle, "double_tap")
							})
						}
						if quickpanel.WatchModifier(listenerContext, nativePlatform, modifier, doubleTapQuickPanel) {
							stopModifier, listeningModifier = cancelListener, modifier
						} else {
							cancelListener()
						}
					}
				}
				if modifier != listeningModifier {
					message = "无法启用双击修饰键。请检查系统权限或会话类型后重试。"
				}
				shortcuts.onBound = nil
				if retry {
					shortcuts.retryUnbound()
				}
				hadWinV := shortcuts.keys["super+v"] != nil
				res := shortcuts.apply(desktop, paused, shortcutHandlers)
				if !paused {
					if runtime.GOOS == "windows" && hadWinV && shortcuts.keys["super+v"] != nil &&
						(retry || (runtimeReady && !winVRuntimeReady)) {
						phase := "win_v_refresh_startup"
						if retry {
							phase = "win_v_refresh_retry"
						}
						finish := observability.StartupPhase(ctx, phase)
						err := quickpanel.RefreshWinV()
						finish(err)
						if err != nil {
							message = "无法重新注册 Win+V。请重试。"
							res.Conflicts = appendWinVConflict(res.Conflicts, desktop)
						}
					}
					winVRuntimeReady = winVRuntimeReady || runtimeReady
				}
				if !paused && waylandbinds.IsWaylandSession(runtime.GOOS, wayland, os.Getenv) {
					if comp := waylandbinds.DetectCompositor(os.Getenv); waylandbinds.SupportsInclude(comp) {
						snapshot := desktop
						go func() {
							if launcher, err := desktopprocess.Executable(desktopprocess.QuickPanel); err == nil {
								spec := waylandbinds.DefaultCommandSpec()
								spec.Executable = launcher
								_, _, _ = waylandbinds.SyncForDesktop(snapshot, comp, spec, waylandbinds.DefaultConfigDir())
							}
						}()
					}
				}
				publish := func(result globalShortcutsResult) shortcutStatus {
					state := shortcutStatus{Requested: requested, Effective: result.EffectiveQuickPanel, Error: message, Conflicts: result.Conflicts}
					if state.Error == "" && len(state.Conflicts) > 0 {
						if portal {
							state.Error = "部分全局快捷键未获桌面系统绑定。请检查系统快捷键设置。"
						} else {
							state.Error = "部分全局快捷键注册冲突。请在快捷键设置中查看并调整。"
						}
					}
					r.mu.Lock()
					r.state.Shortcut = state
					r.mu.Unlock()
					return state
				}
				if portal {
					shortcuts.onBound = func(result globalShortcutsResult) { publish(result) }
				}
				done <- publish(res)
			})
			select {
			case state := <-done:
				return state
			case <-ctx.Done():
				return shortcutStatus{}
			}
		}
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
			if useLauncher {
				apply()
			} else {
				mygo.RunOnMain(apply)
			}
			select {
			case state := <-done:
				return state.enabled, state.message
			case <-ctx.Done():
				return false, ""
			}
		}
		var trayCtrl *trayController
		r.watchEvents = func(events context.Context) {
			notifier.Watch(events, serviceClient, func(summary notifications.PendingSummary) {
				mygo.RunOnMain(func() {
					if events.Err() != nil || trayCtrl == nil {
						return
					}
					trayCtrl.updatePending(summary)
					mygo.App.SetBadgeCount(summary.Count)
				})
			})
		}

		r.updateOwnerChanged = func() {
			mygo.RunOnMain(func() {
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
		go cueCoord.Run(ctx)
		go stackCoord.Run(ctx)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			stackCoord.Stop()
			closeStackCtx, closeStackCancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			syncStackOverlay(closeStackCtx, r.dir, r.socket, stackhelper.Snapshot{Active: false})
			closeStackCancel()
			cueCoord.Stop()
			if stopWake != nil {
				stopWake()
			}
			if stopModifier != nil {
				stopModifier()
			}
			_ = shortcuts.apply(config.Desktop{}, true, nil)
			if closer, ok := nativePlatform.(interface{ Close() }); ok {
				closer.Close()
			}
		})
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
					previous.Desktop.Cue.Shortcut != current.Desktop.Cue.Shortcut {
					cueCoord.Wake()
				}
				if previous.Desktop.Stack.DisplayModeOrDefault() != current.Desktop.Stack.DisplayModeOrDefault() ||
					previous.Desktop.Stack.InterceptPasteOrDefault() != current.Desktop.Stack.InterceptPasteOrDefault() {
					stackCoord.RefreshConfig()
				}
				reporter.ApplySettings(current)
				if previous.Audit.Enabled != current.Audit.Enabled {
					go notifyAuditChange(ctx, r.dir)
				}
				mygo.RunOnMain(func() {
					mygo.Theme.SetSource(mygo.ThemeSource(current.Desktop.ColorMode))
					trayCtrl.updateConfig(current.Desktop)
				})
				go apply()
			}
		}
		go apply()
		go func() { _ = settings.Watch(ctx) }()
		go r.watchPanelCopies()
		// Relaunch (e.g. from mygo.Updater) preserves the original tray intent.
		// When spawned by the no-role launcher, that launcher delivers the
		// startup/background command directly, so skip duplicating it here.
		if !launcherStartup {
			go func() {
				command := "startup"
				if desktopLaunchBackground {
					command = "background"
				}
				_, err := r.handler(ctx, command, nil)
				if err != nil {
					logHostFailure()
				}
			}()
		}

		go r.supervise()
		go func() { <-ctx.Done(); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}

const (
	supervisePollInterval = 2 * time.Second
	superviseRetryMax     = 30 * time.Second
)

func (r *trayRuntime) supervise() {
	r.superviseWith(supervisePollInterval, superviseRetryMax, r.start)
}

func (r *trayRuntime) superviseWith(poll, maxBackoff time.Duration, startFn func(context.Context, runtimeStartMode) error) {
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

func (r *trayRuntime) superviseStep(startFn func(context.Context, runtimeStartMode) error) (startFailed bool) {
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
		err := startFn(ctx, startNormally)
		cancel()
		return err != nil
	}
	if !r.serviceFailed(service) {
		return false
	}
	_ = r.pause(false)
	ctx, cancel := context.WithTimeout(r.ctx, 35*time.Second)
	err := startFn(ctx, startNormally)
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
