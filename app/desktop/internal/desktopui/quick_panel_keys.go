package desktopui

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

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
	if key.Name == "dismiss" {
		p.dismissBlur()
		return
	}
	// The Windows listener leaves Ctrl, Alt and Win combinations with the target.
	name := key.Name
	switch name {
	case "up", "down", "left", "right":
		name = "arrow" + name
	case "":
		name = strings.ToLower(key.Text)
		if name == " " {
			name = "space"
		}
	}
	stroke := parseStroke(name)
	if key.Shift {
		stroke.mods = ui.Shift
	}
	if stroke.key != ui.KeyUnknown && p.dispatchShortcut(stroke) {
		p.update()
		return
	}
	if key.Name != "backspace" && key.Text == "" {
		return
	}
	s := p.search()
	if key.Name == "backspace" {
		_, size := utf8.DecodeLastRuneInString(s.buffer)
		s.buffer = s.buffer[:len(s.buffer)-size]
	}
	s.buffer += key.Text
	end := utf8.RuneCountInString(s.buffer)
	s.change(p.live.d, end, end)
	s.restore = true
	p.queryChanged()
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
