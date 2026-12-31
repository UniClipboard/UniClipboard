package helper

import (
	"context"
	"os"
	"runtime"
	"slices"
	"strings"

	shortcutpolicy "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/shortcuts"
	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopprocess"
	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
	"github.com/uniclipboard/unic/app/desktop/internal/waylandbinds"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/internal/observability"
)

// bindShortcuts owns the native registrations from app readiness through quit.
// All registration state, including changes from portal replies, lives on the main thread.
func (r *trayRuntime) bindShortcuts(nativePlatform quickpanel.Platform) func() {
	ctx := r.ctx
	wayland := waylandDisplay()
	if wayland {
		// Under the Wayland GlobalShortcuts portal, dynamic register/unregister
		// cycles recreate the portal session and reopen desktop confirmation
		// dialogs. Keep Cue pointer/command triggers and fall Floating Stack
		// back to its clickable control bar instead.
		r.cue.SetGlobalShortcutsDisabled(true)
		r.stack.SetRegistrar(disabledShortcutRegistrar{})
	}
	shortcuts := globalShortcuts{ctx: ctx}
	shortcuts.policy = shortcutpolicy.Session{
		Portal:             wayland,
		PreferredLanguages: resident.PreferredLanguages,
		Register:           shortcuts.register,
		RegisterHold:       shortcuts.registerHold,
	}
	shortcuts.holdSource, _ = nativePlatform.(holdSource)
	if runtime.GOOS == "windows" {
		shortcuts.panelHold = func(action host.PanelAction) {
			host.NativeAsync(func(ctx context.Context) error {
				return r.openPanelActionTrigger(ctx, action, host.PanelHoldTrigger)
			})
		}
	}
	if display, ok := nativePlatform.(interface {
		OpenHoldSurface() *quickpanel.HoldSurface
	}); ok {
		shortcuts.holdRing = &holdRing{onMain: resident.OnMain, open: display.OpenHoldSurface}
	}
	shortcutHandlers := r.shortcutHandlers()
	r.shortcut = func(retry bool) host.ShortcutStatus {
		done := make(chan host.ShortcutStatus, 1)
		resident.OnMain(func() {
			done <- r.refreshShortcuts(&shortcuts, nativePlatform, shortcutHandlers, wayland, retry)
		})
		select {
		case state := <-done:
			return state
		case <-ctx.Done():
			return host.ShortcutStatus{}
		}
	}
	return func() {
		shortcuts.drop.stop()
		if shortcuts.stopModifier != nil {
			shortcuts.stopModifier()
		}
		if shortcuts.stopOpening != nil {
			shortcuts.stopOpening()
		}
		_ = shortcuts.policy.Apply(config.Desktop{}, true, nil)
		if shortcuts.holdRing != nil {
			shortcuts.holdRing.hide()
		}
	}
}

func (r *trayRuntime) shortcutHandlers() map[string]func() {
	return map[string]func(){
		desktopkeys.TogglePanel: func() { host.NativeAsync(r.togglePanel) },
		desktopkeys.TogglePanelKeepFocus: func() {
			token := r.openingKeys.Claim()
			host.NativeAsync(func(ctx context.Context) error {
				defer r.openingKeys.Cancel(token)
				return r.openPanelWithOpening(ctx, host.PanelKeepFocus, "hotkey", token)
			})
		},
		desktopkeys.ShowMain: showDesktop,
		desktopkeys.ShowFavorites: func() {
			host.NativeAsync(func(ctx context.Context) error { return r.openPanelFiltered(ctx, true) })
		},
		desktopkeys.ToggleStack: func() {
			go func() { _ = r.stack.ToggleEmpty(r.ctx) }()
		},
	}
}

func (r *trayRuntime) refreshShortcuts(shortcuts *globalShortcuts, nativePlatform quickpanel.Platform, handlers map[string]func(), wayland, retry bool) host.ShortcutStatus {
	desktop := r.settings.Current().Desktop
	requested := desktop.QuickPanelShortcutForPlatform()
	if values, ok := desktop.Shortcuts[desktopkeys.TogglePanel]; ok {
		requested = strings.Join(values, " / ")
	}
	r.mu.Lock()
	paused := r.paused
	runtimeReady := r.state.Ready
	r.mu.Unlock()
	message := ""
	shortcuts.bindDrop(desktop.Drop, paused || wayland, func() {
		host.NativeAsync(func(ctx context.Context) error {
			return r.openPanelActionTrigger(ctx, host.PanelDrop, host.PanelHoldTrigger)
		})
	})
	modifier := desktop.QuickPanelDoubleTap
	if paused {
		modifier = ""
	}
	if !shortcuts.listenForModifier(nativePlatform, modifier, retry, func() {
		host.NativeAsync(func(ctx context.Context) error {
			return r.openPanelActionTrigger(ctx, host.PanelToggle, "double_tap")
		})
	}) {
		message = "无法启用双击修饰键。请检查系统权限或会话类型后重试。"
	}
	shortcuts.policy.OnBound = nil
	if retry {
		shortcuts.policy.RetryUnbound()
	}
	hadWinV := shortcuts.policy.Registered("super+v")
	res := shortcuts.policy.Apply(desktop, paused, handlers)
	if err := shortcuts.watchOpening(&r.openingKeys, retry); err != nil {
		message = "无法启用快捷面板按键保护。"
	}
	if !paused {
		if err := shortcuts.refreshWinV(hadWinV, retry, runtimeReady); err != nil {
			message = "无法重新注册 Win+V。请重试。"
			res.Conflicts = shortcuts.policy.WinVConflicts(res.Conflicts)
		}
		shortcuts.winVRuntimeReady = shortcuts.winVRuntimeReady || runtimeReady
		if waylandbinds.IsWaylandSession(runtime.GOOS, wayland, os.Getenv) {
			syncWaylandBindings(desktop)
		}
	}
	publish := func(result shortcutpolicy.Result) host.ShortcutStatus {
		state := host.ShortcutStatus{Requested: requested, Effective: result.EffectiveQuickPanel, Error: message, Conflicts: result.Conflicts}
		if state.Error == "" && len(state.Conflicts) > 0 {
			if shortcuts.policy.Portal {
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
	if shortcuts.policy.Portal {
		shortcuts.policy.OnBound = func(result shortcutpolicy.Result) { publish(result) }
	}
	return publish(res)
}

func (g *globalShortcuts) watchOpening(keys *quickpanel.OpeningKeys, retry bool) error {
	var routes []quickpanel.OpeningShortcut
	for first, second := range g.policy.OpeningKeys {
		routes = append(routes, quickpanel.OpeningShortcut{First: nativekey.Physical(first), Second: nativekey.Physical(second)})
	}
	if !retry && slices.Equal(routes, g.openingRoutes) {
		return nil
	}
	if g.stopOpening != nil {
		g.stopOpening()
		g.stopOpening, g.openingRoutes = nil, nil
	}
	if len(routes) == 0 {
		return nil
	}
	stop, err := keys.Watch(routes)
	if err != nil {
		return err
	}
	g.stopOpening, g.openingRoutes = stop, routes
	return nil
}

func (g *globalShortcuts) listenForModifier(platform quickpanel.Platform, modifier string, retry bool, trigger func()) bool {
	if modifier == g.listeningModifier && (!retry || modifier == "") {
		return true
	}
	if g.stopModifier != nil {
		g.stopModifier()
		g.stopModifier = nil
	}
	g.listeningModifier = ""
	if modifier == "" {
		return true
	}
	ctx, cancel := context.WithCancel(g.ctx)
	if !quickpanel.WatchModifier(ctx, platform, modifier, trigger) {
		cancel()
		return false
	}
	g.stopModifier, g.listeningModifier = cancel, modifier
	return true
}

func (g *globalShortcuts) refreshWinV(hadWinV, retry, runtimeReady bool) error {
	if runtime.GOOS != "windows" || !hadWinV || !g.policy.Registered("super+v") || (!retry && (!runtimeReady || g.winVRuntimeReady)) {
		return nil
	}
	phase := "win_v_refresh_startup"
	if retry {
		phase = "win_v_refresh_retry"
	}
	finish := observability.StartupPhase(g.ctx, phase)
	err := quickpanel.RefreshWinV()
	finish(err)
	return err
}

func syncWaylandBindings(desktop config.Desktop) {
	comp := waylandbinds.DetectCompositor(os.Getenv)
	if !waylandbinds.SupportsInclude(comp) {
		return
	}
	go func() {
		launcher, err := desktopprocess.Executable(desktopprocess.QuickPanel)
		if err != nil {
			return
		}
		spec := waylandbinds.DefaultCommandSpec()
		spec.Executable = launcher
		_, _, _ = waylandbinds.SyncForDesktop(desktop, comp, spec, waylandbinds.DefaultConfigDir())
	}()
}
