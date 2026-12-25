package history

import (
	"testing"
)

func TestHistoryLeaveClosesTransientOverlays(t *testing.T) {
	d := historyFixture(t, nil)
	d.dockPickerOpen = true
	d.historySendMenu = true
	d.historyActionsMenu = true
	d.quickLook = true
	d.Leave()
	if d.dockPickerOpen || d.historySendMenu || d.historyActionsMenu || d.quickLook {
		t.Fatalf("expected history transient overlays cleared: picker=%v send=%v actions=%v ql=%v",
			d.dockPickerOpen, d.historySendMenu, d.historyActionsMenu, d.quickLook)
	}
}
