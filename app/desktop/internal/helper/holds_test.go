package helper

import (
	"testing"

	host "github.com/uniclipboard/unic/app/desktop/internal/desktophost"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func TestPanelHoldRouting(t *testing.T) {
	for id, want := range map[string]host.PanelAction{
		desktopkeys.TogglePanel:          host.PanelToggle,
		desktopkeys.ShowFavorites:        host.PanelFavorites,
		desktopkeys.TogglePanelKeepFocus: "",
		desktopkeys.ShowMain:             "",
	} {
		var got host.PanelAction
		normal := 0
		g := globalShortcuts{panelHold: func(a host.PanelAction) { got = a }}
		g.holdHandler(id, func() { normal++ })()
		if got != want || (normal == 1) != (want == "") {
			t.Errorf("%s: got %q, normal calls %d", id, got, normal)
		}
	}
}
