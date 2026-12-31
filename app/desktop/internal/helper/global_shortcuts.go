package helper

import (
	"context"
	"errors"
	"runtime"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/shortcuts"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/app/desktop/internal/resident"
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
	holdSource holdSource
	panelHold  func(host.PanelAction)
	holdRing   *holdRing
	drop       dropGesture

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
	return registerPortal(key, spec, press, bound)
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
	if err := resident.Keys.Register(key, press); err != nil {
		return nil, err
	}
	return func() { resident.Keys.Unregister(key) }, nil
}
