package main

import (
	"context"
	"errors"
	"slices"
	"testing"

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
	wantConflicts := []shortcutConflict{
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
	wantConflicts := []shortcutConflict{
		{ActionID: desktopkeys.TogglePanel, Binding: "ctrl+alt+k"},
	}
	if !slices.Equal(res.Conflicts, wantConflicts) {
		t.Fatalf("Conflicts = %+v, want %+v", res.Conflicts, wantConflicts)
	}
}
