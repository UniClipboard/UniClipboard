package desktopui

import (
	"unicode/utf8"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

// SetKeepFocus selects whether the next opened panel leaves keyboard focus with the target.
func (p *ProcessPanel) SetKeepFocus(on bool) { p.native.keepFocus = on }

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
		err := quickpanel.ErrUnsupported
		if keys, ok := p.native.Platform.(quickpanel.KeyListener); ok {
			q.stopKeys, err = keys.ListenKeys(p.native.target, func(key quickpanel.PanelKey) {
				mygo.RunOnMain(func() {
					if p.state == q && q.stopKeys != nil {
						q.routedKey(key)
					}
				})
			})
		}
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

func (p *quickPanelState) routedKey(key quickpanel.PanelKey) {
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
			_, size := utf8.DecodeLastRuneInString(s.buffer)
			s.buffer = s.buffer[:len(s.buffer)-size]
		}
		s.buffer += key.Text
		end := utf8.RuneCountInString(s.buffer)
		s.change(p.live.history, end, end)
		s.restore = true
		p.queryChanged()
	}
}

// ReplayOpening runs before the main loop dispatches live key callbacks.
func (p *ProcessPanel) ReplayOpening(keys []quickpanel.PanelKey) {
	q := p.state
	for _, k := range keys {
		if q == nil || q != p.state || q.stopKeys == nil {
			return
		}
		q.routedKey(k)
	}
}
