package main

import (
	"context"
	"errors"
	"os"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	desktopreports "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/reports"
	win "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/window"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/reportui"
	"github.com/uniclipboard/unic/app/desktop/internal/display"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/previewhost"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
	"github.com/uniclipboard/unic/app/desktop/internal/setuphost"
	"github.com/uniclipboard/unic/app/desktop/internal/setupui"
	"github.com/uniclipboard/unic/app/desktop/internal/waylandbinds"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	"github.com/uniclipboard/unic/internal/clipboardintegration"
	api "github.com/uniclipboard/unic/internal/localapi"
	config "github.com/uniclipboard/unic/internal/localconfig"
	paths "github.com/uniclipboard/unic/internal/localpaths"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/servicelaunch"
	reports "github.com/uniclipboard/unic/internal/supportreports"
)

type desktopRuntime struct {
	screen *desktopui.Desktop
	cancel context.CancelFunc
}

// desktopSession serializes setup and ordinary runtime ownership on the view
// thread. Only the startup/shutdown worker touches a service in transition.
type desktopSession struct {
	reports                reportui.Panel
	reportClient           *reports.Client
	revision               *ui.Signal[uint64]
	startupChrome          func(func())
	windowFrame            bool
	windowControls         func()
	leadingWindowControls  func()
	hostLeadingW           float32
	hostTrailingW          float32
	lastWindowCornerRadius float32
	g                      *gui
	ctx                    context.Context
	settings               *config.Manager
	flow                   *setupflow.Flow
	dir                    string
	startup                *desktopStartupClient
	setup                  *setupui.Screen
	onboarding             *setupflow.Session
	setupMigrationOnly     bool
	skipPreparingHold      bool
	runtime                *desktopRuntime
	starting, closing      bool
	exportingStartupLogs   bool
	startupPhase           string
	startupSlow            bool
	startupStarted         time.Time
	preparingShownAt       time.Time
	exportPulseAt          time.Time
	preparing              preparingViewState
	message                string
	toasts                 desktopkit.ToastStore
	pendingAction          string
	closeWindow            func()
	workers                sync.WaitGroup
}

func resolvedDesktopLanguage(configured string) string {
	return i18n.ResolveLanguage(configured, mygo.App.PreferredLanguages())
}

func (s *desktopSession) currentLanguage() string {
	return resolvedDesktopLanguage(s.settings.Current().Desktop.Language)
}

func (s *desktopSession) decorateRoot(root ui.Element, scale float32, dark bool) {
	if runtime.GOOS != "linux" || s.windowFrame || s.g == nil || s.g.win == nil {
		return
	}
	windowchrome.DecorateWindowRoot(s.g.win, s.windowFrame, root, scale, dark)
}

func (s *desktopSession) windowCornerRadius() float32 {
	var win *mygo.Window
	if s.g != nil {
		win = s.g.win
	}
	if win != nil {
		if live := float32(win.CornerRadius()); live > 0 {
			s.lastWindowCornerRadius = live
			return live
		}
	}
	if s.lastWindowCornerRadius > 0 {
		return s.lastWindowCornerRadius
	}
	return windowchrome.WindowCornerRadius(win, s.windowFrame)
}

// setupAccessibilityCheck can be overridden by the desktop_e2e fixture build
// so automated E2E runs stay independent of host OS TCC state.
var setupAccessibilityCheck = setuphost.CheckAccessibilityGranted

func (s *desktopSession) showSetup(migrationOnly bool) {
	s.setupMigrationOnly = migrationOnly
	if s.onboarding != nil {
		s.onboarding.RequestClose(nil)
	}
	screen := setupui.New(s.currentLanguage())
	if runtime.GOOS == "darwin" && !migrationOnly {
		screen.SetShortcuts(s.settings.Current().Desktop)
	}
	hooks := setupflow.Host{
		Post:          s.g.win.Update,
		Publish:       screen.Present,
		DefaultSource: setuphost.DefaultSourceDirectory,
		ReadSecret:    setuphost.ReadSourceSecret,
		PickSource: func(source string) (string, error) {
			language, _ := screen.Appearance()
			selected, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: i18n.Translate(language, "选择 v1 数据目录"), Directory: true, DefaultPath: source})
			if err != nil || len(selected) == 0 {
				return "", err
			}
			return selected[0], nil
		},
		Enter: func(discardPending bool) {
			mode := host.FinishSetup
			if discardPending {
				mode = host.SkipMigration
			}
			s.startRuntime(mode)
		},
	}
	if runtime.GOOS == "darwin" && !migrationOnly {
		hooks.CheckAccess = setupAccessibilityCheck
		hooks.OpenGuide = func(onGranted, onClosed func()) (func(), error) {
			language, colors := screen.Appearance()
			guide, err := setuphost.OpenAccessibilityGuide(setuphost.AccessibilityGuideConfig{
				Language: language, Colors: colors,
				OnGranted: func() { s.g.win.Update(onGranted) },
				OnClosed:  func() { s.g.win.Update(onClosed) },
			})
			if err != nil {
				return nil, err
			}
			return guide.Close, nil
		}
		hooks.FocusHost = func() {
			if s.g != nil && s.g.win != nil {
				s.g.win.Show()
				s.g.win.Focus()
				s.invalidate()
			}
		}
	}
	flow := setupflow.NewSession(s.flow, migrationOnly, hooks)
	screen.Bind(setupui.Actions{
		Begin: flow.Begin, Redetect: flow.Redetect, Pick: flow.Pick, Stop: flow.Stop,
		ConfirmMigration: flow.ConfirmMigration, SkipMigration: flow.SkipMigration,
		DismissMigrationPrompt: flow.DismissMigrationPrompt, Enter: flow.Enter,
		StartAccessibilityGuide: flow.StartAccessibilityGuide, SkipAccessibility: flow.Enter,
	}, flow.Start)
	s.setup, s.onboarding = screen, flow
	flow.DetectSource()
	s.setup.SetWindowChrome(s.leadingWindowControls, func(root ui.Element) {
		c := ui.Current()
		s.decorateRoot(root, 1, c.Theme().Dark)
	})
	s.g.win.SetMinimumSize(600, 480)
	resizeContentCentered(s.g.win, desktopWindowWidth, desktopWindowHeight)
	s.g.win.Show()
	s.g.win.Focus()
	s.invalidate()
}
func (s *desktopSession) invalidate() {
	if s.g == nil || s.g.win == nil {
		return
	}
	s.g.win.Update(func() {
		if s.revision != nil {
			s.revision.Set(s.revision.Peek() + 1)
		}
		if s.runtime != nil {
			s.runtime.screen.PublishHostState()
		}
	})
}

func (s *desktopSession) view() {
	c := ui.Current()
	ui.Shortcut(ui.Cmd, ui.KeyQ, mygo.App.Quit)
	revision := ui.NewSignal(uint64(0))
	s.revision = revision
	ui.OnCleanup(func() {
		if s.revision == revision {
			s.revision = nil
		}
	})
	type stage struct {
		setup   *setupui.Screen
		runtime *desktopRuntime
	}
	ui.DynamicOn(func() stage {
		revision.Get()
		switch {
		case s.setup != nil:
			return stage{setup: s.setup}
		case s.runtime != nil && s.message == "" && (s.skipPreparingHold ||
			!s.preparingShownAt.IsZero() && preparingRemaining(s.preparingShownAt, time.Now()) <= 0):
			return stage{runtime: s.runtime}
		default:
			return stage{}
		}
	}, func(current stage) {
		switch {
		case current.setup != nil:
			current.setup.View(s.windowControls)
		case current.runtime != nil:
			current.runtime.screen.View()
		default:
			if s.preparingShownAt.IsZero() && s.message == "" {
				s.preparingShownAt = time.Now()
			}
			ui.Watch(revision.Get, func(_, _ uint64) {
				if s.runtime != nil && s.message == "" {
					s.runtime.screen.Prewarm()
					if remaining := preparingRemaining(s.preparingShownAt, time.Now()); remaining > 0 {
						ui.OnCleanup(c.After(remaining, func() { revision.Set(revision.Peek() + 1) }))
					}
				}
			})
			body := func() {
				ui.DynamicOn(revision.Get, func(_ uint64) { s.preparingView() })
				// The error stage owns the report, independent of refreshes of the preparing view.
				ui.DynamicOn(func() bool {
					revision.Get()
					return s.message != ""
				}, func(failed bool) {
					if failed {
						s.reports.Mount(desktopkit.For(c.Theme().Dark), func(key string) string {
							return i18n.Translate(s.currentLanguage(), key)
						}, func(id string) bool { mygo.Clipboard.WriteText(id); return true })
					}
				})
			}
			if s.startupChrome != nil {
				s.startupChrome(body)
			} else {
				body()
			}
		}
	})
}

func (s *desktopSession) preparingView() {
	c := ui.Current()
	lang := s.currentLanguage()
	k := desktopkit.For(c.Theme().Dark)
	k.UiRoot(func() {
		renderPreparingView(k, &s.preparing, preparingViewProps{
			Lang:          lang,
			Phase:         s.startupPhase,
			Ready:         s.runtime != nil,
			Slow:          s.startupSlow,
			ErrorMessage:  s.message,
			Starting:      s.starting,
			Exporting:     s.exportingStartupLogs,
			StartedAt:     s.startupStarted,
			ShownAt:       s.preparingShownAt,
			ExportPulseAt: s.exportPulseAt,
			OnShare: func() {
				if s.reportClient == nil {
					s.reportClient = desktopreports.New(s.dir, nil)
				}
				s.reports.Open(s.reportClient)
			},
			OnRetry: s.start,
			OnExport: func() {
				s.exportStartupDiagnostics(lang)
			},
		})
		k.Toaster(&s.toasts, desktopkit.ToasterProps{
			Position:   desktopkit.ToastTopCenter,
			Label:      i18n.Translate(lang, "通知"),
			CloseLabel: i18n.Translate(lang, "关闭提示"),
		})
	})
}

func (s *desktopSession) start() { s.startRuntime(host.StartNormally) }

func (s *desktopSession) startRuntime(mode host.StartMode) {
	if s.starting || s.runtime != nil {
		return
	}
	s.starting, s.message = true, ""
	s.startupPhase = "tray_request"
	s.startupSlow = false
	s.startupStarted = time.Now()
	s.preparingShownAt = time.Time{}
	s.skipPreparingHold = false
	s.invalidate()
	var request any = mode
	if s.startup != nil {
		request = host.RuntimeStartup{Mode: mode, Token: s.startup.token, Kind: host.StartupKind(s.flow)}
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		started := time.Now()
		finish := observability.StartupPhase(s.ctx, "tray_request")
		waiting := time.AfterFunc(5*time.Second, func() {
			observability.StartupWaiting(s.ctx, "tray_request", time.Since(started))
			mygo.RunOnMain(func() {
				if s.starting && s.runtime == nil && !s.closing && s.ctx.Err() == nil {
					s.startupSlow = true
					if s.g != nil && s.g.win != nil {
						s.invalidate()
					}
				}
			})
		})
		err := desktopprocess.Call(s.ctx, s.dir, desktopprocess.Helper, "start-runtime", request, nil)
		waiting.Stop()
		finish(err)
		finishGUI := observability.StartupPhase(s.ctx, "gui_prepare")
		mygo.RunOnMain(func() { s.prepareRuntime(mode, err, finishGUI) })
	}()
}

// prepareRuntime runs on the UI thread after the Helper replies.
func (s *desktopSession) prepareRuntime(mode host.StartMode, err error, finishGUI func(error)) {
	s.starting = false
	s.startupSlow = false
	if s.closing || s.ctx.Err() != nil {
		finishGUI(context.Canceled)
		mygo.App.Quit()
		return
	}
	if err != nil {
		finishGUI(err)
		if mode == host.FinishSetup {
			if flow, flowErr := setupflow.Open(s.dir); flowErr == nil && flow.Required() && flow.MigrationPending() {
				s.flow = flow
				s.showSetup(false)
				return
			}
		}
		s.startup.failed(err)
		if errors.Is(err, servicelaunch.ErrBackgroundApproval) {
			s.showStartupFailure("请在“系统设置”的“登录项”中允许 UniClipboard 在后台运行，然后重试。")
			return
		}
		s.startFailed()
		return
	}
	s.startupPhase = "gui_profile"
	finishProfile := observability.StartupPhase(s.ctx, "gui_profile")
	flow, flowErr := setupflow.Open(s.dir)
	finishProfile(flowErr)
	if flowErr != nil {
		finishGUI(flowErr)
		s.startup.failed(flowErr)
		s.startFailed()
		return
	}
	s.openHistory(flow)
	finishGUI(nil)
}

func (s *desktopSession) openHistory(flow *setupflow.Flow) {
	wasSetup := s.setup != nil
	s.skipPreparingHold = wasSetup && !s.setupMigrationOnly
	s.setupMigrationOnly = false
	s.flow = flow
	if s.onboarding != nil {
		s.onboarding.RequestClose(nil)
	}
	s.setup, s.onboarding = nil, nil
	s.startupPhase = "history"
	ctx, cancel := context.WithCancel(s.ctx)
	s.startup.send("history", "")
	settings := s.settings.Current()
	application := win.NewDesktop(ctx, s.g.c)
	application.Details.Originals = previewhost.Originals
	screen := desktopui.NewDesktop(application.Bind(), settings.Audit.Enabled)
	if s.startup != nil {
		screen.OnFirstHistoryFrame(func() { s.startup.send("", "ready") })
	}
	screen.SetInitialLanguage(settings.Desktop.Language)
	screen.SetPreferredLanguages(mygo.App.PreferredLanguages())
	screen.SetOpenExternal(openHTTPURL)
	screen.SetTextClipboard(func(text string) error { mygo.Clipboard.WriteText(text); return nil })
	if runtime.GOOS == "linux" && waylandbinds.IsWaylandSession(runtime.GOOS, display.Detect(runtime.GOOS) == display.Wayland, os.Getenv) {
		screen.SetWaylandExport(waylandbinds.Exporter(waylandbinds.DetectCompositor(os.Getenv), waylandbinds.DefaultCommandSpec(), waylandbinds.DefaultConfigDir()))
	}
	screen.SetLANAddressLookup(host.LANIPv4)
	screen.SetHistoryFiles(pickHistoryExport, cuehelper.ExecuteOpenEffect)
	bindStorageActions(screen, s.g.win, s.dir)
	bindDesktopDiagnostics(screen, s.dir, s.g.c, s.currentLanguage)
	bindBackupActions(screen, s.currentLanguage)
	bindAuditActions(screen, s.currentLanguage)
	bindDesktopShortcutPermissions(ctx, screen, s.currentLanguage, func() {
		if s.g != nil && s.g.win != nil {
			s.g.win.Show()
			s.g.win.Focus()
			s.invalidate()
		}
	})
	bindDesktopNotifications(screen, s.dir)
	bindCLIInstallActions(screen)
	screen.SetPendingCountChanged(func(n int) { mygo.App.SetBadgeCount(n) })
	screen.SetWindowToolbar(s.windowFrame, s.windowControls)
	screen.SetWindowChrome(s.leadingWindowControls, s.hostLeadingW, s.hostTrailingW, s.decorateRoot)
	screen.SetWindowCornerRadius(s.windowCornerRadius)
	r := &desktopRuntime{screen: screen, cancel: cancel}
	s.runtime = r
	if s.preparingShownAt.IsZero() && !s.skipPreparingHold {
		s.preparingShownAt = time.Now()
	}
	screen.Prewarm()
	s.navigate(s.pendingAction)
	screen.SetMigrationOpener(s.migrate)
	screen.SetRestarter(s.restart)
	screen.SetServiceStopper(s.stopServiceAndQuit)
	screen.SetDismissedAnnouncements(flow.State().DismissedAnnouncements, s.dismissRemoteAnnouncement)
	screen.SetLightweightCloseHandler(flow.State().DismissedLightweightClosePrompt, s.confirmLightweightClose)
	screen.SetDropOpener(func() {
		host.NativeAsync(func(ctx context.Context) error {
			return desktopprocess.Call(ctx, s.dir, desktopprocess.Helper, "open-drop", nil, nil)
		})
	})
	screen.SetQuickPanelOpener(func(string) {
		host.NativeAsync(func(ctx context.Context) error {
			return desktopprocess.Call(ctx, s.dir, desktopprocess.Helper, "open-quick-panel", nil, nil)
		})
	})
	screen.SetLoginStatus(func() (bool, string) { s.g.mu.Lock(); defer s.g.mu.Unlock(); return s.g.loginEnabled, s.g.loginError }, func() { s.g.applyLoginSettings(s.settings.Current().Desktop.LaunchAtLogin, true) })
	if runtime.GOOS == "linux" && host.UseDaemonClipboard {
		fallback := clipboardintegration.NewPanelClipboard(s.dir, newWindowBoard())
		screen.SetClipboardFallback(func() bool {
			s.g.mu.Lock()
			defer s.g.mu.Unlock()
			return s.g.clipboardUnavailable
		}, func(ctx context.Context, id string) error {
			_, err := fallback.Apply(ctx, s.g.c, id, false)
			return err
		}, fallback.Close)
	}
	application.Updates.Configure(
		func() desktopmodel.UpdateStatus {
			s.g.mu.Lock()
			defer s.g.mu.Unlock()
			return s.g.updates
		},
		func() {
			host.NativeAsync(func(context.Context) error {
				return s.checkUpdateOwner(ctx, screen)
			})
		}, s.saveUpdatePreferences)
	screen.SetExternalShortcut(func() []desktopmodel.ShortcutConflict {
		s.g.mu.Lock()
		defer s.g.mu.Unlock()
		return slices.Clone(s.g.shortcut.Conflicts)
	}, func() {
		host.NativeAsync(func(ctx context.Context) error {
			var st host.ShortcutStatus
			if err := desktopprocess.Call(ctx, s.dir, desktopprocess.Helper, "retry-shortcut", nil, &st); err != nil {
				return err
			}
			s.g.mu.Lock()
			changed := !shortcutStatusEqual(s.g.shortcut, st)
			s.g.shortcut = st
			s.g.mu.Unlock()
			if changed && s.g.win != nil {
				s.invalidate()
			}
			return nil
		})
	})
	go s.followHost(ctx)
	if wasSetup {
		s.g.win.SetMinimumSize(600, 480)
		resizeContentCentered(s.g.win, desktopWindowWidth, desktopWindowHeight)
	}
	s.invalidate()
}

func (s *desktopSession) checkUpdateOwner(ctx context.Context, screen *desktopui.Desktop) error {
	checkCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var status desktopmodel.UpdateStatus
	err := desktopprocess.Call(checkCtx, s.dir, desktopprocess.Helper, "resolve-update-owner", nil, &status)
	if err == nil && status.Supported {
		socket, pathErr := paths.Socket()
		if pathErr != nil {
			err = pathErr
		} else {
			err = host.OpenUpdate(checkCtx, s.dir, socket)
		}
	}
	mygo.RunOnMain(func() {
		if ctx.Err() == nil {
			if status.Owner != "" {
				s.g.mu.Lock()
				// Source discovery does not replace preferences reported by unicd.
				s.g.updates.Owner = status.Owner
				s.g.updates.Supported = status.Supported
				s.g.mu.Unlock()
			}
			screen.CompleteUpdateCheck(status.Owner, status.Supported, err)
			if s.g.win != nil {
				s.invalidate()
			}
		}
	})
	return err
}

func (s *desktopSession) saveUpdatePreferences(autoCheck, autoDownload *bool) {
	// Apply optimistically so the UI responds immediately, then reconcile with tray reply.
	s.g.mu.Lock()
	if autoCheck != nil {
		s.g.updates.AutoCheckUpdate = *autoCheck
	}
	if autoDownload != nil {
		s.g.updates.AutoDownloadUpdate = *autoDownload
	}
	s.g.mu.Unlock()
	req := desktopmodel.UpdatePrefsRequest{AutoCheckUpdate: autoCheck, AutoDownloadUpdate: autoDownload}
	host.NativeAsync(func(ctx context.Context) error {
		var st desktopmodel.UpdateStatus
		err := desktopprocess.Call(ctx, s.dir, desktopprocess.Helper, "set-update-prefs", req, &st)
		if err == nil {
			s.g.mu.Lock()
			s.g.updates = st
			s.g.mu.Unlock()
			if s.g.win != nil {
				s.invalidate()
			}
		}
		return err
	})
}

func (s *desktopSession) exportStartupDiagnostics(language string) {
	s.exportingStartupLogs = true
	s.exportPulseAt = time.Now()
	go func() {
		ctx, cancel := context.WithTimeout(s.ctx, 5*time.Minute)
		defer cancel()
		output, err := saveDesktopDiagnosticLogs(ctx, s.dir, s.g.c, language)
		mygo.RunOnMain(func() {
			if s.ctx.Err() != nil || s.closing {
				return
			}
			s.exportingStartupLogs = false
			status := desktopkit.ToastSuccess
			title := "日志已导出"
			if err != nil {
				status, title = desktopkit.ToastError, "诊断操作失败，请重试。"
			} else if output == "" {
				status, title = desktopkit.ToastInformation, "已取消导出。"
			}
			label := i18n.Translate(s.currentLanguage(), title)
			options := desktopkit.ToastOptions{ID: "diagnostics-feedback", Description: output, Status: status}
			if s.runtime != nil {
				s.runtime.screen.ShowToast(status, label, options)
			} else {
				s.toasts.Show(label, options)
			}
			s.invalidate()
		})
	}()
}
func shortcutStatusEqual(a, b host.ShortcutStatus) bool {
	return a.Requested == b.Requested &&
		a.Effective == b.Effective &&
		a.Error == b.Error &&
		slices.Equal(a.Conflicts, b.Conflicts)
}

func (s *desktopSession) followHost(ctx context.Context) {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		var state host.RoleStatus
		probe, cancel := context.WithTimeout(ctx, time.Second)
		err := desktopprocess.Call(probe, s.dir, desktopprocess.Helper, "status", nil, &state)
		cancel()
		if err == nil {
			nextUpdates := state.Updates
			s.g.mu.Lock()
			changed := s.g.loginEnabled != state.LoginEnabled ||
				s.g.loginError != state.LoginError ||
				s.g.clipboardUnavailable != state.ClipboardUnavailable ||
				!shortcutStatusEqual(s.g.shortcut, state.Shortcut) ||
				s.g.updates != nextUpdates
			if changed {
				s.g.loginEnabled = state.LoginEnabled
				s.g.loginError = state.LoginError
				s.g.clipboardUnavailable = state.ClipboardUnavailable
				s.g.shortcut = state.Shortcut
				s.g.updates = nextUpdates
			}
			s.g.mu.Unlock()
			if changed {
				s.invalidate()
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
func (s *desktopSession) startFailed() {
	s.showStartupFailure("无法启动应用。请检查数据目录和后台服务，然后重试。")
}

func (s *desktopSession) showStartupFailure(message string) {
	s.message = message
	if s.setup != nil {
		s.onboarding.EnterFailed()
	}
	s.invalidate()
}
func (s *desktopSession) restart(restartService bool, done func(error)) {
	if s.starting || s.runtime == nil {
		if done != nil {
			done(errors.New("desktop session is not ready to restart"))
		}
		return
	}
	command := "restart-gui"
	if restartService {
		command = "restart"
	}
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		ctx, cancel := context.WithTimeout(s.ctx, 12*time.Second)
		defer cancel()
		err := desktopprocess.Call(ctx, s.dir, desktopprocess.Helper, command, nil, nil)
		if done != nil && s.ctx.Err() == nil {
			done(err)
		}
	}()
}

func (s *desktopSession) dismissRemoteAnnouncement(id string) {
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		flow, err := setupflow.Open(s.dir)
		if err != nil {
			return
		}
		_ = flow.DismissAnnouncement(id)
	}()
}

func (s *desktopSession) confirmLightweightClose(dontAskAgain bool) {
	if dontAskAgain {
		if flow, err := setupflow.Open(s.dir); err == nil {
			_ = flow.DismissLightweightClosePrompt()
		}
	}
	if s.closeWindow != nil {
		s.closeWindow()
	}
}

func (s *desktopSession) stopServiceAndQuit(done func(error)) {
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		stopCtx, cancel := context.WithTimeout(s.ctx, 8*time.Second)
		defer cancel()
		inst, err := s.g.c.Service(stopCtx)
		if err == nil {
			err = s.g.c.StopService(stopCtx, inst.ID)
		} else if errors.Is(err, api.ErrNoDaemon) {
			err = nil
		}
		if err != nil {
			if done != nil && s.ctx.Err() == nil {
				done(err)
			}
			return
		}
		mygo.RunOnMain(func() {
			mygo.App.Quit()
		})
	}()
}

func (s *desktopSession) migrate() {
	if s.starting || s.runtime == nil {
		return
	}
	s.starting = true
	s.workers.Add(1)
	go func() {
		defer s.workers.Done()
		err := desktopprocess.Call(s.ctx, s.dir, desktopprocess.Helper, "pause-runtime", nil, nil)
		mygo.RunOnMain(func() {
			s.starting = false
			if s.closing {
				mygo.App.Quit()
				return
			}
			if err != nil {
				msg := "无法停止当前后台服务。请退出独立服务后重试迁移。"
				s.runtime.screen.ShowErrorToast(i18n.Translate(s.currentLanguage(), msg))
				s.invalidate()
				return
			}
			flow, flowErr := setupflow.Open(s.dir)
			if flowErr != nil {
				msg := "无法读取引导状态。请重试。"
				s.runtime.screen.ShowErrorToast(i18n.Translate(s.currentLanguage(), msg))
				s.invalidate()
				return
			}
			s.flow = flow
			s.runtime.screen.Close()
			s.runtime.cancel()
			s.runtime = nil
			s.showSetup(true)
		})
	}()
}

// requestQuit is used by both window close during setup and application quit.
func (s *desktopSession) requestQuit(e *mygo.QuitEvent) {
	if s.starting {
		e.PreventDefault()
		s.closing = true
		return
	}
	if s.setup != nil {
		s.setup.ClearPassphrase()
	}
	if s.onboarding != nil && !s.onboarding.RequestClose(func() { s.closing = false; mygo.App.Quit() }) {
		e.PreventDefault()
		s.closing = true
	}
}

func (s *desktopSession) close() {
	s.workers.Wait()
	if r := s.runtime; r != nil {
		r.screen.Close()
		r.cancel()
	}
}

func (s *desktopSession) navigate(action string) {
	s.pendingAction = action
	if s.runtime != nil {
		s.runtime.screen.OpenFromPanel(action)
		s.pendingAction = ""
	}
}

type resizableWindow interface {
	IsMaximized() bool
	IsFullScreen() bool
	Bounds() mygo.Rectangle
	ContentBounds() mygo.Rectangle
	SetContentBounds(mygo.Rectangle)
	SetContentSize(width, height int)
}

func resizeContentCentered(win *mygo.Window, width, height int) {
	if win == nil {
		return
	}
	resizeContentCenteredWith(win, width, height, displayWorkAreaFor)
}

func displayWorkAreaFor(outer mygo.Rectangle) mygo.Rectangle {
	if outer.Width > 0 && outer.Height > 0 {
		if wa := mygo.Screen.DisplayMatching(outer).WorkArea; wa.Width > 0 && wa.Height > 0 {
			return wa
		}
	}
	return mygo.Screen.PrimaryDisplay().WorkArea
}

func resizeContentCenteredWith(win resizableWindow, width, height int, workAreaFor func(mygo.Rectangle) mygo.Rectangle) {
	if win == nil || win.IsMaximized() || win.IsFullScreen() {
		return
	}
	content := win.ContentBounds()
	if content.Width == width && content.Height == height {
		return
	}
	if content.Width <= 0 || content.Height <= 0 {
		win.SetContentSize(width, height)
		return
	}
	outer := win.Bounds()
	var workArea mygo.Rectangle
	if workAreaFor != nil {
		workArea = workAreaFor(outer)
	}
	win.SetContentBounds(centeredContentBounds(outer, content, width, height, workArea))
}

// centeredContentBounds computes target content bounds of size (width, height)
// anchored on the window's current center, clamping the resulting outer frame
// inside workArea when available.
func centeredContentBounds(outer, content mygo.Rectangle, width, height int, workArea mygo.Rectangle) mygo.Rectangle {
	insetLeft := content.X - outer.X
	insetTop := content.Y - outer.Y
	insetRight := (outer.X + outer.Width) - (content.X + content.Width)
	insetBottom := (outer.Y + outer.Height) - (content.Y + content.Height)
	if outer.Width <= 0 || outer.Height <= 0 || insetLeft < 0 || insetTop < 0 || insetRight < 0 || insetBottom < 0 {
		insetLeft, insetTop, insetRight, insetBottom = 0, 0, 0, 0
	}

	target := mygo.Rectangle{
		X:      content.X + (content.Width-width)/2,
		Y:      content.Y + (content.Height-height)/2,
		Width:  width,
		Height: height,
	}

	if workArea.Width > 0 && workArea.Height > 0 {
		targetOuter := mygo.Rectangle{
			X:      target.X - insetLeft,
			Y:      target.Y - insetTop,
			Width:  width + insetLeft + insetRight,
			Height: height + insetTop + insetBottom,
		}
		targetOuter.X = max(min(targetOuter.X, workArea.X+workArea.Width-targetOuter.Width), workArea.X)
		targetOuter.Y = max(min(targetOuter.Y, workArea.Y+workArea.Height-targetOuter.Height), workArea.Y)
		target.X = targetOuter.X + insetLeft
		target.Y = targetOuter.Y + insetTop
	}

	return target
}
