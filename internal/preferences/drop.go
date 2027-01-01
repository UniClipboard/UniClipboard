package preferences

import "slices"

// DesktopDrop is independent of the clipboard panel's keyboard-only bindings.
// A session that cannot observe drags must preserve the saved preference.
type DesktopDrop struct {
	ShakeStrength string `toml:"shake_strength" json:"shake_strength"`
	DisableShake  bool   `toml:"disable_shake" json:"disable_shake"`
	DisableHold   bool   `toml:"disable_hold" json:"disable_hold"`
	Enabled       bool   `toml:"enabled" json:"enabled"`
	Key           string `toml:"key" json:"key"`
	HoldMS        int    `toml:"hold_ms" json:"hold_ms"`
}

func DropKeys() []string { return []string{"alt", "shift", "ctrl"} }

func DropDurations() []int { return []int{500, 750, 1000, 1500} }

func (d DesktopDrop) Valid() bool {
	return (d.ShakeStrength == "light" || d.ShakeStrength == "medium" || d.ShakeStrength == "strong") &&
		slices.Contains(DropKeys(), d.Key) && slices.Contains(DropDurations(), d.HoldMS)
}

func DropSupported(goos string, wayland bool) bool {
	return goos == "windows" || goos == "darwin" || (goos == "linux" && !wayland)
}
