package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanelreport"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/waylandbinds"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	"github.com/uniclipboard/unic/internal/benchstartup"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

var desktopLaunchBackground bool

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
func runNativeRole(role desktopprocess.Role, settings *config.Manager) error {
	switch role {
	case desktopprocess.Helper:
		return runTray(settings)
	case desktopprocess.GUI:
		return runGUI(settings)
	case desktopprocess.QuickPanel:
		return runPanel(settings)
	case desktopprocess.Cue:
		return runCueRole(settings)
	case desktopprocess.Stack:
		return runStackRole(settings)
	case desktopprocess.Update:
		return runUpdate(settings)
	default:
		return errors.New("unknown desktop role")
	}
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
	serviceClient := api.NewClient(r.socket)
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
		prefs, err := api.NewClient(r.socket).SetDesktopUpdatePreferences(ctx, api.DesktopUpdatePreferences{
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
		wayland := windowchrome.DetectDisplay(runtime.GOOS) == windowchrome.DisplayWayland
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
			desktopkeys.TogglePanelKeepFocus: func() {
				nativeAsync(func(ctx context.Context) error { return r.openPanelActionTrigger(ctx, panelActionKeepFocus, "hotkey") })
			},
			desktopkeys.ShowMain: showDesktop,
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
		registration := lifecycle.LoginRegistration{Path: filepath.Join(r.dir, "desktop-login.json"), Enabled: mygo.App.OpenAtLogin, SetEnabled: func(enabled bool) error {
			if enabled && os.Getenv("UNIC_DESKTOP_PROFILE_KIND") != "default" {
				return errors.New("login startup requires the default profile")
			}
			return mygo.App.SetOpenAtLogin(enabled)
		}}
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
							_, _, _ = waylandbinds.SyncForDesktop(snapshot, comp, waylandbinds.DefaultCommandSpec(), waylandbinds.DefaultConfigDir())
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
			mygo.RunOnMain(func() {
				enabled, err := registration.Apply(settings.Current().Desktop.LaunchAtLogin, retry)
				message := ""
				if err != nil {
					message = "登录启动设置未生效。请检查系统登录项权限。"
				}
				done <- result{enabled, message}
			})
			select {
			case state := <-done:
				return state.enabled, state.message
			case <-ctx.Done():
				return false, ""
			}
		}
		var trayCtrl *trayController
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
		go notifier.Watch(ctx, serviceClient, func(summary notifications.PendingSummary) {
			mygo.RunOnMain(func() {
				trayCtrl.updatePending(summary)
				mygo.App.SetBadgeCount(summary.Count)
			})
		})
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
	_, err := api.NewClient(r.socket).Service(ctx)
	cancel()
	return err != nil
}
func runPanel(settings *config.Manager) error {
	dir, err := paths.Dir()
	if err != nil {
		return err
	}
	socket, err := paths.Socket()
	if err != nil {
		return err
	}
	ctx, cancel := roleContext()
	defer cancel()
	if runtime.GOOS == "windows" {
		var closeLog func()
		ctx, closeLog = observability.WithStartupLog(ctx, dir, observability.StartupQuickPanel)
		defer closeLog()
	}
	var panel *desktopui.ProcessPanel
	var localClipboard *clipboardintegration.PanelClipboard
	idle := panelIdleLifetime{
		dispatch: func(fn func()) { mygo.RunOnMain(fn) },
		canRetire: func() bool {
			return !panel.HasView() && (localClipboard == nil || !localClipboard.RetainsClipboard())
		},
	}
	ready := make(chan struct{})
	handler := func(requestCtx context.Context, command string, raw json.RawMessage) (any, error) {
		if command == "status" {
			select {
			case <-ready:
			default:
				return roleStatus{}, nil
			}
		}
		select {
		case <-ready:
		case <-requestCtx.Done():
			return nil, requestCtx.Err()
		}
		if command == "quit" {
			return desktopprocess.ReplyAfter(nil, mygo.App.Quit), nil
		}
		ipcRecvAt := time.Now()
		var activation panelActivation
		if command == "activate" {
			if err := json.Unmarshal(raw, &activation); err != nil {
				return nil, err
			}
		}
		var result any
		commandErr := desktopprocess.ErrRetiring
		mygo.RunOnMain(func() {
			if idle.retiring || ctx.Err() != nil {
				return
			}
			commandErr = nil
			switch command {
			case "status":
				result = roleStatus{PanelPID: os.Getpid(), Ready: true, Visible: panel.Visible(), Focused: panel.Focused()}
			case "prewarm":
				idle.touch()
			case "activate":
				idle.touch()
				if panel.Visible() {
					switch activation.Action {
					case panelActionToggle, panelActionKeepFocus:
						panel.Hide()
					case panelActionFavorites:
						panel.FilterFavorites()
						panel.Focus()
					default:
						panel.Focus()
					}
					return
				}
				keepFocus := activation.Action == panelActionKeepFocus
				panel.SetKeepFocus(keepFocus)
				if keepFocus {
					activation.Action = panelActionToggle // Telemetry counts both shortcuts as toggles.
				}
				panel.OpenWithTelemetry(activation.Target, activation.Error, activation.Favorites, desktopui.OpenTelemetryMeta{
					Trigger:         activation.Trigger,
					Warmth:          activation.Warmth,
					Action:          string(activation.Action),
					PreIPCNs:        activation.PreIPCNs,
					TargetCaptureNs: activation.TargetCaptureNs,
					ProcessLaunchNs: activation.ProcessLaunchNs,
					IPCReceivedAt:   ipcRecvAt,
				})
				if panel.Visible() {
					observability.StartupStatus(ctx, "panel_open", "succeeded", "")
				} else {
					observability.StartupStatus(ctx, "panel_open", "failed", "unavailable")
				}
			case "focus":
				idle.touch()
				panel.Focus()
			case "favorites":
				idle.touch()
				panel.FilterFavorites()
			case "close":
				panel.Hide()
			default:
				commandErr = errors.New("unknown panel command")
			}
		})
		return result, commandErr
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.QuickPanel, handler)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	idle.retire = func() {
		go func() {
			owner.Drain()
			mygo.App.Quit()
		}()
	}
	reporter := startRoleResourceReporter(ctx, "quick_panel", socket, settings, "background")
	defer reporter.Close()
	qpReporter := quickpanelreport.New(ctx, quickpanelreport.Options{Socket: socket, Settings: settings})
	defer qpReporter.Close()
	configureNativeRole(dir, settings.Current().Desktop.ColorMode)
	c, err := client()
	if err != nil {
		return err
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		idle.stop()
		cancel()
		notifyCtx, notifyCancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		_ = desktopprocess.Call(notifyCtx, dir, desktopprocess.Helper, "panel-visibility", struct {
			Visible bool `json:"visible"`
		}{Visible: false}, nil)
		notifyCancel()
		if panel != nil {
			panel.Close()
		}
	})
	mygo.App.WhenReady(func() {
		var clipboard desktopui.PanelClipboard
		if useDaemonClipboard {
			adapter := daemonClipboard{daemon: c}
			if runtime.GOOS == "linux" {
				localClipboard = clipboardintegration.NewPanelClipboard(dir, newDesktopBoard())
				adapter.fallback = localClipboard
			}
			clipboard = adapter
		} else {
			localClipboard = clipboardintegration.NewPanelClipboard(dir, newDesktopBoard())
			clipboard = localClipboard
		}
		panel = desktopui.NewProcessPanel(ctx, c, clipboard, settings.Current, func(action string) {
			nativeAsync(func(ctx context.Context) error {
				return openMainFromPanel(ctx, dir, socket, action)
			})
		})
		panel.SetPreferredLanguages(mygo.App.PreferredLanguages())
		panel.SetProfileDir(dir)
		panel.SetVisibilityCallback(func(visible bool) {
			if visible {
				reporter.SetAppState("foreground")
			} else {
				reporter.SetAppState("background")
			}
			go func(v bool) {
				notifyCtx, notifyCancel := context.WithTimeout(context.Background(), time.Second)
				defer notifyCancel()
				_ = desktopprocess.Call(notifyCtx, dir, desktopprocess.Helper, "panel-visibility", struct {
					Visible bool `json:"visible"`
				}{Visible: v}, nil)
			}(visible)
		})
		panel.SetStackCallback(func(ids []string) {
			go func(selected []string) {
				callCtx, callCancel := context.WithTimeout(context.Background(), 2*time.Second)
				defer callCancel()
				mode := stackhelper.ModeMultiSelect
				if len(selected) == 0 {
					mode = stackhelper.ModeEmptyCollect
				}
				_ = desktopprocess.Call(callCtx, dir, desktopprocess.Helper, "stack-start", stackhelper.StartRequest{
					Mode:       mode,
					HistoryIDs: selected,
				}, nil)
			}(slices.Clone(ids))
		})
		panel.SetTelemetryCallback(qpReporter.Submit)
		panel.SetViewReleasedCallback(idle.touch)
		if localClipboard != nil {
			localClipboard.SetOwnershipChanged(func() { go mygo.RunOnMain(idle.expire) })
		}
		idle.touch()
		close(ready)
		settings.OnChange = func(_, current config.Config, err error) {
			if err == nil {
				enabled := current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled
				reporter.ApplySettings(current)
				qpReporter.SetEnabled(enabled)
				mygo.Theme.SetSource(mygo.ThemeSource(current.Desktop.ColorMode))
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		go func() { <-ctx.Done(); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}
