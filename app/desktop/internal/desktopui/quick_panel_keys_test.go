package desktopui

import (
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/panelhost"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

func TestKeepFocusPanelSearchesAndPastes(t *testing.T) {
	board := &stubQuickPanelClipboard{}
	dispatch := make(chan func(), 1)
	p := &quickPanelState{queue: fixtureQueue(), visible: true, keepFocus: true, hovered: -1, live: &quickLive{history: &historyView{live: newStaticLiveState()}}}
	native := &panelhost.Host{Platform: &stubQuickPanelPlatform{}}
	native.SetKeepFocus(true)
	native.Prepare(quickpanel.Target{ID: 1}, "")
	p.live.system = quickpanel.New(quickpanel.Options{
		Context: t.Context(), Clipboard: board,
		// The stub never owns the foreground, as when the target keeps focus.
		Platform: native,
		Visible:  func(v bool) { p.visible = v },
		Dispatch: func(fn func()) { dispatch <- fn },
	})
	p.live.system.Open()

	p.routedKey(quickpanel.PanelKey{Text: "é"})
	p.routedKey(quickpanel.PanelKey{Text: "x"})
	p.routedKey(quickpanel.PanelKey{Name: "backspace"})
	if p.search().buffer != "é" || p.search().end != 1 || p.queryDue.IsZero() {
		t.Fatalf("query = %q, end = %d", p.search().buffer, p.search().end)
	}
	p.routedKey(quickpanel.PanelKey{Name: "escape"})
	if p.search().buffer != "" || !p.visible {
		t.Fatal("first Escape must only clear the search")
	}

	p.queryDue = time.Time{} // The search has settled.
	p.rows = []qpEntry{{id: "one"}, {id: "two"}}
	p.routedKey(quickpanel.PanelKey{Name: "down"})
	p.routedKey(quickpanel.PanelKey{Name: "enter"})
	select {
	case fn := <-dispatch:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("Enter did not apply the clipboard")
	}
	if id, _ := fixtureClipboardResult(board); id != "two" || p.visible || !p.live.system.(*quickpanel.Controller).Sent {
		t.Fatalf("pasted %q, visible = %v, sent = %v", id, p.visible, p.live.system.(*quickpanel.Controller).Sent)
	}
}
