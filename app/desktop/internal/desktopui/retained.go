package desktopui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/frame"
)

// Only mounted controls subscribe. The serial owner delivers data even when
// the corresponding workspace has no controls, for example during prewarm.
type viewSignals struct {
	shell, dialogs frame.Revision
	appearance     *ui.Signal[appearance]
}

type appearance struct {
	system, dark bool
	language     string
	colors       *boardui.ColorTheme
	scale        float32
}

func (d *viewState) appearance() appearance {
	return appearance{d.theme == "system", d.theme == "dark", d.live.Browse.CurrentLanguage(), d.colors, desktopkit.ZoomScale(d.zoomStep)}
}

func (d *viewState) publishView() {
	d.publishViewState()
	u := &d.updates
	if u.appearance != nil {
		u.appearance.Set(d.appearance())
	}
	u.shell.Publish()
	u.dialogs.Publish()
	d.history.PublishDialogs()
	d.peers.PublishSheet()
	switch d.page {
	case "settings":
		d.settings.Publish()
	case "devices":
		d.peers.Publish()
	case "plugins":
		d.plugins.Publish()
	case "audit":
		d.audit.Publish()
	default:
		d.history.Publish()
	}
}

// PublishHostState refreshes bindings after the host changes OS or service state.
// Call it on the window thread.
func (s *Desktop) PublishHostState() {
	s.d.publishView()
}
