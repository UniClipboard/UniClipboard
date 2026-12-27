package desktopui

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

var panelKeyLabels = strings.NewReplacer("Shift+", "⇧", "Enter", "⏎", "Escape", "Esc", "Backspace", "⌫", "Tab", "⇥")

// Match both chords and standalone modifiers in localized hold hints.
var swappedPanelModifiers = strings.NewReplacer("Ctrl+", "⌘", "Super+", "⌃", "Ctrl", "⌘", "Super", "⌃")

func (p *quickPanelState) modifierLabels(label string) string {
	if runtime.GOOS == "linux" && p.live.d.live.config.Config.Desktop.QuickPanelSwappedCtrlSuperLabels {
		return swappedPanelModifiers.Replace(label)
	}
	return label
}

// Each opening owns one settings snapshot. Compile its commands and keycaps together.
func (p *quickPanelState) loadShortcuts() {
	if p.hints != nil {
		return
	}
	p.hints = make(map[string]string)
	cfg := p.live.d.live.config.Config.Desktop
	cfg.Shortcuts = desktopkeys.ResolvePanelDefaults(cfg.Shortcuts)
	for _, a := range desktopkeys.ActionsForPlatform() {
		if a.Scope != desktopkeys.Panel && a.ID != desktopkeys.TogglePanel {
			continue
		}
		if a.ID == desktopkeys.TogglePanel {
			keys := keycap.PanelBindings(&cfg)
			labels := make([]string, len(keys))
			for i, key := range keys {
				labels[i] = p.modifierLabels(p.live.d.shortcutLabel(key))
			}
			p.hints[a.ID] = strings.Join(labels, " / ")
			continue
		}
		keys := desktopkeys.Bindings(cfg.Shortcuts, a)
		p.bindings = appendShortcutCommands(p.bindings, a, keys, nil)
		if len(keys) > 0 {
			label := keycap.Bindings(keys[:1])
			if p.commandLabelOverride != "" {
				label = strings.ReplaceAll(label, "⌘", p.commandLabelOverride)
			}
			p.hints[a.ID] = panelKeyLabels.Replace(p.modifierLabels(label))
		}
	}
}

func (p *quickPanelState) hint(id string) string {
	p.loadShortcuts()
	return p.hints[id]
}

func (p *quickPanelState) bindKeys(in *ui.TextInputElement) {
	p.loadShortcuts()
	in.OnTextKey(func(key ui.TextKey) bool {
		if !p.visible || p.composing {
			return false
		}
		s := p.search()
		before := key.Text()
		s.buffer = before
		s.start, s.end = in.TextSelection()
		if !p.dispatchShortcut(shortcutStroke{key.Mods, key.Key}) {
			p.listBrowsing = false
			return false
		}
		if before != s.buffer {
			key.SetText(s.buffer)
			in.SetTextSelection(s.start, s.end)
			s.restore = false
		}
		p.update()
		return true
	})
}

// mygo skips OnTextKey for keys that can produce text, including Alt shortcuts.
// Handle only those here so a sequence never sees the same key twice.
func (p *quickPanelState) handlePanelSearchKey(in *ui.TextInputElement, ev ui.KeyEvent) bool {
	p.suppressKeyText = false
	if !p.visible || p.composing || ev.Key == ui.KeyUnknown || ev.Mods&(ui.Cmd|ui.Ctrl) != 0 {
		return false
	}
	switch ev.Key {
	case ui.KeyEnter, ui.KeyTab, ui.KeyEscape, ui.KeyBackspace, ui.KeyDelete, ui.KeyLeft, ui.KeyRight, ui.KeyUp, ui.KeyDown, ui.KeyHome, ui.KeyEnd, ui.KeyPageUp, ui.KeyPageDown:
		return false
	}
	if ev.Repeat {
		return false
	}
	s := p.search()
	s.start, s.end = in.TextSelection()
	if !p.dispatchShortcut(shortcutStroke{ev.Mods, ev.Key}) {
		return false
	}
	p.suppressKeyText, p.suppressKeyQuery = true, s.buffer
	p.update()
	return true
}

func (p *quickPanelState) dispatchShortcut(stroke shortcutStroke) bool {
	p.loadShortcuts()
	command, taken := p.keySequence.match(stroke, p.bindings)
	if !taken || command.action == "" {
		return taken || p.menu != ""
	}
	if p.menu != "" {
		p.menuShortcut(command.action)
		return true
	}
	return p.panelShortcut(command.action, stroke)
}

func (p *quickPanelState) menuShortcut(id string) {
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
			p.runAction(rows[p.cursor].id)
		}
	case desktopkeys.PanelLeft, desktopkeys.PanelBackspace:
		if p.menu == "send" {
			p.leaveSendMenu()
		}
	}
}

func (p *quickPanelState) dismissShortcut() {
	p.closeMenu()
	p.invalidateMerge()
	p.invalidateSend()
	if p.live.system != nil {
		p.live.system.Dismiss(true)
	}
	p.visible = false
}

func (p *quickPanelState) panelShortcut(id string, stroke shortcutStroke) bool {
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
			p.runAction("favorite")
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
		p.runAction("delete")
	case desktopkeys.PanelOpen:
		if e := p.active(); e != nil && (e.kind == "链接" || e.kind == "文件") {
			p.runAction("open")
		}
	case desktopkeys.PanelMain:
		p.host("main")
	case desktopkeys.PanelSettings:
		p.host("settings")
	case desktopkeys.PanelDismiss:
		p.dismissShortcut()
	case desktopkeys.PanelPreview:
		p.togglePreviewNow()
	case desktopkeys.PanelActualSize:
		if !p.toggleImageActualSize() && runtime.GOOS == "linux" && stroke == (shortcutStroke{ui.Ctrl, ui.Key0}) {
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

func (p *quickPanelState) panelSelectionShortcut(id string, stroke shortcutStroke) bool {
	s := p.search()
	switch id {
	case desktopkeys.PanelPaste, desktopkeys.PanelPlain, desktopkeys.PanelKeep:
		p.activatePanelSelection(id == desktopkeys.PanelPlain, id == desktopkeys.PanelKeep)
	case desktopkeys.PanelCopy:
		if s.start != s.end {
			return false
		}
		if p.inMultiSelect() {
			p.mergeAndApply(false, false)
		} else {
			p.restore(false, false, false)
		}
	case desktopkeys.PanelPasteEmpty, desktopkeys.PanelPlainEmpty:
		if p.inMultiSelect() && s.start == s.end && (s.buffer == "" || p.listBrowsing) && len(p.suggestions()) == 0 {
			p.mergeAndApply(true, false)
		} else if s.buffer == "" {
			p.restore(true, id == desktopkeys.PanelPlainEmpty, false)
		} else {
			return false
		}
	case desktopkeys.PanelSelect:
		if len(p.suggestions()) > 0 || (stroke == (shortcutStroke{key: ui.KeySpace}) && (s.start != s.end || !p.canSpaceToggleMulti())) {
			return false
		}
		if e := p.active(); e != nil {
			p.toggleMultiSelect(*e)
		} else {
			return stroke.mods == ui.Shift
		}
	case desktopkeys.PanelExtendUp, desktopkeys.PanelExtendDown:
		if len(p.suggestions()) > 0 {
			return false
		}
		p.extendMultiSelect(p.verticalListStep(id == desktopkeys.PanelExtendDown, 1, 3))
	case desktopkeys.PanelSeparator:
		if !p.inMultiSelect() || len(p.suggestions()) != 0 {
			return false
		}
		p.cycleMergeSeparator()
	default:
		return p.panelNavigationShortcut(id, stroke)
	}
	return true
}

func (p *quickPanelState) panelNavigationShortcut(id string, stroke shortcutStroke) bool {
	switch id {
	case desktopkeys.PanelEscape:
		p.escape()
	case desktopkeys.PanelTab, desktopkeys.PanelReverseTab:
		p.tab(id == desktopkeys.PanelReverseTab)
	case desktopkeys.PanelBackspace:
		return p.search().buffer == "" && p.removePanelFilterWithBackspace()
	case desktopkeys.PanelPrevious, desktopkeys.PanelNext:
		p.navigate(id == desktopkeys.PanelNext)
	case desktopkeys.PanelPageUp, desktopkeys.PanelPageDown:
		p.pageNavigate(id == desktopkeys.PanelPageDown)
	case desktopkeys.PanelFirst, desktopkeys.PanelLast:
		if len(p.rows) == 0 || (stroke.mods == 0 && (stroke.key == ui.KeyHome || stroke.key == ui.KeyEnd) && p.search().buffer != "") {
			return false
		}
		p.listBrowsing = true
		at := 0
		if id == desktopkeys.PanelLast {
			at = len(p.rows) - 1
		}
		p.selectRow(at)
	case desktopkeys.PanelLeft, desktopkeys.PanelRight:
		if !p.showsImageGrid() || (stroke.mods == 0 && (stroke.key == ui.KeyLeft || stroke.key == ui.KeyRight) && p.search().buffer != "") {
			return false
		}
		p.stepPanelImageColumn(id == desktopkeys.PanelRight)
	default:
		for i := range 10 {
			plain := id == desktopkeys.PanelResult(i, true)
			if !plain && id != desktopkeys.PanelResult(i, false) {
				continue
			}
			if !plain && len(p.rows) == 0 && len(p.suggestions()) == 0 {
				if opts := p.relaxations(); i < len(opts) {
					p.relax(opts[i].id)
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

func (p *quickPanelState) navigationHints(suggestions bool) string {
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
