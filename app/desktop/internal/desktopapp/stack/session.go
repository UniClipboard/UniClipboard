package stack

import (
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// WaitForShortcuts keeps the overlay hidden until the cursor mode can be
// selected without flashing the control bar. Cue suppression starts immediately.
func WaitForShortcuts(s model.Snapshot) bool {
	return s.ShortcutsPending && s.DisplayModePref != config.StackDisplayCue
}

// SelectDisplayMode returns DisplayControlBar when the user explicitly selects
// the fixed bottom Cue mode ("cue"), or when session shortcuts are unavailable
// (including Wayland first version), cursor coordinates cannot be read, or the
// platform cannot position floating windows explicitly.
func SelectDisplayMode(snap model.Snapshot, hasCursor, canPosition bool) model.DisplayMode {
	if snap.DisplayModePref == config.StackDisplayCue {
		return model.DisplayControlBar
	}
	if !snap.ShortcutsActive || !hasCursor || !canPosition {
		return model.DisplayControlBar
	}
	return model.DisplayCursorStack
}
