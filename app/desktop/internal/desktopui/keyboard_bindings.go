package desktopui

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	localconfig "github.com/uniclipboard/unic/internal/localconfig"
)

type shortcutStroke struct {
	mods ui.Modifiers
	key  ui.Key
}

var shortcutKeys = map[string]ui.Key{
	"enter": ui.KeyEnter, "escape": ui.KeyEscape, "backspace": ui.KeyBackspace, "tab": ui.KeyTab,
	"space": ui.KeySpace, "delete": ui.KeyDelete, "insert": ui.KeyInsert, "home": ui.KeyHome, "end": ui.KeyEnd,
	"pageup": ui.KeyPageUp, "pagedown": ui.KeyPageDown, "arrowleft": ui.KeyLeft, "arrowright": ui.KeyRight,
	"arrowup": ui.KeyUp, "arrowdown": ui.KeyDown, "minus": ui.KeyMinus, "equal": ui.KeyEqual, "comma": ui.KeyComma,
	"period": ui.KeyPeriod, "slash": ui.KeySlash, "semicolon": ui.KeySemicolon, "quote": ui.KeyQuote,
	"bracketleft": ui.KeyBracketLeft, "bracketright": ui.KeyBracketRight, "backslash": ui.KeyBackslash, "backquote": ui.KeyBackquote,
	"f1": ui.KeyF1, "f2": ui.KeyF2, "f3": ui.KeyF3, "f4": ui.KeyF4, "f5": ui.KeyF5, "f6": ui.KeyF6,
	"f7": ui.KeyF7, "f8": ui.KeyF8, "f9": ui.KeyF9, "f10": ui.KeyF10, "f11": ui.KeyF11, "f12": ui.KeyF12,
}

func init() {
	for i, key := range "abcdefghijklmnopqrstuvwxyz" {
		shortcutKeys[string(key)] = ui.KeyA + ui.Key(i)
	}
	for i, key := range "0123456789" {
		shortcutKeys[string(key)] = ui.Key0 + ui.Key(i)
	}
}

var shortcutMods = map[string]ui.Modifiers{"ctrl": ui.Ctrl, "alt": ui.Alt, "shift": ui.Shift, "super": ui.Super, "mod": ui.Cmd}

func parseStroke(value string) shortcutStroke {
	parts := strings.Split(value, "+")
	last := len(parts) - 1
	stroke := shortcutStroke{key: shortcutKeys[parts[last]]}
	for _, name := range parts[:last] {
		stroke.mods |= shortcutMods[name]
	}
	return stroke
}

func recordStroke(key ui.InputEvent) string {
	for name, code := range shortcutKeys {
		if key.Key != code {
			continue
		}
		var parts []string
		for _, mod := range []string{"ctrl", "alt", "shift", "super"} {
			if key.Mods&shortcutMods[mod] != 0 {
				parts = append(parts, mod)
			}
		}
		return strings.Join(append(parts, name), "+")
	}
	return ""
}

type shortcutSequence struct {
	first shortcutStroke
	until time.Time
}

type shortcutCommand struct {
	first, second shortcutStroke
	run           func()
}

func shortcutCommands(overrides map[string][]string, commands map[string]func()) []shortcutCommand {
	var result []shortcutCommand
	for _, action := range desktopkeys.ActionsForPlatform() {
		run := commands[action.ID]
		if run == nil {
			continue
		}
		for _, value := range desktopkeys.Bindings(overrides, action) {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(normalized, " ")
			result = append(result, shortcutCommand{parseStroke(first), parseStroke(second), run})
		}
	}
	return result
}

func (s *shortcutSequence) take(stroke shortcutStroke, commands []shortcutCommand) bool {
	now := time.Now()
	first := s.first
	active := now.Before(s.until)
	*s = shortcutSequence{}
	for _, command := range commands {
		if active && first == command.first && stroke == command.second {
			command.run()
			return true
		}
	}
	for _, command := range commands {
		if command.first != stroke {
			continue
		}
		if command.second.key == ui.KeyUnknown {
			command.run()
		} else {
			s.first, s.until = stroke, now.Add(time.Second)
		}
		return true
	}
	return false
}

var shortcutModReplacer = newShortcutModReplacer()

func newShortcutModReplacer() *strings.Replacer {
	super := "Super+"
	if ui.Cmd == ui.Super {
		super = "⌘"
	} else if runtime.GOOS == "windows" {
		super = "Win+"
	}
	return strings.NewReplacer("ctrl+", "Ctrl+", "alt+", "Alt+", "shift+", "Shift+", "super+", super)
}

func formatShortcutBindings(values []string) string {
	labels := make([]string, 0, len(values))
	for _, value := range values {
		normalized, err := desktopkeys.Normalize(value)
		if err != nil {
			labels = append(labels, value)
			continue
		}
		strokes := strings.Fields(desktopkeys.Physical(normalized))
		for i, stroke := range strokes {
			stroke = shortcutModReplacer.Replace(desktopkeys.Accelerator(stroke))
			if last := stroke[len(stroke)-1:]; last >= "a" && last <= "z" && (len(stroke) == 1 || strings.HasSuffix(stroke[:len(stroke)-1], "+") || strings.HasSuffix(stroke[:len(stroke)-1], "⌘")) {
				stroke = stroke[:len(stroke)-1] + strings.ToUpper(last)
			}
			strokes[i] = stroke
		}
		labels = append(labels, strings.Join(strokes, " "))
	}
	return strings.Join(labels, " / ")
}

func shortcutHint(overrides map[string][]string, id string) string {
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.ID == id {
			return formatShortcutBindings(desktopkeys.Bindings(overrides, action))
		}
	}
	return ""
}

func zoomScale(step int) float32 { return 1 + float32(step)/10 }

func (d *viewState) hasKeyboardAction(actionID string) bool {
	switch actionID {
	case desktopkeys.Settings, desktopkeys.ZoomIn, desktopkeys.ZoomOut,
		desktopkeys.All, desktopkeys.Favorites, desktopkeys.Devices,
		desktopkeys.Plugins, desktopkeys.Audit:
		return true
	case desktopkeys.Sidebar, desktopkeys.Search, desktopkeys.Favorite,
		desktopkeys.Tags, desktopkeys.Layout, desktopkeys.Send, desktopkeys.Actions:
		return d.page == "history"
	default:
		return false
	}
}

func (d *viewState) runKeyboardAction(actionID string) {
	switch actionID {
	case desktopkeys.Settings:
		if d.page == "settings" {
			d.page = d.shortcutReturnPage
			if d.page == "" {
				d.page = "history"
			}
		} else {
			d.shortcutReturnPage, d.page = d.page, "settings"
		}
	case desktopkeys.ZoomIn:
		d.zoomStep = min(5, d.zoomStep+1)
	case desktopkeys.ZoomOut:
		d.zoomStep = max(-3, d.zoomStep-1)
	case desktopkeys.All:
		d.switchWorkspace("history")
		d.openHistoryLibrary("all")
	case desktopkeys.Favorites:
		d.switchWorkspace("history")
		d.openHistoryLibrary("pinned")
	case desktopkeys.Devices:
		d.switchWorkspace("devices")
	case desktopkeys.Plugins:
		d.switchWorkspace("plugins")
	case desktopkeys.Audit:
		d.switchWorkspace("audit")
	case desktopkeys.Sidebar:
		d.sidebarHidden = !d.sidebarHidden
	case desktopkeys.Search:
		d.narrowSearchOpen = true
		d.search.restore = true
		d.search.hadActivity = false
		d.filterOpen = false
	case desktopkeys.Favorite:
		if item := d.current(); item != nil {
			d.toggleFavorites([]string{item.id})
		}
	case desktopkeys.Tags:
		d.openTagEditor()
	case desktopkeys.Layout:
		if d.layout == "grid" {
			d.layout = "list"
		} else {
			d.layout = "grid"
		}
		d.inspector, d.detailOpen = false, false
	case desktopkeys.Send:
		if d.current() != nil {
			d.dockPickerOpen = !d.dockPickerOpen
		}
		d.historySendMenu, d.historyActionsMenu = false, false
	case desktopkeys.Actions:
		d.historyActionsMenu, d.historySendMenu = false, false
	case "history:pin":
		d.togglePin()
	case "history:copy-hover":
		if id := d.list.Hovered(d.layout == "grid"); id != "" {
			d.selectEntry(id)
			d.useEntry()
		}
	case "history:delete-hover":
		if id := d.list.Hovered(d.layout == "grid"); id != "" {
			d.requestDelete([]string{id})
		}
	case "history:quicklook":
		if item := d.current(); item != nil && (item.kind == desktopkit.KindImage || item.image != nil) {
			d.quickLook = true
		}
	case "history:inspector":
		if d.layout == "grid" && d.current() != nil {
			d.inspector = !d.inspector
		}
	}
}

func (d *viewState) bindKeyboardCommands(c *ui.Context) {
	overrides := d.live.config.Config.Desktop.Shortcuts

	actions := desktopkeys.ActionsForPlatform()
	bindings := make([]shortcutCommand, 0, len(actions)+6)
	for _, action := range actions {
		if !d.hasKeyboardAction(action.ID) {
			continue
		}
		actionID := action.ID
		for _, value := range desktopkeys.Bindings(overrides, action) {
			normalized, err := desktopkeys.Normalize(value)
			if err != nil {
				continue
			}
			first, second, _ := strings.Cut(normalized, " ")
			bindings = append(bindings, shortcutCommand{
				first:  parseStroke(first),
				second: parseStroke(second),
				run:    func() { d.runKeyboardAction(actionID) },
			})
		}
	}
	if d.page == "history" {
		bindings = append(bindings,
			shortcutCommand{first: shortcutStroke{ui.Cmd, ui.KeyP}, run: d.togglePin},
			shortcutCommand{first: shortcutStroke{key: ui.KeyC}, run: func() { d.runKeyboardAction("history:copy-hover") }},
			shortcutCommand{first: shortcutStroke{key: ui.KeyD}, run: func() { d.runKeyboardAction("history:delete-hover") }},
			shortcutCommand{first: shortcutStroke{key: ui.KeySpace}, run: func() { d.runKeyboardAction("history:quicklook") }},
			shortcutCommand{first: shortcutStroke{ui.Cmd | ui.Alt, ui.KeyI}, run: func() { d.runKeyboardAction("history:inspector") }},
		)
	}
	seen := make(map[shortcutStroke]bool, len(bindings))
	for _, command := range bindings {
		for _, stroke := range [2]shortcutStroke{command.first, command.second} {
			if stroke.key == ui.KeyUnknown || seen[stroke] {
				continue
			}
			seen[stroke] = true
			c.OnWindowShortcut(stroke.mods, stroke.key, func() {
				if c.ShortcutRepeated() {
					return
				}
				if stroke.mods&(ui.Ctrl|ui.Alt|ui.Super) == 0 && c.FocusTakesText() {
					d.keyboardSequence = shortcutSequence{}
					return
				}
				d.keyboardSequence.take(stroke, bindings)
			})
		}
	}
}

func (d *viewState) openHistoryLibrary(id string) {
	d.page, d.nav.Value = "history", id
	d.tag, d.source, d.notice = "", "", ""
	d.search.favorite = false
	if d.compact {
		d.sidebarHidden = true
	}
}

type shortcutEditor struct {
	id, value, error string
	index            int // >=0 edits existing binding at index; -1 appends a new binding
	confirm          bool
}

func (d *viewState) currentGlobalShortcutConflicts() []GlobalShortcutConflict {
	if d.globalShortcutConflicts == nil {
		return nil
	}
	return d.globalShortcutConflicts()
}

func (d *viewState) hasGlobalShortcutConflicts() bool {
	return len(d.currentGlobalShortcutConflicts()) > 0
}

func shortcutBindingKey(raw string) string {
	if norm, err := desktopkeys.Normalize(raw); err == nil {
		return desktopkeys.Physical(norm)
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func globalShortcutConflictIndex(conflicts []GlobalShortcutConflict) (map[string][]string, map[string]map[string]bool) {
	if len(conflicts) == 0 {
		return nil, nil
	}
	byAction := make(map[string][]string, len(conflicts))
	keySet := make(map[string]map[string]bool, len(conflicts))
	for _, c := range conflicts {
		if c.ActionID == "" || strings.TrimSpace(c.Binding) == "" {
			continue
		}
		if keySet[c.ActionID] == nil {
			keySet[c.ActionID] = map[string]bool{}
		}
		normKey := shortcutBindingKey(c.Binding)
		if keySet[c.ActionID][normKey] {
			continue
		}
		keySet[c.ActionID][normKey] = true
		byAction[c.ActionID] = append(byAction[c.ActionID], c.Binding)
	}
	return byAction, keySet
}

func (d *viewState) editShortcuts(c *ui.Context, k desktopkit.Kit, cfg *localconfig.Config) bool {
	editor := &d.shortcutEditor
	panelPreset := cfg.Desktop.QuickPanelShortcutForPlatform()
	conflicts := d.currentGlobalShortcutConflicts()
	conflictByAction, conflictKeySet := globalShortcutConflictIndex(conflicts)
	changed := false
	for _, scope := range []struct{ id, title string }{
		{desktopkeys.Global, "全局快捷键"},
		{desktopkeys.Stack, "悬浮模式（仅悬浮时临时生效）"},
		{desktopkeys.Window, "主窗口"},
		{desktopkeys.History, "历史记录"},
		{desktopkeys.Panel, "快捷面板"},
	} {
		groupProps := desktopkit.SettingsGroupProps{Title: d.tr(scope.title)}
		if scope.id == desktopkeys.Global && len(conflictByAction) > 0 {
			conflictCount := len(conflictByAction)
			groupProps.Trailing = func() {
				settingsPill(c.Key("global-conflict-count"), k, fmt.Sprintf(d.tr("%d 项冲突"), conflictCount), desktopkit.StatusCritical, true, false)
			}
		}
		k.SettingsGroup(c.Key(scope.id), groupProps, func() {
			for _, action := range desktopkeys.ActionsForPlatform() {
				if action.Scope != scope.id {
					continue
				}
				keys := desktopkeys.Bindings(cfg.Desktop.Shortcuts, action)
				if _, ok := cfg.Desktop.Shortcuts[action.ID]; !ok && action.ID == desktopkeys.TogglePanel && panelPreset != "" {
					keys = []string{panelPreset}
				}
				rowProps := desktopkit.SettingsRowProps{Label: d.tr(action.Label)}
				var labelExtra func()
				var actionConflictKeys map[string]bool
				if scope.id == desktopkeys.Global && len(conflictByAction[action.ID]) > 0 {
					actionConflicts := conflictByAction[action.ID]
					actionConflictKeys = conflictKeySet[action.ID]
					labelExtra = func() {
						settingsPill(c.Key("conflict-pill"), k, d.tr("注册冲突"), desktopkit.StatusCritical, true, false)
					}
					var okKeys []string
					for _, binding := range keys {
						if !actionConflictKeys[shortcutBindingKey(binding)] {
							okKeys = append(okKeys, binding)
						}
					}
					badText := formatShortcutBindings(actionConflicts)
					if len(okKeys) > 0 {
						rowProps.Description = fmt.Sprintf(d.tr("%s 已被其他应用占用，当前未生效（%s 正常生效）。"), badText, formatShortcutBindings(okKeys))
					} else {
						rowProps.Description = fmt.Sprintf(d.tr("%s 已被其他应用占用，当前未生效。"), badText)
					}
				}
				k.SettingsRow(c.Key(action.ID), rowProps, labelExtra, func() {
					changed = d.renderShortcutChips(c.Key("chips"), k, cfg, action.ID, keys, actionConflictKeys) || changed
					_, command := k.ToolbarIconMenu(c.Key("binding-menu"), desktopkit.ToolbarIconMenuProps{
						Label: d.tr("更多操作"), Icon: desktopkit.IconMore, Disabled: d.live.showBusy(),
						Items: []desktopkit.MenuEntry{
							{ID: "reset", Label: d.tr("恢复默认"), Disabled: d.live.showBusy() || cfg.Desktop.Shortcuts[action.ID] == nil},
							{ID: "clear", Label: d.tr("清除绑定"), Disabled: d.live.showBusy() || len(keys) == 0},
						},
					})
					if !d.live.busy {
						switch command {
						case "reset":
							changed = d.applyShortcut(cfg, action.ID, nil) || changed
						case "clear":
							changed = d.applyShortcut(cfg, action.ID, []string{}) || changed
						}
					}
				})
			}
			if scope.id == desktopkeys.Global {
				d.waylandShortcutExportRow(c, k, cfg)
				if len(conflicts) > 0 {
					settingsFooterBar(c.Key("global-conflict-footer"), k, fmt.Sprintf(d.tr("%d 个全局快捷键注册冲突，可修改快捷键或在关闭占用应用后重试。"), len(conflicts)), true, func() {
						if d.retryGlobalShortcuts != nil {
							if k.Button(c.Key("retry-shortcut"), d.tr("重试注册快捷键"), desktopkit.ButtonProps{
								Size:     desktopkit.SizeSmall,
								Icon:     desktopkit.IconRetry,
								Disabled: d.live.showBusy(),
							}).Clicked() && !d.live.busy {
								d.retryGlobalShortcuts()
							}
						}
					})
				}
			}
		})
	}
	if k.Button(c.Key("reset-shortcuts"), d.tr("全部恢复默认"), desktopkit.ButtonProps{Disabled: d.live.showBusy() || len(cfg.Desktop.Shortcuts) == 0}).Clicked() && !d.live.busy {
		cfg.Desktop.Shortcuts = nil
		*editor = shortcutEditor{}
		changed = true
	}
	return changed
}

func mergeShortcutBinding(existing []string, index int, value string) []string {
	updated := slices.Clone(existing)
	if index >= 0 && index < len(updated) {
		updated[index] = value
	} else {
		updated = append(updated, value)
	}
	// Deduplicate by normalized physical chord while preserving order.
	seen := make(map[string]bool, len(updated))
	deduped := make([]string, 0, len(updated))
	for _, b := range updated {
		norm, err := desktopkeys.Normalize(b)
		key := b
		if err == nil {
			key = desktopkeys.Physical(norm)
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, b)
	}
	return deduped
}

func (d *viewState) renderShortcutChipButton(c *ui.Context, k desktopkit.Kit, cfg *localconfig.Config, actionID, label string, keys []string, index int, conflict bool) bool {
	editor := &d.shortcutEditor
	props := desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Label: d.tr("录制快捷键") + " " + label, Disabled: d.live.showBusy()}
	if conflict {
		props.Variant = desktopkit.Destructive
	}
	btn := k.Button(c, label, props)
	if btn.Clicked() && !d.live.busy {
		*editor = shortcutEditor{id: actionID, index: index}
	}
	if editor.id == actionID && editor.index == index {
		return d.recordShortcut(c.Key("record"), k, cfg, keys, btn)
	}
	return false
}

func (d *viewState) renderShortcutChips(c *ui.Context, k desktopkit.Kit, cfg *localconfig.Config, actionID string, keys []string, conflictKeys map[string]bool) bool {
	changed := false
	row := ui.Row(c).Gap(6).AlignItems(ui.Center).Justify(ui.End)
	if len(keys) > 2 {
		// Only allow wrapping for multi-binding clusters (3+ shortcuts); 1-2
		// bindings plus "+" always fit on one line and avoiding Wrap() here
		// prevents mygo flex float32 rounding from stranding "+" on line 2.
		row.Wrap().MinWidth(0)
	} else {
		row.Shrink(0)
	}
	row.Children(func() {
		if len(keys) == 0 {
			changed = d.renderShortcutChipButton(c.Key("edit-empty"), k, cfg, actionID, d.tr("关闭"), keys, -1, false) || changed
			return
		}
		for i, binding := range keys {
			label := formatShortcutBindings([]string{binding})
			isConflict := conflictKeys[shortcutBindingKey(binding)]
			changed = d.renderShortcutChipButton(c.Key(fmt.Sprintf("edit-%d", i)), k, cfg, actionID, label, keys, i, isConflict) || changed
		}
		if len(keys) < 8 {
			changed = d.renderShortcutChipButton(c.Key("add-binding"), k, cfg, actionID, "+", keys, -1, false) || changed
		}
	})
	return changed
}

func handleShortcutRecordInput(editor *shortcutEditor, key ui.InputEvent) bool {
	if key.Kind != ui.InputKeyDown || key.Key == ui.KeyTab && key.Mods&^ui.Shift == 0 {
		return false
	}
	if key.Repeat {
		return true
	}
	if key.Mods == 0 {
		switch key.Key {
		case ui.KeyEscape:
			*editor = shortcutEditor{}
			return true
		case ui.KeyEnter:
			editor.confirm = true
			return true
		}
	}
	if stroke := recordStroke(key); stroke != "" {
		if strings.Contains(editor.value, " ") {
			editor.value = ""
		}
		editor.value = strings.TrimSpace(editor.value + " " + stroke)
		editor.error = ""
	}
	return true
}

func (d *viewState) renderShortcutRecordActions(c *ui.Context, k desktopkit.Kit, cfg *localconfig.Config, currentKeys []string, save func() bool) bool {
	editor := &d.shortcutEditor
	changed := false
	ui.Row(c).Gap(8).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Text(c.Key("hint"), d.tr("Enter 确认 · Esc 取消")).FontSize(11).TextColor(k.Color("text-secondary"))
		ui.Row(c.Key("btns")).Gap(6).AlignItems(ui.Center).Children(func() {
			if editor.index >= 0 && editor.index < len(currentKeys) {
				if k.Button(c.Key("remove"), d.tr("移除"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Disabled: d.live.showBusy(),
				}).Clicked() && !d.live.busy {
					removed := slices.Delete(slices.Clone(currentKeys), editor.index, editor.index+1)
					changed = d.applyShortcut(cfg, editor.id, removed) || changed
				}
			}
			if k.Button(c.Key("save"), d.tr("确认"), desktopkit.ButtonProps{
				Variant: desktopkit.Primary, Size: desktopkit.SizeSmall,
				Disabled: d.live.showBusy() || editor.value == "",
			}).Clicked() {
				changed = save()
			}
		})
	})
	return changed
}

func (d *viewState) recordShortcut(c *ui.Context, k desktopkit.Kit, cfg *localconfig.Config, currentKeys []string, trigger ui.Element) bool {
	editor := &d.shortcutEditor
	save := func() bool {
		editor.confirm = false
		if d.live.busy || editor.value == "" {
			return false
		}
		return d.applyShortcut(cfg, editor.id, mergeShortcutBinding(currentKeys, editor.index, editor.value))
	}
	if editor.confirm && save() {
		trigger.Focus()
		return true
	}
	open, changed := true, false
	popup := ui.PopoverBase(c, trigger, &open, func(panel ui.Element) {
		panel.AttachTo(trigger, ui.AnchorBottomEnd, ui.AnchorTopEnd).MarginY(6).
			Width(284).MaxWidthPercent(92).Radius(10).Padding(10, 12).Gap(8).
			Background(k.Color("background-primary-default")).Border(1, k.Color("border-button-default")).
			Label(d.tr("录制快捷键"))
		target := ui.Row(c.Key("keys")).Wrap().Gap(6).AlignItems(ui.Center).MinHeight(30).
			Focusable().AutoFocus().Role(ui.RoleGroup).Label(d.tr("按下一组或两组组合键"))
		target.OnClick(func() { target.Focus() })
		target.HandleInput(func(key ui.InputEvent) bool {
			return handleShortcutRecordInput(editor, key)
		})
		target.Children(func() {
			first, second, _ := strings.Cut(editor.value, " ")
			if first == "" {
				ui.Text(c, d.tr("按下组合键")).FontSize(12).TextColor(k.Color("text-secondary"))
				return
			}
			recordedShortcutKey(c.Key("first"), k, first)
			if second != "" {
				ui.Text(c.Key("sequence-arrow"), "→").FontSize(12).TextColor(k.Color("text-tertiary")).AccessHidden(true)
				recordedShortcutKey(c.Key("second"), k, second)
			}
		})
		if editor.error != "" {
			ui.Text(c.Key("error"), editor.error).Role(ui.RoleAlert).FontSize(12).TextColor(k.Color("text-error-primary"))
		}
		changed = d.renderShortcutRecordActions(c.Key("actions"), k, cfg, currentKeys, save) || changed
	})
	if popup.Dismissed() {
		*editor = shortcutEditor{}
		trigger.Focus()
	}
	if changed {
		trigger.Focus()
	}
	return changed
}

func (d *viewState) applyShortcut(cfg *localconfig.Config, id string, keys []string) bool {
	next := make(map[string][]string, len(cfg.Desktop.Shortcuts)+1)
	maps.Copy(next, cfg.Desktop.Shortcuts)
	if keys == nil {
		delete(next, id)
	} else {
		next[id] = keys
	}
	if err := desktopkeys.Validate(next, cfg.Desktop.QuickPanelShortcutForPlatform()); err != nil {
		message := d.tr("此快捷键与现有绑定冲突。")
		if d.shortcutEditor.id == id {
			d.shortcutEditor.error = message
		} else {
			d.live.message = message
			d.toastWarning(message, desktopkit.ToastOptions{ID: "shortcut-conflict"})
		}
		return false
	}
	cfg.Desktop.Shortcuts = next
	d.shortcutEditor = shortcutEditor{}
	return true
}

func recordedShortcutKey(c *ui.Context, k desktopkit.Kit, stroke string) {
	ui.Row(c).Height(26).PaddingX(8).Radius(5).Border(1, k.Color("border-button-default")).
		Background(k.SubtleCardSurface()).AlignItems(ui.Center).Children(func() {
		ui.Text(c, formatShortcutBindings([]string{stroke})).FontSize(12).FontWeight(600).SingleLine()
	})
}
