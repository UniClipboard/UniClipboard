//go:build !linux

package helper

import "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/shortcuts"

func prepareShortcutPortal() func() { return nil }

func waylandDisplay() bool { return false }

func registerPortal(string, shortcuts.Spec, func(), func(string)) (func(), error) {
	return nil, errPortalDynamicShortcutsDisabled
}
