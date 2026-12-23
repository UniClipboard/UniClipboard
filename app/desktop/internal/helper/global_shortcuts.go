package helper

import (
	"context"
	"errors"
	"runtime"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/shortcuts"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/observability"
)

var errPortalDynamicShortcutsDisabled = errors.New("dynamic global shortcuts disabled under Wayland portal")

type disabledShortcutRegistrar struct{}

func (disabledShortcutRegistrar) Register(string, func()) error {
	return errPortalDynamicShortcutsDisabled
}

func (disabledShortcutRegistrar) Unregister(string) {}

// The tray owns the OS registrations. All methods run on the main thread.
type globalShortcuts struct {
	listeningModifier string
	stopModifier      context.CancelFunc
	stopOpening       func()
	openingRoutes     []quickpanel.OpeningShortcut
	winVRuntimeReady  bool
	ctx               context.Context
	policy            shortcuts.Session
}

func (g *globalShortcuts) register(key string, spec shortcuts.Spec, press func(), bound func(string)) (func(), error) {
	if !g.policy.Portal {
		return registerGlobalKey(g.ctx, key, press)
	}
	accelerator := desktopkeys.Accelerator(key)
	options := mygo.GlobalShortcutOptions{ID: spec.ID, Description: spec.Description, OnKeys: bound}
	if err := mygo.GlobalShortcut.RegisterWith(accelerator, options, press); err != nil {
		return nil, err
	}
	return func() { mygo.GlobalShortcut.Unregister(accelerator) }, nil
}

func registerGlobalKey(ctx context.Context, key string, press func()) (func(), error) {
	if runtime.GOOS == "windows" && key == "super+v" {
		finish := observability.StartupPhase(ctx, "win_v_register")
		unregister, err := quickpanel.RegisterWinV(func() {
			observability.StartupStatus(ctx, "win_v_received", "succeeded", "")
		}, func() {
			observability.StartupStatus(ctx, "win_v_dispatched", "succeeded", "")
			press()
		})
		finish(err)
		return unregister, err
	}
	accelerator := desktopkeys.Accelerator(key)
	if err := mygo.GlobalShortcut.Register(accelerator, press); err != nil {
		return nil, err
	}
	return func() { mygo.GlobalShortcut.Unregister(accelerator) }, nil
}
