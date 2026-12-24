package desktopui

import (
	"unicode/utf8"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
)

// showWindow focuses the regular panel. A panel that keeps the target's focus
// receives keys from the platform while it is visible.
func (p *ProcessPanel) showWindow() {
	q := p.state
	if !q.keepFocus {
		p.window.Show()
		p.window.Focus()
		return
	}
	if q.stopKeys == nil {
		var err error
		q.stopKeys, err = p.host.Listen(func(key panelmodel.PanelKey) {
			if p.state == q && q.stopKeys != nil {
				q.routedKey(key)
			}
		})
		if err != nil {
			q.dismissBlur()
			return
		}
	}
	p.window.ShowInactive()
}

func (p *quickPanelState) stopRoutedKeys() {
	if p.stopKeys != nil {
		p.stopKeys()
		p.stopKeys = nil
	}
}

func (p *quickPanelState) routedKey(key panelmodel.PanelKey) {
	switch key.Name {
	case "dismiss":
		p.dismissBlur()
	case "escape":
		p.escape()
	case "enter":
		p.activatePanelSelection(key.Shift, false)
	case "up", "down":
		p.navigate(key.Name == "down")
	case "left", "right":
		p.stepPanelImageColumn(key.Name == "right")
	default:
		s := p.search()
		if key.Name == "backspace" {
			_, size := utf8.DecodeLastRuneInString(s.Buffer)
			s.Buffer = s.Buffer[:len(s.Buffer)-size]
		}
		s.Buffer += key.Text
		end := utf8.RuneCountInString(s.Buffer)
		s.Change(p.live.binding.read, end, end)
		s.Restore = true
		p.queryChanged()
	}
}

// ReplayOpening runs before the main loop dispatches live key callbacks.
func (p *ProcessPanel) ReplayOpening(keys []panelmodel.PanelKey) {
	q := p.state
	for _, k := range keys {
		if q == nil || q != p.state || q.stopKeys == nil {
			return
		}
		q.routedKey(k)
	}
}
