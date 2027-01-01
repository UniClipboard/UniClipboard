package quickpanel

import "testing"

func TestDropModifierSides(t *testing.T) {
	var m modifierMask
	if !m.update(1, true) || !m.update(2, true) || !m.update(2, true) || !m.update(1, false) || m.update(2, false) {
		t.Fatal("logical modifier must remain held until both sides are up")
	}
}

func TestDropExplorerCapture(t *testing.T) {
	var drag dropDrag
	for _, step := range []struct {
		event, hwnd uintptr
		class       string
		active      bool
	}{
		{8, 1, "DirectUIHWND", false},
		{9, 1, "", false},
		{8, 2, "DeskflowDesk", false},
		{8, 0, "CLIPBRDWNDCLASS", false},
		{8, 3, "CLIPBRDWNDCLASS", true},
		{9, 2, "", true},
		{9, 3, "", false},
		{14, 0, "", true},
		{8, 3, "CLIPBRDWNDCLASS", true},
		{9, 3, "", true},
		{15, 0, "", false},
		{8, 3, "CLIPBRDWNDCLASS", true},
		{14, 0, "", true},
		{15, 0, "", false},
	} {
		drag.observe(step.event, step.hwnd, step.class)
		if drag.active() != step.active {
			t.Fatalf("after %+v got %+v", step, drag)
		}
	}
}
