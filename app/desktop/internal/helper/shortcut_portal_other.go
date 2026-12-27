//go:build !linux

package helper

func prepareShortcutPortal() func() { return nil }

func waylandDisplay() bool { return false }

func registerPortal(string, portalShortcutSpec, func(), func(string)) (func(), error) {
	return nil, errPortalDynamicShortcutsDisabled
}
