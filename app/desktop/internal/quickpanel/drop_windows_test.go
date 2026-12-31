package quickpanel

import "testing"

func TestDropModifierSides(t *testing.T) {
	var m modifierMask
	if !m.update(1, true) || !m.update(2, true) || !m.update(2, true) || !m.update(1, false) || m.update(2, false) {
		t.Fatal("logical modifier must remain held until both sides are up")
	}
}
