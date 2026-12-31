package panel

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

// Created only for opt-in layouts. Keep the opening snapshot across mode changes.
type panelLayout struct {
	config   preferences.Desktop
	mode     string
	help     bool
	compiled map[string]compiledMode
}

type compiledMode struct {
	bindings []shortcutkey.Command
	hints    map[string]string
}

func (p *View) mode() string {
	if p.layout == nil {
		return desktopkeys.Default
	}
	return p.layout.mode
}

func (p *View) modal() bool        { return p.layout != nil && p.layout.mode != desktopkeys.Default }
func (p *View) browsingMode() bool { return p.modal() && p.layout.mode != desktopkeys.Insert }
func (p *View) browseMode() string {
	if p.inMultiSelect() {
		return desktopkeys.Visual
	}
	return desktopkeys.Normal
}

func (p *View) layoutActions() []desktopkeys.Action {
	actions := desktopkeys.LayoutActions(p.layout.config, p.mode())
	return append(actions, desktopkeys.Action{Scope: desktopkeys.Global, ID: desktopkeys.TogglePanel})
}

func (p *View) setMode(mode string) {
	if !p.modal() || p.mode() == mode {
		return
	}
	l := p.layout
	if l.compiled == nil {
		l.compiled = make(map[string]compiledMode, 3)
	}
	l.compiled[l.mode] = compiledMode{p.bindings, p.hints}
	l.mode = mode
	p.keySequence = shortcutkey.Sequence{}
	if cached, ok := l.compiled[mode]; ok {
		p.bindings, p.hints = cached.bindings, cached.hints
	} else {
		p.bindings = nil
		p.hints = make(map[string]string)
		p.compileBindings(p.layoutActions(), l.config)
	}
	p.update()
}

func (p *View) modeAction(id string) bool {
	switch id {
	case desktopkeys.PanelCancelInput:
		if p.search().Start != p.search().End {
			return false
		}
		p.escape()
	case desktopkeys.PanelEraseWord, desktopkeys.PanelEraseStart:
		p.eraseInput(id == desktopkeys.PanelEraseWord)
	case desktopkeys.PanelTag, desktopkeys.PanelDevice:
		s := p.search()
		if s.Buffer != "" && !strings.HasSuffix(s.Buffer, " ") {
			s.Buffer += " "
		}
		if id == desktopkeys.PanelTag {
			s.Buffer += "#"
		} else {
			s.Buffer += "@"
		}
		end := utf8.RuneCountInString(s.Buffer)
		s.Change(p.live.binding.Browse, end, end)
		s.Restore = true
		p.queryChanged()
		p.setMode(desktopkeys.Insert)
	case desktopkeys.PanelInsert, desktopkeys.PanelAppend, desktopkeys.PanelStart, desktopkeys.PanelChange:
		s := p.search()
		switch id {
		case desktopkeys.PanelAppend:
			s.Start = utf8.RuneCountInString(s.Buffer)
			s.End = s.Start
		case desktopkeys.PanelStart:
			s.Start, s.End = 0, 0
		case desktopkeys.PanelChange:
			s.Buffer = ""
			s.Change(p.live.binding.Browse, 0, 0)
			p.queryChanged()
		}
		s.Restore = true
		p.setMode(desktopkeys.Insert)
	case desktopkeys.PanelVisual:
		if len(p.Suggestions()) == 0 {
			p.enterMultiSelect()
			if e := p.active(); e != nil {
				p.addMultiEntry(*e)
			}
		}
	case desktopkeys.PanelHalfDown, desktopkeys.PanelHalfUp:
		if len(p.rows) > 0 && len(p.Suggestions()) == 0 {
			p.listBrowsing = true
			p.SelectRow(p.selected + p.verticalListStep(id == desktopkeys.PanelHalfDown, 4, 3))
		}
	case desktopkeys.PanelReverse:
		p.reverseMultiSelect()
	case desktopkeys.PanelAll:
		start, count := 0, 9
		if p.showsImageGrid() {
			start = p.gridTop * 3
			count = p.imageGridVisibleRows() * 3
		}
		for i := start; i < min(len(p.rows), start+count); i++ {
			p.addMultiEntry(p.rows[i])
		}
		p.update()
	case desktopkeys.PanelHelp:
		p.layout.help = true
	default:
		return false
	}
	return true
}

func (p *View) eraseInput(word bool) {
	s := p.search()
	text := []rune(s.Buffer)
	start, end := min(s.Start, s.End), max(s.Start, s.End)
	if start < 0 || end > len(text) {
		return
	}
	if start == end {
		if word {
			for start > 0 && unicode.IsSpace(text[start-1]) {
				start--
			}
			for start > 0 && !unicode.IsSpace(text[start-1]) {
				start--
			}
		} else {
			start = 0
		}
	}
	s.Buffer = string(append(text[:start], text[end:]...))
	s.Change(p.live.binding.Browse, start, start)
	s.Restore = true
	p.queryChanged()
}
