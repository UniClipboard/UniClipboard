package desktopui

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/nativekey"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	localconfig "github.com/uniclipboard/unic/internal/localconfig"
)

type shortcutStroke struct {
	mods ui.Modifiers
	key  ui.Key
}

func parseStroke(value string) shortcutStroke {
	event := shortcutkey.Parse(value)
	return shortcutStroke{key: event.Key, mods: event.Mods}
}

type shortcutSequence struct {
	first shortcutStroke
	until time.Time
}

type shortcutCommand struct {
	first, second shortcutStroke
	run           func()
	action        string
}

func shortcutCommands(overrides map[string][]string, commands map[string]func()) []shortcutCommand {
	var result []shortcutCommand
	for _, action := range desktopkeys.ActionsForPlatform() {
		run := commands[action.ID]
		if run == nil {
			continue
		}
		result = appendShortcutCommands(result, action, desktopkeys.Bindings(overrides, action), run)
	}
	return result
}

func appendShortcutCommands(result []shortcutCommand, action desktopkeys.Action, keys []string, run func()) []shortcutCommand {
	for _, value := range keys {
		normalized, err := desktopkeys.Normalize(value)
		if err != nil {
			continue
		}
		first, second, _ := strings.Cut(normalized, " ")
		result = append(result, shortcutCommand{first: parseStroke(first), second: parseStroke(second), run: run, action: action.ID})
	}
	return result
}

func (s *shortcutSequence) take(stroke shortcutStroke, commands []shortcutCommand) bool {
	command, taken := s.match(stroke, commands)
	if command.run != nil {
		command.run()
	}
	return taken
}

// A prefix consumes the stroke without dispatching an action.
func (s *shortcutSequence) match(stroke shortcutStroke, commands []shortcutCommand) (shortcutCommand, bool) {
	now := time.Now()
	first := s.first
	active := now.Before(s.until)
	*s = shortcutSequence{}
	if active {
		for _, command := range commands {
			if first == command.first && stroke == command.second {
				return command, true
			}
		}
	}
	for _, command := range commands {
		if command.first != stroke {
			continue
		}
		if command.second.key == ui.KeyUnknown {
			return command, true
		}
		s.first, s.until = stroke, now.Add(time.Second)
		return shortcutCommand{}, true
	}
	return shortcutCommand{}, false
}

var shortcutModReplacer = newShortcutModReplacer()

func newShortcutModReplacer() *strings.Replacer {
	super := "Super+"
	if ui.Cmd == ui.Super {
		super = "⌘"
	} else if runtime.GOOS == "windows" {
		super = "Win+"
	}
	return strings.NewReplacer("ctrl+", "Ctrl+", "alt+", nativekey.DisplayLabel("Alt+"), "shift+", "Shift+", "super+", super)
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
			stroke = desktopkeys.Accelerator(stroke)
			at := strings.LastIndexByte(stroke, '+') + 1
			key := stroke[at:]
			switch key {
			case "pageup":
				key = "Page Up"
			case "pagedown":
				key = "Page Down"
			case "left":
				key = "←"
			case "right":
				key = "→"
			case "up":
				key = "↑"
			case "down":
				key = "↓"
			default:
				key = strings.ToUpper(key[:1]) + key[1:]
			}
			stroke = shortcutModReplacer.Replace(stroke[:at]) + key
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
		desktopkeys.Plugins:
		return true
	case desktopkeys.Audit:
		return d.audit != nil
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
				d.setWorkspace("history")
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
			d.requestEntryDelete(id)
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

func (d *viewState) bindKeyboardCommands() {
	c := ui.Current()
	overrides := d.live.config.Config.Desktop.Shortcuts

	actions := desktopkeys.ActionsForPlatform()
	bindings := make([]shortcutCommand, 0, 32)
	for _, action := range actions {
		if !d.hasKeyboardAction(action.ID) {
			continue
		}
		actionID := action.ID
		bindings = appendShortcutCommands(bindings, action, desktopkeys.Bindings(overrides, action), func() { d.runKeyboardAction(actionID) })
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

			ui.Shortcut(stroke.mods, stroke.key, func() {
				if c.ShortcutRepeated() || d.shortcutEditor.id != "" {
					return
				}
				if stroke.mods&(ui.Ctrl|ui.Alt|ui.Super) == 0 && c.FocusTakesText() {
					d.keyboardSequence = shortcutSequence{}
					return
				}
				d.keyboardSequence.take(stroke, bindings)
				d.publishView()
				d.live.wake()
			})
		}
	}
}

func (d *viewState) openHistoryLibrary(id string) {
	d.page, d.nav.Value = "history", id
	d.search.tags, d.search.sources, d.notice = nil, nil, ""
	d.search.favorite = false
	if d.compact {
		d.sidebarHidden = true
	}
}

type shortcutEditor struct {
	id, value, error       string
	mode, holdKey, seconds string
	index                  int // >=0 edits existing binding at index; -1 appends a new binding
	confirm                bool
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

func (d *viewState) editShortcuts(k desktopkit.Kit, cfg *localconfig.Config, commit func()) {
	editor := &d.shortcutEditor
	effective := desktopkeys.ResolvePanelDefaults(cfg.Desktop.Shortcuts)
	conflicts := d.currentGlobalShortcutConflicts()
	conflictByAction, conflictKeySet := globalShortcutConflictIndex(conflicts)
	type group struct {
		id, title string
		actions   []desktopkeys.Action
	}
	groups := []group{
		{id: desktopkeys.Global, title: "全局快捷键"},
		{id: desktopkeys.Stack, title: "悬浮模式（仅悬浮时临时生效）"},
		{id: desktopkeys.Window, title: "主窗口"},
		{id: desktopkeys.History, title: "历史记录"},
		{id: desktopkeys.Panel, title: "快捷面板"},
	}
	for _, action := range desktopkeys.ActionsForPlatform() {
		if action.Scope == desktopkeys.Panel {
			var title string
			switch action.ID {
			case desktopkeys.PanelPaste:
				title = "快捷面板 · 操作"
			case desktopkeys.PanelEscape:
				title = "快捷面板 · 导航"
			case desktopkeys.PanelPreview:
				title = "快捷面板 · 预览"
			case desktopkeys.PanelSelect:
				title = "快捷面板 · 多选"
			case desktopkeys.PanelResult(0, false):
				title = "快捷面板 · 按位置粘贴"
			case desktopkeys.PanelResult(0, true):
				title = "快捷面板 · 按位置纯文本粘贴"
			}
			if title != "" {
				groups = append(groups, group{id: action.ID, title: title})
			}
			g := &groups[len(groups)-1]
			g.actions = append(g.actions, action)
			continue
		}
		for i := range groups {
			if action.Scope == groups[i].id {
				groups[i].actions = append(groups[i].actions, action)
				break
			}
		}
	}
	for _, scope := range groups {
		groupProps := desktopkit.SettingsGroupProps{Title: d.tr(scope.title)}
		if scope.id == desktopkeys.Global && !d.showWaylandShortcutExport() {
			groupProps.Footer = d.tr("点击快捷键或「+」，即可设置组合键或长按单个按键。")
		}
		if scope.id == desktopkeys.Global && len(conflictByAction) > 0 {
			conflictCount := len(conflictByAction)
			groupProps.Trailing = func() {
				settingsPill(k, fmt.Sprintf(d.tr("%d 项冲突"), conflictCount), desktopkit.StatusCritical, true, false)
			}
		}

		k.SettingsGroup(groupProps, func() {
			for i, action := range scope.actions {
				if strings.Contains(action.Label, "%d") {
					action.Label = fmt.Sprintf(d.tr(action.Label), i+1)
				}
				action.Defaults = desktopkeys.Bindings(effective, action)
				d.shortcutSettingsRow(k, cfg, action, conflictByAction[action.ID], conflictKeySet[action.ID], commit)
			}
			if scope.id == desktopkeys.Global {
				d.waylandShortcutExportRow(k, cfg)
				d.globalShortcutConflictFooter(k, len(conflicts))
			}
		}).Key(scope.id)
	}
	k.Button(d.tr("全部恢复默认"), desktopkit.ButtonProps{Disabled: d.live.showBusy() || len(cfg.Desktop.Shortcuts) == 0}).Key("reset-shortcuts").OnClick(func() {
		if d.live.busy {
			return
		}
		defer d.publishView()
		cfg.Desktop.Shortcuts = nil
		*editor = shortcutEditor{}
		commit()
	})
}

func panelToggleBindings(desktop *localconfig.Desktop) []string {
	if keys, ok := desktop.Shortcuts[desktopkeys.TogglePanel]; ok {
		return keys
	}
	if preset := desktop.QuickPanelShortcutForPlatform(); preset != "" {
		return []string{preset}
	}
	return nil
}

func (d *viewState) shortcutSettingsRow(k desktopkit.Kit, cfg *localconfig.Config, action desktopkeys.Action, actionConflicts []string, conflictKeys map[string]bool, commit func()) {
	keys := desktopkeys.Bindings(cfg.Desktop.Shortcuts, action)
	if action.ID == desktopkeys.TogglePanel {
		keys = panelToggleBindings(&cfg.Desktop)
	}
	rowProps := desktopkit.SettingsRowProps{Label: d.tr(action.Label)}
	var labelExtra func()
	var actionConflictKeys map[string]bool
	if action.Scope == desktopkeys.Global && len(actionConflicts) > 0 {
		actionConflictKeys = conflictKeys
		labelExtra = func() {
			settingsPill(k, d.tr("注册冲突"), desktopkit.StatusCritical, true, false)
		}
		rowProps.Description = d.shortcutConflictDescription(keys, actionConflicts, conflictKeys)
	}
	k.SettingsRow(rowProps, labelExtra, func() {
		d.renderShortcutChips(k, cfg, action, keys, actionConflictKeys, commit)
		k.ToolbarIconMenu(desktopkit.ToolbarIconMenuProps{
			Label: d.tr("更多操作"), Icon: desktopkit.IconMore, Disabled: d.live.showBusy(),
			Items: []desktopkit.MenuEntry{
				{ID: "reset", Label: d.tr("恢复默认"), Disabled: d.live.showBusy() || cfg.Desktop.Shortcuts[action.ID] == nil},
				{ID: "clear", Label: d.tr("清除绑定"), Disabled: d.live.showBusy() || len(keys) == 0},
			},
			OnChoose: func(command string) {
				if d.live.busy {
					return
				}
				var keys []string
				switch command {
				case "reset":
				case "clear":
					keys = []string{}
				default:
					return
				}
				if d.applyShortcut(cfg, action.ID, keys) {
					commit()
				}
			},
		}).Key("binding-menu")
	}).Key(action.ID)
}

func (d *viewState) shortcutConflictDescription(keys, actionConflicts []string, conflictKeys map[string]bool) string {
	var okKeys []string
	for _, binding := range keys {
		if !conflictKeys[shortcutBindingKey(binding)] {
			okKeys = append(okKeys, d.shortcutLabel(binding))
		}
	}
	if slices.ContainsFunc(actionConflicts, isShortcutHold) {
		return d.tr("无法监听长按。请检查系统权限和桌面会话。")
	}
	badText := formatShortcutBindings(actionConflicts)
	if len(okKeys) > 0 {
		return fmt.Sprintf(d.tr("%s 已被其他应用占用，当前未生效（%s 正常生效）。"), badText, strings.Join(okKeys, " / "))
	}
	return fmt.Sprintf(d.tr("%s 已被其他应用占用，当前未生效。"), badText)
}

func (d *viewState) globalShortcutConflictFooter(k desktopkit.Kit, count int) {
	if count > 0 {
		settingsFooterBar(k, fmt.Sprintf(d.tr("%d 个全局快捷键注册冲突，可修改快捷键或在关闭占用应用后重试。"), count), true, func() {
			if d.retryGlobalShortcuts != nil {
				k.Button(d.tr("重试注册快捷键"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Icon:     desktopkit.IconRetry,
					Disabled: d.live.showBusy(),
				}).Key("retry-shortcut").OnClick(func() {
					if d.live.busy {
						return
					}
					defer d.publishView()
					d.retryGlobalShortcuts()
				})
			}
		})
	}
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
		// Let the shared validator report duplicate holds, even when both
		// durations match. Deleting one here could silently drop a binding.
		if seen[key] && err == nil {
			continue
		}
		seen[key] = true
		deduped = append(deduped, b)
	}
	return deduped
}

func (d *viewState) renderShortcutChipButton(k desktopkit.Kit, cfg *localconfig.Config, action desktopkeys.Action, label string, keys []string, index int, conflict bool, commit func()) {
	editor := &d.shortcutEditor
	props := desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Label: d.tr("录制快捷键") + " " + label, Disabled: d.live.showBusy()}
	if conflict {
		props.Variant = desktopkit.Destructive
	}
	btn := k.Button(label, props)
	btn.OnClick(func() {
		if d.live.busy {
			return
		}
		defer d.publishView()
		*editor = newShortcutEditor(action, keys, index)
	})
	if editor.id == action.ID && editor.index == index {
		d.recordShortcut(k, cfg, keys, btn, commit)
	}
}

func (d *viewState) renderShortcutChips(k desktopkit.Kit, cfg *localconfig.Config, action desktopkeys.Action, keys []string, conflictKeys map[string]bool, commit func()) {
	row := ui.Row().Style(style.Gap(6), style.Align(style.Center), style.Justify(style.End))
	// Hold labels can be longer than two ordinary chords combined.
	if len(keys) > 2 || (action.Scope == desktopkeys.Global && slices.ContainsFunc(keys, isShortcutHold)) {
		row.Style(style.Wrap(true)).Style(style.MinWidth(0))
	} else {
		row.Style(style.Shrink(0))
	}
	row.Children(func() {
		if len(keys) == 0 {
			d.renderShortcutChipButton(k, cfg, action, d.tr("关闭"), keys, -1, false, commit)
			return
		}
		for i, binding := range keys {
			label := d.shortcutLabel(binding)
			isConflict := conflictKeys[shortcutBindingKey(binding)]

			d.renderShortcutChipButton(k, cfg, action, label, keys, i, isConflict, commit)
		}
		if len(keys) < 8 {
			d.renderShortcutChipButton(k, cfg, action, "+", keys, -1, false, commit)
		}
	})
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
	if stroke := shortcutkey.Record(key); stroke != "" {
		if strings.Contains(editor.value, " ") {
			editor.value = ""
		}
		editor.value = strings.TrimSpace(editor.value + " " + stroke)
		editor.error = ""
	}
	return true
}

func (d *viewState) recordShortcut(k desktopkit.Kit, cfg *localconfig.Config, currentKeys []string, trigger ui.Element, commit func()) {
	c := ui.Current()
	editor := &d.shortcutEditor
	open := ui.NewSignal(true)
	draft := ui.NewSignal(*editor)
	wayland := editor.mode != "" && d.showWaylandShortcutExport()
	canSave := func(e shortcutEditor) bool {
		return e.id != "" && (!wayland || e.mode != "hold") && e.binding() != ""
	}
	save := func() {
		editor.confirm = false
		if d.live.busy || !canSave(*editor) {
			return
		}
		if d.applyShortcut(cfg, editor.id, mergeShortcutBinding(currentKeys, editor.index, editor.binding())) {
			open.Set(false)
			commit()
		} else {
			draft.Set(*editor)
		}
	}
	ui.Watch(open.Get, func(shown, previously bool) {
		if !shown && previously {
			*editor = shortcutEditor{}
			d.publishView()
		}
	})
	ui.PopoverBase(trigger, open, func(panel ui.Element) {
		panel.Style(style.Width(284), style.MaxWidth(func() float32 { return c.Size().Get().Width * .92 }),
			style.Radius(10), style.Padding(10, 12), style.Gap(8), style.Background(k.Color("background-primary-default")),
			style.BorderWidth(1), style.BorderColor(k.Color("border-button-default"))).Label(d.tr("录制快捷键"))
		strokes := func() { d.recordShortcutStrokes(k, draft, open, save) }
		if editor.mode == "" {
			strokes()
		} else {
			panel.Style(style.Width(348))
			d.globalShortcutEditor(k, draft, strokes, save)
		}
		d.shortcutEditorMessage(k, draft)
		ui.Row().Key("actions").Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			if editor.index >= 0 && editor.index < len(currentKeys) {
				k.Button(d.tr("移除"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: d.live.showBusy()}).
					Key("remove").OnClick(func() {
					if d.live.busy {
						return
					}
					removed := slices.Delete(slices.Clone(currentKeys), editor.index, editor.index+1)
					if d.applyShortcut(cfg, editor.id, removed) {
						open.Set(false)
						commit()
					}
				})
			}
			if editor.mode != "" {
				k.Button(d.tr("取消"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).
					Key("cancel").OnClick(func() { open.Set(false) })
			}
			native := boardui.Kit{Dark: k.Dark, Colors: k.Colors}
			native.DressButtonLive(ui.ButtonBase().Key("save"), func() string { return d.tr("确认") }, func() boardui.ButtonProps {
				return boardui.ButtonProps{Variant: "primary", Size: "small", Disabled: d.live.showBusy() || !canSave(draft.Get())}
			}).OnClick(save)
		})
	}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 6})
}

func (d *viewState) recordShortcutStrokes(k desktopkit.Kit, draft *ui.Signal[shortcutEditor], open *ui.Signal[bool], save func()) {
	editor := &d.shortcutEditor
	target := ui.Row().Key("keys").Style(style.Wrap(true), style.Gap(6), style.Align(style.Center), style.MinHeight(30)).
		Focusable().AutoFocus().Role(ui.RoleGroup).Label(d.tr("按下一组或两组组合键"))
	target.OnClick(func() { target.Focus() })
	target.OnKey(func(key ui.KeyEvent) bool {
		taken := handleShortcutRecordInput(editor, ui.InputEvent{
			Kind: ui.InputKeyDown, Key: key.Key, Mods: key.Mods, Code: key.Code, Physical: key.Physical, Repeat: key.Repeat,
		})
		switch {
		case editor.id == "":
			open.Set(false)
		case editor.confirm:
			save()
		default:
			draft.Set(*editor)
		}
		return taken
	})
	target.Children(func() { d.recordedShortcutPreview(k, draft) })
}

func (d *viewState) recordedShortcutPreview(k desktopkit.Kit, draft *ui.Signal[shortcutEditor]) {
	ui.DynamicOn(func() string { return draft.Get().value }, func(value string) {
		first, second, _ := strings.Cut(value, " ")
		if first == "" {
			ui.Text(d.tr("按下组合键")).Style(style.FontSize(12), style.TextColor(k.Color("text-secondary")))
			return
		}
		recordedShortcutKey(k, first)
		if second != "" {
			ui.Text("→").Key("sequence-arrow").Style(style.FontSize(12), style.TextColor(k.Color("text-tertiary"))).AccessHidden(true)
			recordedShortcutKey(k, second)
		}
	})

}

func (d *viewState) applyShortcut(cfg *localconfig.Config, id string, keys []string) bool {
	next := make(map[string][]string, len(cfg.Desktop.Shortcuts)+1)
	maps.Copy(next, cfg.Desktop.Shortcuts)
	if keys == nil {
		delete(next, id)
	} else {
		next[id] = keys
	}
	// A replacement must also respect defaults visible before this edit.
	effective := desktopkeys.ResolvePanelDefaults(cfg.Desktop.Shortcuts)
	check := maps.Clone(next)
	for key, value := range effective {
		if _, set := cfg.Desktop.Shortcuts[key]; !set && key != id {
			check[key] = value
		}
	}
	if err := desktopkeys.Validate(check, cfg.Desktop.QuickPanelShortcutForPlatform()); err != nil {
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

func recordedShortcutKey(k desktopkit.Kit, stroke string) {
	ui.Row().Style(style.Height(26), style.Padding(0, 8, 0, 8), style.Radius(5), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")), style.Background(k.SubtleCardSurface()), style.Align(style.Center)).Children(func() {
		ui.Text(formatShortcutBindings([]string{stroke})).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true))
	})
}
