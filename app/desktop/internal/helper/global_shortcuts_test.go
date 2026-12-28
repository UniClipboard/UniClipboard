package helper

import (
	"errors"
	"testing"
)

func TestDisabledShortcutRegistrarRejectsDynamicRegistration(t *testing.T) {
	t.Parallel()

	var reg disabledShortcutRegistrar
	if err := reg.Register("Ctrl+Alt+Shift+V", func() {}); !errors.Is(err, errPortalDynamicShortcutsDisabled) {
		t.Fatalf("Register error = %v, want %v", err, errPortalDynamicShortcutsDisabled)
	}
	reg.Unregister("Ctrl+Alt+Shift+V")
}
