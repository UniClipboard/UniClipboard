package settings

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type shortcutEditor struct {
	id, value, error       string
	mode, holdKey, seconds string
	index                  int // >=0 edits an existing binding; negative indices identify add buttons
	confirm                bool
}

func (d *Page) currentGlobalShortcutConflicts() []desktopmodel.ShortcutConflict {
	if d.host.Native.Conflicts == nil {
		return nil
	}
	return d.host.Native.Conflicts()
}

func (d *Page) hasGlobalShortcutConflicts() bool {
	return len(d.currentGlobalShortcutConflicts()) > 0
}

func shortcutBindingKey(raw string) string {
	if norm, err := desktopkeys.Normalize(raw); err == nil {
		return desktopkeys.Physical(norm)
	}
	return strings.ToLower(strings.TrimSpace(raw))
}

func globalShortcutConflictIndex(conflicts []desktopmodel.ShortcutConflict) (map[string][]string, map[string]map[string]bool) {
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

type shortcutGroup struct {
	id, title string
	actions   []desktopkeys.Action
}

func shortcutGroups(actions []desktopkeys.Action) []shortcutGroup {
	groups := []shortcutGroup{
		{id: desktopkeys.Global, title: "全局快捷键"},
		{id: desktopkeys.Stack, title: "悬浮模式（仅悬浮时临时生效）"},
		{id: desktopkeys.Window, title: "主窗口"},
		{id: desktopkeys.History, title: "历史记录"},
		{id: desktopkeys.Panel, title: "快捷面板"},
	}
	for _, action := range actions {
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
				groups = append(groups, shortcutGroup{id: action.ID, title: title})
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
	return groups
}

func (d *Page) editShortcuts(k desktopkit.Kit, cfg *form.Fields, save func(form.Edit)) {
	commit := func() { save(d.sessions.Policy.Shortcuts(cfg.Desktop.Shortcuts)) }
	modes := desktopkeys.LayoutModes(cfg.Desktop)
	if !slices.Contains(modes, d.layoutMode) {
		d.layoutMode = modes[0]
	}
	custom := desktopkeys.LayoutID(cfg.Desktop) != desktopkeys.Default
	actions := d.layoutEditorActions(cfg)
	effective := desktopkeys.ResolvePanelDefaults(cfg.Desktop.Shortcuts)
	conflicts := d.currentGlobalShortcutConflicts()
	conflictByAction, conflictKeySet := globalShortcutConflictIndex(conflicts)
	for _, scope := range shortcutGroups(actions) {
		if len(scope.actions) == 0 {
			continue
		}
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
			if scope.id == desktopkeys.Stack && d.showWaylandShortcutExport() && !d.wayland.result.StackShortcuts {
				settingsNoteRow(k, d.tr("Wayland 不支持悬浮栈临时快捷键。请使用悬浮栈控制栏粘贴。"))
				return
			}
			for i, action := range scope.actions {
				if strings.Contains(action.Label, "%d") {
					action.Label = fmt.Sprintf(d.tr(action.Label), i+1)
				}
				if custom && action.Scope == desktopkeys.Panel {
					d.shortcutSettingsRow(k, cfg, action, nil, nil, func() {
						save(d.sessions.Policy.PanelLayouts(cfg.Desktop.QuickPanelLayout, cfg.Desktop.QuickPanelLayouts))
					})
					continue
				}
				action.Defaults = desktopkeys.Bindings(effective, action)
				d.shortcutSettingsRow(k, cfg, action, conflictByAction[action.ID], conflictKeySet[action.ID], commit)
			}
			if scope.id == desktopkeys.Global {
				d.waylandShortcutExportRow(k, cfg)
				d.globalShortcutConflictFooter(k, len(conflicts))
			}
		}).Key(scope.id)
		if scope.id == desktopkeys.Global {
			liveSettingsGroup(k, "panel-layout", d.tr("快捷面板"), func() { d.layoutSelector(k, cfg, save, true) })
		}
	}
	d.resetBindings(k, cfg, save, commit, custom)
}

func (d *Page) layoutEditorActions(cfg *form.Fields) []desktopkeys.Action {
	actions := desktopkeys.ActionsForPlatform()
	if desktopkeys.LayoutID(cfg.Desktop) == desktopkeys.Default {
		return actions
	}
	list := make([]desktopkeys.Action, 0, len(actions))
	for _, a := range actions {
		if a.Scope != desktopkeys.Panel {
			list = append(list, a)
		}
	}
	return append(list, desktopkeys.LayoutActions(cfg.Desktop, d.layoutMode)...)
}

func (d *Page) resetBindings(k desktopkit.Kit, cfg *form.Fields, save func(form.Edit), commit func(), custom bool) {
	if custom {
		name := cfg.Desktop.QuickPanelLayout
		k.Button(d.tr("恢复布局默认键位"), desktopkit.ButtonProps{Disabled: d.host.ShowBusy() || len(cfg.Desktop.QuickPanelLayouts[name].Modes) == 0}).Key("reset-layout").OnClick(func() {
			if d.host.Busy() {
				return
			}
			layouts := maps.Clone(cfg.Desktop.QuickPanelLayouts)
			l := layouts[name]
			l.Modes = nil
			layouts[name] = l
			d.EndRecording()
			save(d.sessions.Policy.PanelLayouts(name, layouts))
		})
		return
	}
	k.Button(d.tr("全部恢复默认"), desktopkit.ButtonProps{Disabled: d.host.ShowBusy() || len(cfg.Desktop.Shortcuts) == 0}).Key("reset-shortcuts").OnClick(func() {
		if d.host.Busy() {
			return
		}
		defer d.host.Publish()
		cfg.Desktop.Shortcuts = nil
		d.EndRecording()
		commit()
	})
}

func (d *Page) shortcutSettingsRow(k desktopkit.Kit, cfg *form.Fields, action desktopkeys.Action, actionConflicts []string, conflictKeys map[string]bool, commit func()) {
	bindings := cfg.Desktop.Shortcuts
	if action.Scope == desktopkeys.Panel && desktopkeys.LayoutID(cfg.Desktop) != desktopkeys.Default {
		bindings = cfg.Desktop.QuickPanelLayouts[cfg.Desktop.QuickPanelLayout].Modes[d.layoutMode]
	}
	keys := desktopkeys.Bindings(bindings, action)
	if action.ID == desktopkeys.TogglePanel {
		keys = keycap.PanelBindings(&cfg.Desktop)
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
		if keycap.Mac && len(keys) == 1 && !isShortcutHold(keys[0]) {
			rowProps.Description = ""
		}
	}
	k.SettingsRow(rowProps, labelExtra, func() {
		d.renderShortcutChips(k, cfg, action, keys, actionConflictKeys, commit)
		k.ToolbarIconMenu(desktopkit.ToolbarIconMenuProps{
			Label: d.tr("更多操作"), Icon: desktopkit.IconMore, Disabled: d.host.ShowBusy(),
			Items: []desktopkit.MenuEntry{
				{ID: "reset", Label: d.tr("恢复默认"), Disabled: d.host.ShowBusy() || bindings[action.ID] == nil},
				{ID: "clear", Label: d.tr("清除绑定"), Disabled: d.host.ShowBusy() || len(keys) == 0},
			},
			OnChoose: func(command string) {
				if d.host.Busy() {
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

func (d *Page) shortcutConflictDescription(keys, actionConflicts []string, conflictKeys map[string]bool) string {
	var okKeys []string
	for _, binding := range keys {
		if !conflictKeys[shortcutBindingKey(binding)] {
			okKeys = append(okKeys, keycap.Label(binding, d.tr))
		}
	}
	if slices.ContainsFunc(actionConflicts, isShortcutHold) {
		return d.tr("无法监听长按。请检查系统权限和桌面会话。")
	}
	badText := keycap.Compact(keycap.Bindings(actionConflicts))
	if len(okKeys) > 0 {
		return fmt.Sprintf(d.tr("%s 已被其他应用占用，当前未生效（%s 正常生效）。"), badText, strings.Join(okKeys, " / "))
	}
	return fmt.Sprintf(d.tr("%s 已被其他应用占用，当前未生效。"), badText)
}

func (d *Page) globalShortcutConflictFooter(k desktopkit.Kit, count int) {
	if count > 0 {
		settingsFooterBar(k, fmt.Sprintf(d.tr("%d 个全局快捷键注册冲突，可修改快捷键或在关闭占用应用后重试。"), count), true, func() {
			if d.host.Native.RetryShortcuts != nil {
				k.Button(d.tr("重试注册快捷键"), desktopkit.ButtonProps{
					Size:     desktopkit.SizeSmall,
					Icon:     desktopkit.IconRetry,
					Disabled: d.host.ShowBusy(),
				}).Key("retry-shortcut").OnClick(func() {
					if d.host.Busy() {
						return
					}
					defer d.host.Publish()
					d.host.Native.RetryShortcuts()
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

func (d *Page) renderShortcutChipButton(k desktopkit.Kit, cfg *form.Fields, action desktopkeys.Action, label string, keys []string, index int, conflict bool, commit func()) {
	editor := &d.shortcutEditor
	props := desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Label: d.tr("录制快捷键") + " " + label, Disabled: d.host.ShowBusy()}
	if d.nav.Value == "quickPanel" && action.ID == desktopkeys.TogglePanel && index >= 0 {
		props.Variant, props.Icon = desktopkit.Primary, desktopkit.IconEdit
		if conflict {
			props.Variant = desktopkit.Destructive
		}
		if !isShortcutHold(keys[index]) {
			strokes := strings.Fields(keys[index])
			for i, stroke := range strokes {
				strokes[i] = keycap.Compact(keycap.Label(stroke, d.tr))
			}
			label = strings.Join(strokes, " → ")
		}
	} else if conflict && !keycap.Mac {
		props.Variant = desktopkit.Destructive
	} else if keycap.Mac && len(keys) > 0 {
		props.Variant = desktopkit.Subtle
	}
	if props.Variant == desktopkit.Subtle && index >= 0 {
		ink := k.Color("text-primary")
		if conflict {
			ink = k.Color("text-error-primary")
		}
		props.Content = func() { keycap.Binding(keys[index], ink, d.tr) }
	}
	btn := k.Button(label, props)
	if props.Variant == desktopkit.Subtle {
		// Keep the same hit target and row height as the disabled and conflict states.
		btn.Style(style.Height(32), style.MinWidth(32), style.Padding(0, 4))
	}
	btn.OnClick(func() {
		if d.host.Busy() {
			return
		}
		defer d.host.Publish()
		*editor = newShortcutEditor(action, keys, index)
	})
	if editor.id == action.ID && editor.index == index {
		d.recordShortcut(k, cfg, keys, btn, commit)
	}
}

func (d *Page) renderShortcutChips(k desktopkit.Kit, cfg *form.Fields, action desktopkeys.Action, keys []string, conflictKeys map[string]bool, commit func()) {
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
			label := keycap.Label(binding, d.tr)
			isConflict := conflictKeys[shortcutBindingKey(binding)]

			render := func() { d.renderShortcutChipButton(k, cfg, action, label, keys, i, isConflict, commit) }
			if keycap.Mac && i > 0 {
				// Keep the separator with its binding when a long row wraps.
				ui.Row().Style(style.Align(style.Center), style.Gap(6), style.NoShrink(true)).Children(func() {
					ui.Text("/").Style(style.FontSize(13), style.TextColor(k.Color("text-secondary"))).AccessHidden(true)
					render()
				})
			} else {
				render()
			}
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

func (d *Page) recordShortcut(k desktopkit.Kit, cfg *form.Fields, currentKeys []string, trigger ui.Element, commit func()) {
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
		if d.host.Busy() || !canSave(*editor) {
			return
		}
		if d.applyShortcut(cfg, editor.id, mergeShortcutBinding(currentKeys, editor.index, editor.binding())) {
			open.Set(false)
			commit()
		} else {
			draft.Set(*editor)
		}
	}
	remove := func() {
		if d.host.Busy() {
			return
		}
		removed := slices.Delete(slices.Clone(currentKeys), editor.index, editor.index+1)
		if d.applyShortcut(cfg, editor.id, removed) {
			open.Set(false)
			commit()
		}
	}
	ui.Watch(open.Get, func(shown, previously bool) {
		if !shown && previously {
			*editor = shortcutEditor{}
			d.host.Publish()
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
				k.Button(d.tr("移除"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: d.host.ShowBusy()}).
					Key("remove").OnClick(remove)
			}
			if editor.mode != "" {
				k.Button(d.tr("取消"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).
					Key("cancel").OnClick(func() { open.Set(false) })
			}
			native := boardui.Kit{Dark: k.Dark, Colors: k.Colors}
			native.DressButtonLive(ui.ButtonBase().Key("save"), func() string { return d.tr("确认") }, func() boardui.ButtonProps {
				return boardui.ButtonProps{Variant: "primary", Size: "small", Disabled: d.host.ShowBusy() || !canSave(draft.Get())}
			}).OnClick(save)
		})
	}, ui.Placement{Side: ui.SideBottom, Align: style.End, Offset: 6})
}

func (d *Page) recordShortcutStrokes(k desktopkit.Kit, draft *ui.Signal[shortcutEditor], open *ui.Signal[bool], save func()) {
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

func (d *Page) recordedShortcutPreview(k desktopkit.Kit, draft *ui.Signal[shortcutEditor]) {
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

func (d *Page) applyShortcut(cfg *form.Fields, id string, keys []string) bool {
	var err error
	if strings.HasPrefix(id, "quickPanel.") && desktopkeys.LayoutID(cfg.Desktop) != desktopkeys.Default {
		next, e := form.WithPanelShortcut(cfg.Desktop, d.layoutMode, id, keys)
		err = e
		if err == nil {
			cfg.Desktop.QuickPanelLayouts = next
		}
	} else {
		next, e := form.WithShortcut(cfg.Desktop, id, keys)
		err = e
		if err == nil {
			cfg.Desktop.Shortcuts = next
		}
	}
	if err != nil {
		message := d.tr("此快捷键与现有绑定冲突。")
		if d.shortcutEditor.id == id {
			d.shortcutEditor.error = message
		} else {
			d.host.ReportConflict(message)
			d.host.Toasts.Warning(message, desktopkit.ToastOptions{ID: "shortcut-conflict"})
		}
		return false
	}
	d.shortcutEditor = shortcutEditor{}
	return true
}

func recordedShortcutKey(k desktopkit.Kit, stroke string) {
	if keycap.Mac {
		keycap.Draw(keycap.Bindings([]string{stroke}), k.ControlInk())
		return
	}
	ui.Row().Style(style.Height(26), style.Padding(0, 8, 0, 8), style.Radius(5), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")), style.Background(k.SubtleCardSurface()), style.Align(style.Center)).Children(func() {
		ui.Text(keycap.Bindings([]string{stroke})).Style(style.FontSize(12), style.FontWeight(600), style.SingleLine(true))
	})
}

func (d *Page) layoutSelector(k desktopkit.Kit, cfg *form.Fields, save func(form.Edit), edit bool) {
	id := desktopkeys.LayoutID(cfg.Desktop)
	modes := desktopkeys.LayoutModes(cfg.Desktop)
	if !slices.Contains(modes, d.layoutMode) {
		d.layoutMode = modes[0]
	}
	items := []desktopkit.SelectItem{{Value: desktopkeys.Default, Label: "Default"}, {Value: desktopkeys.Vim, Label: "Vim"}}
	for _, key := range slices.Sorted(maps.Keys(cfg.Desktop.QuickPanelLayouts)) {
		if key == desktopkeys.Vim {
			continue
		}
		name := cfg.Desktop.QuickPanelLayouts[key].Name
		if name == "" {
			name = key
		}
		items = append(items, desktopkit.SelectItem{Value: key, Label: name})
	}
	label := d.tr("快捷键布局")
	k.SettingsRow(desktopkit.SettingsRowProps{Label: label}, nil, func() {
		k.Select(desktopkit.SelectProps{Label: label, Items: items, Disabled: d.host.ShowBusy(), Value: desktopkit.SettingValue(id, func(next string) {
			if d.host.Busy() || next == id {
				return
			}
			candidate := cfg.Desktop
			candidate.QuickPanelLayout = next
			if desktopkeys.ValidateLayouts(candidate) != nil {
				d.host.ReportConflict(d.tr("此快捷键与现有绑定冲突。"))
				return
			}
			d.EndRecording()
			d.layoutMode = ""
			save(d.sessions.Policy.PanelLayouts(next, candidate.QuickPanelLayouts))
		})}).Key("layout")
	}).Key("panel-layout-picker")
	if edit && len(modes) > 1 {
		k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("编辑模式键位")}, nil, func() {
			for _, mode := range modes {
				panelChoice(k, strings.ToUpper(mode), d.layoutMode == mode, desktopkit.ButtonProps{Disabled: d.host.ShowBusy()}).Key(mode).OnClick(func() {
					if d.host.Busy() || d.layoutMode == mode {
						return
					}
					d.EndRecording()
					d.layoutMode = mode
					d.host.Publish()
				})
			}
		}).Key("panel-mode")
	}
}
