package helper

import (
	"context"
	"errors"
	"slices"
	"testing"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func TestGlobalShortcutsRegisterIndependentlyOnConflict(t *testing.T) {
	t.Parallel()

	stackAction := desktopkeys.Action{}
	for _, a := range desktopkeys.ActionsForPlatform() {
		if a.ID == desktopkeys.ToggleStack {
			stackAction = a
			break
		}
	}
	if len(stackAction.Defaults) == 0 {
		t.Fatal("expected ToggleStack default binding for platform")
	}
	stackNorm, err := desktopkeys.Normalize(stackAction.Defaults[0])
	if err != nil {
		t.Fatalf("normalize ToggleStack default: %v", err)
	}
	stackPhysical := desktopkeys.Physical(stackNorm)

	registered := map[string]bool{}
	panelTriggered := 0

	gs := globalShortcuts{
		ctx: context.Background(),
		register: func(_ context.Context, key string, _ func()) (func(), error) {
			if key == stackPhysical {
				return nil, errors.New("already registered by another app")
			}
			registered[key] = true
			return func() { delete(registered, key) }, nil
		},
	}

	desktop := config.Default().Desktop
	desktop.QuickPanelShortcut = "Ctrl+`"
	handlers := map[string]func(){
		desktopkeys.TogglePanel: func() { panelTriggered++ },
		desktopkeys.ToggleStack: func() {},
	}

	// Issue #2933: ToggleStack conflict must NOT block TogglePanel registration.
	res := gs.apply(desktop, false, handlers)
	if res.EffectiveQuickPanel != "Ctrl+`" {
		t.Fatalf("EffectiveQuickPanel = %q, want %q", res.EffectiveQuickPanel, "Ctrl+`")
	}
	wantConflicts := []host.ShortcutConflict{
		{ActionID: desktopkeys.ToggleStack, Binding: stackAction.Defaults[0]},
	}
	if !slices.Equal(res.Conflicts, wantConflicts) {
		t.Fatalf("Conflicts = %+v, want %+v", res.Conflicts, wantConflicts)
	}

	panelNorm, err := desktopkeys.Normalize("Ctrl+`")
	if err != nil {
		t.Fatalf("normalize panel shortcut: %v", err)
	}
	panelPhysical := desktopkeys.Physical(panelNorm)
	if !registered[panelPhysical] {
		t.Fatalf("expected Quick Panel shortcut %q to be registered", panelPhysical)
	}
	gs.press(panelPhysical)
	if panelTriggered != 1 {
		t.Fatalf("panelTriggered = %d, want 1", panelTriggered)
	}

	// Clearing the conflicting ToggleStack binding resolves the conflict.
	desktop.Shortcuts = map[string][]string{
		desktopkeys.ToggleStack: {},
	}
	res = gs.apply(desktop, false, handlers)
	if len(res.Conflicts) != 0 {
		t.Fatalf("Conflicts after clearing ToggleStack = %+v, want none", res.Conflicts)
	}
	if res.EffectiveQuickPanel != "Ctrl+`" {
		t.Fatalf("EffectiveQuickPanel after clearing ToggleStack = %q, want %q", res.EffectiveQuickPanel, "Ctrl+`")
	}

	// Pausing unregisters all global shortcuts and reports no conflicts.
	res = gs.apply(desktop, true, handlers)
	if res.EffectiveQuickPanel != "" || len(res.Conflicts) != 0 {
		t.Fatalf("paused result = %+v, want empty", res)
	}
	if len(registered) != 0 {
		t.Fatalf("registered keys after pause = %+v, want empty", registered)
	}
}

func TestGlobalShortcutsPartialMultiBindingConflict(t *testing.T) {
	t.Parallel()

	conflictNorm, err := desktopkeys.Normalize("ctrl+alt+k")
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	conflictPhysical := desktopkeys.Physical(conflictNorm)

	gs := globalShortcuts{
		ctx: context.Background(),
		register: func(_ context.Context, key string, _ func()) (func(), error) {
			if key == conflictPhysical {
				return nil, errors.New("occupied")
			}
			return func() {}, nil
		},
	}

	desktop := config.Default().Desktop
	desktop.Shortcuts = map[string][]string{
		desktopkeys.TogglePanel: {"ctrl+alt+v", "ctrl+alt+k"},
		desktopkeys.ToggleStack: {},
	}
	res := gs.apply(desktop, false, map[string]func(){
		desktopkeys.TogglePanel: func() {},
	})
	if res.EffectiveQuickPanel != "ctrl+alt+v" {
		t.Fatalf("EffectiveQuickPanel = %q, want %q", res.EffectiveQuickPanel, "ctrl+alt+v")
	}
	wantConflicts := []host.ShortcutConflict{
		{ActionID: desktopkeys.TogglePanel, Binding: "ctrl+alt+k"},
	}
	if !slices.Equal(res.Conflicts, wantConflicts) {
		t.Fatalf("Conflicts = %+v, want %+v", res.Conflicts, wantConflicts)
	}
}

func TestGlobalShortcutsPortalStableIDsDescriptionsAndRebindOrder(t *testing.T) {
	t.Parallel()

	activeByID := map[string]string{}
	registeredSpecs := map[string]portalShortcutSpec{}
	var ops []string

	gs := globalShortcuts{
		ctx:    context.Background(),
		portal: true,
		preferredLanguages: func() []string {
			return []string{"en-US"}
		},
		registerPortal: func(_ context.Context, key string, spec portalShortcutSpec, _ func()) (func(), error) {
			if prev, exists := activeByID[spec.id]; exists {
				return nil, errors.New("duplicate portal shortcut id " + spec.id + " already held by " + prev)
			}
			activeByID[spec.id] = key
			registeredSpecs[key] = spec
			ops = append(ops, "reg:"+spec.id+"="+key)
			return func() {
				delete(activeByID, spec.id)
				delete(registeredSpecs, key)
				ops = append(ops, "unreg:"+spec.id+"="+key)
			}, nil
		},
	}

	desktop := config.Default().Desktop
	desktop.Language = "en"
	desktop.Shortcuts = map[string][]string{
		desktopkeys.TogglePanel: {"ctrl+alt+v", "ctrl+alt+k"},
		desktopkeys.ToggleStack: {"ctrl+alt+c"},
	}
	handlers := map[string]func(){
		desktopkeys.TogglePanel: func() {},
		desktopkeys.ToggleStack: func() {},
	}

	gs.apply(desktop, false, handlers)

	if got := registeredSpecs["ctrl+alt+v"]; got.id != desktopkeys.TogglePanel || got.description != "Open quick panel" {
		t.Fatalf("TogglePanel primary spec = %+v, want id=%q desc=%q", got, desktopkeys.TogglePanel, "Open quick panel")
	}
	if got := registeredSpecs["ctrl+alt+k"]; got.id != desktopkeys.TogglePanel+".2" || got.description != "Open quick panel" {
		t.Fatalf("TogglePanel secondary spec = %+v, want id=%q desc=%q", got, desktopkeys.TogglePanel+".2", "Open quick panel")
	}
	if got := registeredSpecs["ctrl+alt+c"]; got.id != desktopkeys.ToggleStack || got.description != "Floating Collect / Paste in Order" {
		t.Fatalf("ToggleStack spec = %+v, want id=%q desc=%q", got, desktopkeys.ToggleStack, "Floating Collect / Paste in Order")
	}

	// Rebinding TogglePanel from ctrl+alt+v to ctrl+alt+q must unregister the
	// old key before registering the new key so the stable portal ID does not
	// collide during native registration.
	ops = nil
	desktop.Shortcuts = map[string][]string{
		desktopkeys.TogglePanel: {"ctrl+alt+q"},
		desktopkeys.ToggleStack: {"ctrl+alt+c"},
	}
	res := gs.apply(desktop, false, handlers)
	if len(res.Conflicts) != 0 {
		t.Fatalf("Conflicts after rebind = %+v, want none", res.Conflicts)
	}
	if activeByID[desktopkeys.TogglePanel] != "ctrl+alt+q" {
		t.Fatalf("TogglePanel active key = %q, want %q", activeByID[desktopkeys.TogglePanel], "ctrl+alt+q")
	}
	if activeByID[desktopkeys.ToggleStack] != "ctrl+alt+c" {
		t.Fatalf("ToggleStack active key = %q, want %q", activeByID[desktopkeys.ToggleStack], "ctrl+alt+c")
	}
	unregIdx := slices.Index(ops, "unreg:"+desktopkeys.TogglePanel+"=ctrl+alt+v")
	regIdx := slices.Index(ops, "reg:"+desktopkeys.TogglePanel+"=ctrl+alt+q")
	if unregIdx < 0 || regIdx < 0 || unregIdx >= regIdx {
		t.Fatalf("expected unregister before re-register for same stable ID, ops=%v", ops)
	}

	// Changing language alone must not churn existing portal registrations.
	ops = nil
	desktop.Language = "zh-CN"
	gs.apply(desktop, false, handlers)
	if len(ops) != 0 {
		t.Fatalf("expected zero portal re-registrations on language change, got ops=%v", ops)
	}
}

func TestDisabledShortcutRegistrarRejectsDynamicRegistration(t *testing.T) {
	t.Parallel()

	var reg disabledShortcutRegistrar
	if err := reg.Register("Ctrl+Alt+Shift+V", func() {}); !errors.Is(err, errPortalDynamicShortcutsDisabled) {
		t.Fatalf("Register error = %v, want %v", err, errPortalDynamicShortcutsDisabled)
	}
	reg.Unregister("Ctrl+Alt+Shift+V")
}
