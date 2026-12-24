package desktopui

import (
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

// Only mounted controls subscribe. The serial owner delivers data even when
// the corresponding workspace has no controls, for example during prewarm.
type viewSignals struct {
	shell, dialogs, history, peers, settings, plugins, audit renderSignal
	appearance                                               *ui.Signal[appearance]
}

type appearance struct {
	system, dark bool
	language     string
	colors       *boardui.ColorTheme
	scale        float32
}

func (d *viewState) appearance() appearance {
	return appearance{d.theme == "system", d.theme == "dark", d.currentLanguage(), d.colors, zoomScale(d.zoomStep)}
}

type renderSignal struct{ change *ui.Signal[uint64] }

func (s *renderSignal) signal() *ui.Signal[uint64] {
	if s.change == nil {
		s.change = ui.NewSignal(uint64(0))
	}
	return s.change
}

func (s *renderSignal) publish() {
	if s.change != nil {
		s.change.Set(s.change.Peek() + 1)
	}
}

func (d *viewState) publishView() {
	d.publishViewState()
	u := &d.updates
	if u.appearance != nil {
		u.appearance.Set(d.appearance())
	}
	u.shell.publish()
	u.dialogs.publish()
	switch d.page {
	case "settings":
		u.settings.publish()
	case "devices":
		u.peers.publish()
	case "plugins":
		u.plugins.publish()
	case "audit":
		u.audit.publish()
	default:
		u.history.publish()
	}
}

// PublishHostState refreshes bindings after the host changes OS or service state.
// Call it on the window thread.
func (s *Desktop) PublishHostState() {
	s.d.publishView()
}
