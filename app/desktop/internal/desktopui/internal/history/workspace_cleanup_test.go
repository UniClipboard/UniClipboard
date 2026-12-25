package history

import "testing"

func TestHistoryLeaveClosesTransientOverlays(t *testing.T) {
	d := historyFixture(t, nil)
	d.dockPickerOpen = true
	d.quickLook = true
	d.Leave()
	if d.dockPickerOpen || d.quickLook {
		t.Fatalf("expected history transient overlays cleared: picker=%v ql=%v",
			d.dockPickerOpen, d.quickLook)
	}
}
