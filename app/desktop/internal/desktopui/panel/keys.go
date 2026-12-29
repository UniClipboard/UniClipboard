package panel

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"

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

func (p *View) stopRoutedKeys() {
	if p.stopKeys != nil {
		p.stopKeys()
		p.stopKeys = nil
	}
}

func (p *View) routedKey(key panelmodel.PanelKey) {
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
	p.loadShortcuts()
	if p.modal() {
		switch name {
		case "#":
			name, key.Shift = "3", true
		case "@":
			name, key.Shift = "2", true
		case "/", "?":
			name, key.Shift = "slash", name == "?"
		case ":", ";":
			name, key.Shift = "semicolon", name == ":"
		}
	}
	stroke := shortcutkey.ParseStroke(name)
	if key.Shift {
		stroke.Mods = ui.Shift
	}
	if stroke.Key != ui.KeyUnknown && p.dispatchShortcut(stroke) {
		p.update()
		return
	}
	if p.browsingMode() || p.menu != "" {
		return
	}
	if key.Name != "backspace" && key.Text == "" {
		return
	}
	s := p.search()
	if p.modal() {
		text := []rune(s.Buffer)
		start, end := min(s.Start, s.End), max(s.Start, s.End)
		if start < 0 || end > len(text) {
			return
		}
		if key.Name == "backspace" && start == end && start > 0 {
			start--
		}
		s.Buffer = string(text[:start]) + key.Text + string(text[end:])
		pos := start + utf8.RuneCountInString(key.Text)
		s.Change(p.live.binding.Browse, pos, pos)
		s.Restore = true
		p.queryChanged()
		return
	}
	if key.Name == "backspace" {
		_, size := utf8.DecodeLastRuneInString(s.Buffer)
		s.Buffer = s.Buffer[:len(s.Buffer)-size]
	}
	s.Buffer += key.Text
	end := utf8.RuneCountInString(s.Buffer)
	s.Change(p.live.binding.Browse, end, end)
	s.Restore = true
	p.queryChanged()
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
