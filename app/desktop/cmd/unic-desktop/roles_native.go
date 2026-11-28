package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/updater"
	"github.com/egoist/mygo/plugins/updater/native"

	"github.com/uniclipboard/unic/app/desktop/internal/appupdates"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/lifecycle"
	"github.com/uniclipboard/unic/app/desktop/internal/notifications"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/desktopupdate"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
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
	case desktopprocess.Tray:
		return runTray(settings)
	case desktopprocess.GUI:
		return runGUI(settings)
	case desktopprocess.QuickPanel:
		return runPanel(settings)
	default:
		return errors.New("unknown desktop role")
	}
}
func runTray(settings *config.Manager) error {
	launcherStartup := os.Getenv("UNIC_DESKTOP_LAUNCHER_STARTUP") == "1"
	_ = os.Unsetenv("UNIC_DESKTOP_LAUNCHER_STARTUP")
	ctx, cancel := roleContext()
	defer cancel()
	r, err := newTrayRuntime(ctx, cancel, settings)
	if err != nil {
		return err
	}
	r.quit = mygo.App.Quit
	owner, err := desktopprocess.Acquire(ctx, r.dir, desktopprocess.Tray, r.handler)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	defer r.close()
	reporter := startRoleResourceReporter(ctx, "tray", r.socket, settings, "background")
	defer reporter.Close()
	configureNativeRole(r.dir, settings.Current().Desktop.ColorMode)
	program, err := os.Executable()
	if err != nil {
		return err
	}
	updateOwner := appupdates.Owner(program)
	updatesSupported := appupdates.PublicKey != "" && updateOwner == "direct"
	r.mu.Lock()
	r.state.Updates = updateStatus{Supported: updatesSupported, Owner: updateOwner}
	r.mu.Unlock()
	if updatesSupported {
		var source mygo.UpdateSource = &appupdates.Source{
			Base:           appupdates.FeedBase,
			Target:         runtime.GOOS + "-" + runtime.GOARCH,
			Key:            appupdates.PublicKey,
			CurrentVersion: mygo.App.Version(),
			Channel:        func() string { return settings.Current().Desktop.UpdateChannel },
			Language:       func() string { return settings.Current().Desktop.Language },
		}
		if runtime.GOOS == "darwin" {
			source = &desktopupdate.DaemonSource{Client: api.NewClient(r.socket), CurrentVersion: mygo.App.Version(), Key: appupdates.PublicKey}
		}
		mygo.Updater.SetSource(&desktopUpdateSource{runtime: r, UpdateSource: source})
		mygo.Use(native.Plugin)
		checkDesktopUpdates = updater.CheckForUpdates
		readUpdateStatus := func() updateStatus {
			return updateStatus{
				Supported:          true,
				Owner:              updateOwner,
				AutoCheckUpdate:    updater.AutomaticChecks(),
				AutoDownloadUpdate: updater.AutomaticDownloads(),
				AvailableVersion:   updater.AvailableVersion(),
			}
		}
		r.checkUpdates = updater.CheckForUpdates
		r.updatePrefs = func(req updatePrefsRequest) updateStatus {
			if req.AutoCheckUpdate != nil {
				updater.SetAutomaticChecks(*req.AutoCheckUpdate)
			}
			if req.AutoDownloadUpdate != nil {
				updater.SetAutomaticDownloads(*req.AutoDownloadUpdate)
			}
			return readUpdateStatus()
		}
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		if ctx.Err() == nil {
			r.markCloseAllViews()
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
	})
	r.testNotification = notifier.SendTest
	mygo.App.OnNotificationClick(notifier.HandleClick)
	if runtime.GOOS == "darwin" {
		mygo.App.OnActivate(func(bool) { nativeAsync(r.openGUI) })
	}
	mygo.App.WhenReady(func() {
		nativePlatform := quickpanel.NewNative()
		var shortcuts globalShortcuts
		var effective, listeningModifier string
		var stopModifier context.CancelFunc
		shortcutHandlers := map[string]func(){
			desktopkeys.TogglePanel: toggleQuickPanel,
			desktopkeys.ShowMain:    showDesktop,
			desktopkeys.ShowFavorites: func() {
				nativeAsync(func(ctx context.Context) error { return r.openPanelFiltered(ctx, true) })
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
						if quickpanel.WatchModifier(listenerContext, nativePlatform, modifier, toggleQuickPanel) {
							stopModifier, listeningModifier = cancelListener, modifier
						} else {
							cancelListener()
						}
					}
				}
				if modifier != listeningModifier {
					message = "无法启用双击修饰键。请检查系统权限或会话类型后重试。"
				}
				if err := shortcuts.apply(desktop, paused, shortcutHandlers); err != nil {
					message = "快捷键注册失败。原快捷键保持有效。请检查冲突后重试。"
				} else if paused {
					effective = ""
				} else {
					effective = requested
				}
				done <- shortcutStatus{Requested: requested, Effective: effective, Error: message}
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
		var stopUpdateChange func()
		if updatesSupported {
			syncUpdates := func() {
				st := updateStatus{
					Supported:          true,
					Owner:              updateOwner,
					AutoCheckUpdate:    updater.AutomaticChecks(),
					AutoDownloadUpdate: updater.AutomaticDownloads(),
					AvailableVersion:   updater.AvailableVersion(),
				}
				r.mu.Lock()
				r.state.Updates = st
				r.mu.Unlock()
			}
			syncUpdates()
			stopUpdateChange = updater.OnChange(syncUpdates)
		}
		close(r.nativeReady)
		trayCtrl := setupTray(ctx, settings.Current().Desktop)
		stopWake := watchSystemWake(ctx, r.socket)
		mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
			if stopWake != nil {
				stopWake()
			}
			if stopUpdateChange != nil {
				stopUpdateChange()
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
			s := r.shortcut(false)
			enabled, message := r.login(false)
			r.mu.Lock()
			r.state.Shortcut = s
			r.state.LoginEnabled = enabled
			r.state.LoginError = message
			r.mu.Unlock()
		}
		settings.OnChange = func(previous, current config.Config, err error) {
			if err == nil {
				reporter.SetEnabled(current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled)
				mygo.RunOnMain(func() {
					mygo.Theme.SetSource(mygo.ThemeSource(current.Desktop.ColorMode))
					trayCtrl.updateConfig(current.Desktop)
				})
				go apply()
				if previous.Desktop.Mode != current.Desktop.Mode && current.Desktop.Mode == "normal" {
					go r.prewarmPanel()
				}
			}
		}
		go apply()
		go func() { _ = settings.Watch(ctx) }()
		go notifier.Watch(ctx, api.NewClient(r.socket), func(summary notifications.PendingSummary) {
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
func (r *trayRuntime) supervise() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.runtimeMu.Lock()
			service := r.service
			active := r.adapterCancel != nil
			wanted := r.wanted
			r.runtimeMu.Unlock()
			if !wanted {
				continue
			}
			if !active {
				ctx, cancel := context.WithTimeout(r.ctx, 35*time.Second)
				_ = r.start(ctx, false)
				cancel()
				continue
			}
			failed := false
			if service != nil {
				select {
				case <-service.Done():
					failed = true
				default:
				}
			} else {
				ctx, cancel := context.WithTimeout(r.ctx, time.Second)
				_, err := api.NewClient(r.socket).Service(ctx)
				cancel()
				failed = err != nil
			}
			if failed {
				_ = r.pause(false)
				ctx, cancel := context.WithTimeout(r.ctx, 35*time.Second)
				_ = r.start(ctx, false)
				cancel()
			}
		}
	}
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
	var panel *desktopui.ProcessPanel
	ready := make(chan struct{})
	handler := func(ctx context.Context, command string, raw json.RawMessage) (any, error) {
		select {
		case <-ready:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		switch command {
		case "status":
			result := make(chan roleStatus, 1)
			mygo.RunOnMain(func() {
				result <- roleStatus{Ready: panel != nil, Visible: panel != nil && panel.Visible(), Focused: panel != nil && panel.Focused()}
			})
			select {
			case state := <-result:
				return state, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		case "activate":
			var activation panelActivation
			if err := json.Unmarshal(raw, &activation); err != nil {
				return nil, err
			}
			mygo.RunOnMain(func() {
				if panel == nil {
					return
				}
				if panel.Visible() {
					switch activation.Action {
					case panelActionToggle:
						panel.Hide()
					case panelActionFavorites:
						panel.FilterFavorites()
						panel.Focus()
					default:
						panel.Focus()
					}
					return
				}
				panel.Open(activation.Target, activation.Error, activation.Favorites)
			})
			return nil, nil
		case "focus":
			mygo.RunOnMain(func() {
				if panel != nil {
					panel.Focus()
				}
			})
			return nil, nil
		case "favorites":
			mygo.RunOnMain(func() {
				if panel != nil {
					panel.FilterFavorites()
				}
			})
			return nil, nil
		case "close":
			mygo.RunOnMain(func() {
				if panel != nil {
					panel.Hide()
				}
			})
			return nil, nil
		case "quit":
			return desktopprocess.ReplyAfter(nil, mygo.App.Quit), nil
		default:
			return nil, errors.New("unknown panel command")
		}
	}
	owner, err := desktopprocess.Acquire(ctx, dir, desktopprocess.QuickPanel, handler)
	if errors.Is(err, desktopprocess.ErrRunning) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = owner.Close() }()
	reporter := startRoleResourceReporter(ctx, "quick_panel", socket, settings, "background")
	defer reporter.Close()
	configureNativeRole(dir, settings.Current().Desktop.ColorMode)
	c, err := client()
	if err != nil {
		return err
	}
	mygo.App.OnWindowAllClosed(func() {})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		cancel()
		if panel != nil {
			panel.Close()
		}
	})
	mygo.App.WhenReady(func() {
		var clipboard desktopui.PanelClipboard
		if useDaemonClipboard {
			adapter := daemonClipboard{daemon: c}
			if runtime.GOOS == "linux" {
				adapter.fallback = clipboardintegration.NewPanelClipboard(dir, newDesktopBoard())
			}
			clipboard = adapter
		} else {
			clipboard = clipboardintegration.NewPanelClipboard(dir, newDesktopBoard())
		}
		panel = desktopui.NewProcessPanel(ctx, c, clipboard, settings.Current, func(action string) {
			nativeAsync(func(ctx context.Context) error {
				return openMainFromPanel(ctx, dir, socket, action)
			})
		})
		panel.SetProfileDir(dir)
		panel.SetVisibilityCallback(func(visible bool) {
			if visible {
				reporter.SetAppState("foreground")
			} else {
				reporter.SetAppState("background")
			}
		})
		close(ready)
		settings.OnChange = func(_, current config.Config, err error) {
			if err == nil {
				reporter.SetEnabled(current.Telemetry.Enabled && current.Telemetry.Metrics.Enabled)
				mygo.Theme.SetSource(mygo.ThemeSource(current.Desktop.ColorMode))
			}
		}
		go func() { _ = settings.Watch(ctx) }()
		go func() { <-ctx.Done(); mygo.App.Quit() }()
	})
	return mygo.App.Run()
}
