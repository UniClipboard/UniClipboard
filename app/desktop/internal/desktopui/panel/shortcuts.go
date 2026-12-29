package panel

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

var panelKeyLabels = strings.NewReplacer("Shift+", "⇧", "Enter", "⏎", "Escape", "Esc", "Backspace", "⌫", "Tab", "⇥")

// Each opening owns one settings snapshot. Compile its commands and keycaps together.
func (p *View) loadShortcuts() {
	if p.hints != nil {
		return
	}
	p.hints = make(map[string]string)
	cfg := p.live.binding.Settings.View().Config.Desktop
	actions := desktopkeys.ActionsForPlatform()
	if desktopkeys.LayoutID(cfg) != desktopkeys.Default {
		p.layout = &panelLayout{config: cfg, mode: desktopkeys.LayoutModes(cfg)[0]}
		if p.inMultiSelect() && p.modal() {
			p.layout.mode = desktopkeys.Visual
		}
		actions = p.layoutActions()
	} else {
		cfg.Shortcuts = desktopkeys.ResolvePanelDefaults(cfg.Shortcuts)
	}
	p.compileBindings(actions, cfg)
}

func (p *View) compileBindings(actions []desktopkeys.Action, cfg preferences.Desktop) {
	for _, a := range actions {
		if a.Scope != desktopkeys.Panel && a.ID != desktopkeys.TogglePanel {
			continue
		}
		if a.ID == desktopkeys.TogglePanel {
			keys := keycap.PanelBindings(&cfg)
			labels := make([]string, len(keys))
			for i, key := range keys {
				labels[i] = keycap.Label(key, p.tr)
			}
			p.hints[a.ID] = strings.Join(labels, " / ")
			continue
		}
		keys := a.Defaults
		if p.layout == nil {
			keys = desktopkeys.Bindings(cfg.Shortcuts, a)
		}
		p.bindings = shortcutkey.Append(p.bindings, a, keys, nil)
		if len(keys) > 0 {
			label := keycap.Bindings(keys[:1])
			if p.modal() {
				label = modalLabel(keys[0], label)
			}
			if p.commandLabelOverride != "" {
				label = strings.ReplaceAll(label, "⌘", p.commandLabelOverride)
			}
			p.hints[a.ID] = panelKeyLabels.Replace(label)
		}
	}
}

func (p *View) hint(id string) string {
	p.loadShortcuts()
	return p.hints[id]
}

func (p *View) bindKeys(in *ui.TextInputElement) {
	p.loadShortcuts()
	in.OnTextKey(func(key ui.TextKey) bool {
		if !p.visible || p.composing {
			return false
		}
		s := p.search()
		before := key.Text()
		s.Buffer = before
		s.Start, s.End = in.TextSelection()
		if !p.dispatchShortcut(shortcutkey.Stroke{Mods: key.Mods, Key: key.Key}) {
			p.listBrowsing = false
			return false
		}
		if before != s.Buffer {
			key.SetText(s.Buffer)
			in.SetTextSelection(s.Start, s.End)
			s.Restore = false
		}
		p.update()
		return true
	})
}

// mygo skips OnTextKey for keys that can produce text, including Alt shortcuts.
// Handle only those here so a sequence never sees the same key twice.
func (p *View) handlePanelSearchKey(in *ui.TextInputElement, ev ui.KeyEvent) bool {
	p.suppressKeyText = false
	if !p.visible || p.composing || ev.Key == ui.KeyUnknown || ev.Mods&(ui.Cmd|ui.Ctrl) != 0 {
		return false
	}
	switch ev.Key {
	case ui.KeyEnter, ui.KeyTab, ui.KeyEscape, ui.KeyBackspace, ui.KeyDelete, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
		return false
	}
	if ev.Repeat {
		if !p.browsingMode() {
			return false
		}
		// Holding a horizontal movement key must not traverse menu levels.
		gridStep := (ev.Key == ui.KeyH || ev.Key == ui.KeyL) && ev.Mods == 0 && p.menu == "" && p.showsImageGrid()
		if ev.Key != ui.KeyJ && ev.Key != ui.KeyK && !gridStep {
			return true
		}
	}
	s := p.search()
	s.Start, s.End = in.TextSelection()
	if !p.dispatchShortcut(shortcutkey.Stroke{Mods: ev.Mods, Key: ev.Key}) {
		return false
	}
	p.suppressKeyText, p.suppressKeyQuery = true, s.Buffer
	p.update()
	return true
}

func (p *View) dispatchShortcut(stroke shortcutkey.Stroke) bool {
	p.loadShortcuts()
	command, taken := p.keySequence.Match(stroke, p.bindings)
	if !taken || command.Action == "" {
		return taken || p.menu != "" || p.browsingMode()
	}
	if p.layout != nil && p.layout.help {
		if command.Action == desktopkeys.PanelEscape || command.Action == desktopkeys.PanelHelp {
			p.layout.help = false
		}
		return true
	}
	if p.menu != "" {
		p.menuShortcut(command.Action)
		return true
	}
	if p.modal() && p.modeAction(command.Action) {
		return true
	}
	return p.panelShortcut(command.Action, stroke) || p.browsingMode()
}

func (p *View) menuShortcut(id string) {
	switch id {
	case desktopkeys.PanelActions:
		p.openActions()
	case desktopkeys.PanelSend:
		p.openSendMenu(p.menu == "main")
	case desktopkeys.PanelPrevious, desktopkeys.PanelNext:
		p.navigate(id == desktopkeys.PanelNext)
	case desktopkeys.PanelEscape:
		p.escape()
	case desktopkeys.PanelDismiss:
		p.dismissShortcut()
	case desktopkeys.PanelPaste:
		p.activatePanelSelection(false, false)
	case desktopkeys.PanelRight:
		rows := p.actions()
		if p.cursor >= 0 && p.cursor < len(rows) && rows[p.cursor].enabled && rows[p.cursor].submenu {
			p.RunAction(rows[p.cursor].id)
		}
	case desktopkeys.PanelLeft, desktopkeys.PanelBackspace:
		if p.menu == "send" {
			p.leaveSendMenu()
		} else if id == desktopkeys.PanelLeft && p.browsingMode() {
			p.closeMenu()
			p.schedulePreview()
		}
	}
}

func (p *View) dismissShortcut() {
	p.closeMenu()
	p.invalidateMerge()
	p.invalidateSend()
	if p.live.system != nil {
		p.live.system.Dismiss(true)
	}
	p.visible = false
}

func (p *View) panelShortcut(id string, stroke shortcutkey.Stroke) bool {
	switch id {
	case desktopkeys.PanelActions:
		p.openActions()
	case desktopkeys.PanelSend:
		p.openSendMenu(false)
	case desktopkeys.PanelClear:
		p.clear()
	case desktopkeys.PanelFavoritesFilter:
		p.toggleFavoriteFilter()
	case desktopkeys.PanelFavorite:
		if p.active() != nil && p.queryDue.IsZero() {
			p.RunAction("favorite")
		}
	case desktopkeys.PanelWindowIn:
		p.windowZoom = min(5, p.windowZoom+1)
	case desktopkeys.PanelWindowOut:
		p.windowZoom = max(-2, p.windowZoom-1)
	case desktopkeys.PanelTextIn:
		p.textZoom = min(4, p.textZoom+1)
	case desktopkeys.PanelTextOut:
		p.textZoom = max(-2, p.textZoom-1)
	case desktopkeys.PanelDelete:
		p.RunAction("delete")
	case desktopkeys.PanelOpen:
		if e := p.active(); e != nil && (e.kind == panelmodel.Link || e.kind == panelmodel.File) {
			p.RunAction("open")
		}
	case desktopkeys.PanelMain:
		p.host("main")
	case desktopkeys.PanelSettings:
		p.host("settings")
	case desktopkeys.PanelDismiss:
		p.dismissShortcut()
	case desktopkeys.PanelPreview:
		p.TogglePreview()
	case desktopkeys.PanelActualSize:
		if !p.toggleImageActualSize() && runtime.GOOS == "linux" && stroke == (shortcutkey.Stroke{Mods: ui.Ctrl, Key: ui.Key0}) {
			p.selectAndPaste(9, false)
		}
	case desktopkeys.PanelScrollUp:
		p.scrollPreview(-120)
	case desktopkeys.PanelScrollDown:
		p.scrollPreview(120)
	case desktopkeys.PanelPreviewPageUp:
		p.scrollPreview(-220)
	case desktopkeys.PanelPreviewPageDown:
		p.scrollPreview(220)
	default:
		return p.panelSelectionShortcut(id, stroke)
	}
	return true
}

func (p *View) panelSelectionShortcut(id string, stroke shortcutkey.Stroke) bool {
	s := p.search()
	switch id {
	case desktopkeys.PanelPaste, desktopkeys.PanelPlain, desktopkeys.PanelKeep:
		p.activatePanelSelection(id == desktopkeys.PanelPlain, id == desktopkeys.PanelKeep)
	case desktopkeys.PanelCopy:
		if s.Start != s.End && !p.browsingMode() {
			return false
		}
		if p.inMultiSelect() {
			p.mergeAndApply(false, false)
		} else {
			p.restore(false, false, false)
		}
	case desktopkeys.PanelPasteEmpty, desktopkeys.PanelPlainEmpty:
		if p.inMultiSelect() && s.Start == s.End && (s.Buffer == "" || p.listBrowsing) && len(p.Suggestions()) == 0 {
			p.mergeAndApply(true, false)
		} else if s.Buffer == "" {
			p.restore(true, id == desktopkeys.PanelPlainEmpty, false)
		} else {
			return false
		}
	case desktopkeys.PanelSelect:
		if len(p.Suggestions()) > 0 || (!p.browsingMode() && stroke == (shortcutkey.Stroke{Key: ui.KeySpace}) && (s.Start != s.End || !p.canSpaceToggleMulti())) {
			return false
		}
		if e := p.active(); e != nil {
			p.toggleMultiSelect(*e)
		} else {
			return stroke.Mods == ui.Shift
		}
	case desktopkeys.PanelExtendUp, desktopkeys.PanelExtendDown:
		if len(p.Suggestions()) > 0 {
			return false
		}
		p.extendMultiSelect(p.verticalListStep(id == desktopkeys.PanelExtendDown, 1, 3))
	case desktopkeys.PanelSeparator:
		if !p.inMultiSelect() || len(p.Suggestions()) != 0 {
			return false
		}
		p.cycleMergeSeparator()
	default:
		return p.panelNavigationShortcut(id, stroke)
	}
	return true
}

func (p *View) panelNavigationShortcut(id string, stroke shortcutkey.Stroke) bool {
	switch id {
	case desktopkeys.PanelEscape:
		p.escape()
	case desktopkeys.PanelTab, desktopkeys.PanelReverseTab:
		p.tab(id == desktopkeys.PanelReverseTab)
	case desktopkeys.PanelBackspace:
		return p.search().Buffer == "" && p.removePanelFilterWithBackspace()
	case desktopkeys.PanelPrevious, desktopkeys.PanelNext:
		p.navigate(id == desktopkeys.PanelNext)
	case desktopkeys.PanelPageUp, desktopkeys.PanelPageDown:
		p.pageNavigate(id == desktopkeys.PanelPageDown)
	case desktopkeys.PanelFirst, desktopkeys.PanelLast:
		if len(p.rows) == 0 || (stroke.Mods == 0 && (stroke.Key == ui.KeyHome || stroke.Key == ui.KeyEnd) && p.search().Buffer != "") {
			return false
		}
		p.listBrowsing = true
		at := 0
		if id == desktopkeys.PanelLast {
			at = len(p.rows) - 1
		}
		p.SelectRow(at)
	case desktopkeys.PanelLeft, desktopkeys.PanelRight:
		if id == desktopkeys.PanelRight && p.browsingMode() && !p.showsImageGrid() && stroke.Key != ui.KeyRight {
			p.openActions()
			return true
		}
		if !p.showsImageGrid() || (stroke.Mods == 0 && (stroke.Key == ui.KeyLeft || stroke.Key == ui.KeyRight) && p.search().Buffer != "") {
			return false
		}
		p.stepPanelImageColumn(id == desktopkeys.PanelRight)
	default:
		for i := range 10 {
			plain := id == desktopkeys.PanelResult(i, true)
			if !plain && id != desktopkeys.PanelResult(i, false) {
				continue
			}
			if !plain && len(p.rows) == 0 && len(p.Suggestions()) == 0 {
				if opts := p.Relaxations(); i < len(opts) {
					p.RelaxSearch(opts[i].ID)
					return true
				}
			}
			p.selectAndPaste(i, plain)
			return true
		}
		return false
	}
	return true
}

func (p *View) navigationHints(suggestions bool) string {
	var parts []string
	move := strings.TrimSpace(p.hint(desktopkeys.PanelPrevious) + " " + p.hint(desktopkeys.PanelNext))
	if move != "" {
		parts = append(parts, move+" "+p.tr("选择"))
	}
	if hint := p.hint(desktopkeys.PanelPaste); hint != "" {
		parts = append(parts, hint+" "+p.tr("执行"))
	}
	if suggestions {
		if hint := p.hint(desktopkeys.PanelTab); hint != "" {
			parts = append(parts, hint)
		}
	} else if hint := p.hint(desktopkeys.PanelEscape); hint != "" {
		parts = append(parts, hint+" "+p.tr("返回"))
	}
	return strings.Join(parts, " · ")
}

func modalLabel(key, fallback string) string {
	norm, err := desktopkeys.Normalize(key)
	if err != nil {
		return fallback
	}
	switch norm {
	case "shift+semicolon":
		return ":"
	case "shift+slash":
		return "?"
	}
	if len(norm) == 1 || len(norm) == 3 && norm[1] == ' ' {
		return norm
	}
	return fallback
}
