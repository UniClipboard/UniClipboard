package settings

import (
	"fmt"
	"runtime"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/internal/preferences"
)

func (d *Page) quickPanelShortcutSettings(k desktopkit.Kit, cfg *form.Fields, save func(form.Edit)) {
	commit := func() { save(d.sessions.Policy.Shortcuts(cfg.Desktop.Shortcuts)) }
	conflicts, failed := globalShortcutConflictIndex(d.currentGlobalShortcutConflicts())
	keys := keycap.PanelBindings(&cfg.Desktop)
	action := desktopkeys.Action{ID: desktopkeys.TogglePanel, Scope: desktopkeys.Global}
	panelConflicts := conflicts[action.ID]
	count := len(panelConflicts)
	k.SettingsGroup(desktopkit.SettingsGroupProps{
		Title: d.tr("打开方式"),
		Trailing: func() {
			k.Button(d.tr("预览快捷面板"), desktopkit.ButtonProps{
				Icon: desktopkit.IconQuickPanel, Size: desktopkit.SizeSmall,
				Disabled: d.host.Native.OpenPanel == nil,
			}).Key("open-quick-panel").OnClick(func() {
				if d.host.Native.OpenPanel != nil {
					d.host.Native.OpenPanel()
					d.host.Publish()
				}
			})
		},
	}, func() {
		d.panelCombinations(k, cfg, action, keys, failed[action.ID], commit)
		hint := fmt.Sprintf(d.tr("例如，长按 %s %s 秒。"), keycap.HoldKey("ctrl"), suggestedHoldSeconds(action.ID))
		if slices.ContainsFunc(keys, isShortcutHold) {
			hint = d.tr("点击已设置的按键可调整时长或移除。")
		}
		wayland := d.showWaylandShortcutExport()
		if wayland {
			hint = d.tr("Wayland 不支持长按快捷键。")
		}
		k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("长按单键"), Description: hint}, nil, func() {
			for i, binding := range keys {
				if isShortcutHold(binding) {
					d.renderShortcutChipButton(k, cfg, action, keycap.Label(binding, d.tr), keys, i, failed[action.ID][shortcutBindingKey(binding)], commit)
				}
			}
			if !wayland {
				d.panelAddButton(k, cfg, action, keys, d.tr("添加长按"), true, commit)
			}
		}).Key("hold")
		d.panelDoubleTap(k, cfg, save)
		if count > 0 {
			settingsNoteRow(k, d.shortcutConflictDescription(keys, panelConflicts, failed[action.ID]))
		}
	}).Key("shortcut")

	liveSettingsGroup(k, "panel-other-shortcuts", d.tr("其他打开方式"), func() {
		for _, a := range desktopkeys.ActionsForPlatform() {
			if a.ID != desktopkeys.ShowFavorites && a.ID != desktopkeys.TogglePanelKeepFocus {
				continue
			}
			count += len(conflicts[a.ID])
			if len(cfg.Desktop.Shortcuts[a.ID]) == 0 {
				k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr(a.Label)}, nil, func() {
					d.panelAddButton(k, cfg, a, nil, d.tr("添加快捷键"), false, commit)
				}).Key(a.ID)
				continue
			}
			d.shortcutSettingsRow(k, cfg, a, conflicts[a.ID], failed[a.ID], commit)
		}
		d.globalShortcutConflictFooter(k, count)
	})
}

func panelPresets() []string {
	presets := []string{preferences.DefaultQuickPanelShortcut()}
	if runtime.GOOS == "windows" {
		presets = append(presets, "Win+V")
	}
	return append(presets, "Ctrl+`", "CmdOrCtrl+Shift+Space", keycap.PlatformLabel("Ctrl+Alt+V", "Cmd+Ctrl+V"))
}

// Offer unused presets for the two alternative opening actions. As with
// hold suggestions, choosing one fills the draft without saving it.
func (d *Page) panelSuggestions(k desktopkit.Kit, draft *ui.Signal[shortcutEditor]) {
	editor := &d.shortcutEditor
	if d.nav.Value != "quickPanel" || editor.index >= 0 || (editor.id != desktopkeys.ShowFavorites && editor.id != desktopkeys.TogglePanelKeepFocus) {
		return
	}
	desktop := d.sessions.Policy.View().Config.Desktop
	existing := desktop.Shortcuts[editor.id]
	var choices []string
	for _, preset := range panelPresets() {
		next := mergeShortcutBinding(existing, -1, preset)
		if len(next) == len(existing) {
			continue
		}
		if _, err := form.WithShortcut(desktop, editor.id, next); err == nil {
			choices = append(choices, preset)
			if len(choices) == 2 {
				break
			}
		}
	}
	if len(choices) == 0 {
		return
	}
	ui.Row().Key("presets").Style(style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(func() {
		k.Text(d.tr("推荐"), secondary)
		for _, preset := range choices {
			label := keycap.Compact(keycap.Label(preset, d.tr))
			k.Button(label, desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Label: d.tr("推荐") + " " + label}).Key(preset).OnClick(func() {
				editor.value, editor.error = preset, ""
				draft.Set(*editor)
			})
		}
	})
}

// BoardUI secondary buttons have a border. Reserve the same space when
// selected so a change cannot move the next button or wrap the row.
func panelChoice(k desktopkit.Kit, label string, selected bool, props desktopkit.ButtonProps) ui.Element {
	props.Size = desktopkit.SizeSmall
	if selected && props.Variant != desktopkit.Destructive {
		props.Variant = desktopkit.Primary
	}
	button := k.Button(label, props).Role(ui.RoleToggleButton).Checked(func() bool { return selected })
	if selected {
		button.Style(style.BorderWidth(boardui.Number("button-secondary-border")), style.BorderColor(style.Transparent))
	}
	return button
}

// Match physical keys so presets and recordings represent the same switch.
// Preserve the order and spelling of every other binding, including holds.
func (d *Page) panelCombinations(k desktopkit.Kit, cfg *form.Fields, action desktopkeys.Action, keys []string, failed map[string]bool, commit func()) {
	ui.Column().Key("combinations").Style(style.Gap(10), style.Padding(12, 16), style.MinWidth(0)).Children(func() {
		ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(8)).Children(func() {
			k.Text(d.tr("组合键"), desktopkit.TextProps{Emphasized: true})
			k.Text(d.tr("可多选，再次点击取消。"), secondary)
		})
		ui.Row().Style(style.Align(style.Center), style.Wrap(true), style.Gap(8), style.MinWidth(0)).Children(func() {
			// Index once, then consume the presets. The remaining keys are custom.
			active := make(map[string]bool, len(keys))
			for _, binding := range keys {
				if !isShortcutHold(binding) {
					active[shortcutBindingKey(binding)] = true
				}
			}
			for _, preset := range panelPresets() {
				physical := shortcutBindingKey(preset)
				selected := active[physical]
				delete(active, physical)
				d.panelPresetButton(k, cfg, keys, preset, selected, failed[physical], commit)
			}
			for i, binding := range keys {
				if active[shortcutBindingKey(binding)] {
					d.renderShortcutChipButton(k, cfg, action, keycap.Label(binding, d.tr), keys, i, failed[shortcutBindingKey(binding)], commit)
				}
			}
			d.panelAddButton(k, cfg, action, keys, d.tr("自定义"), false, commit)
		})
	})
}

func (d *Page) panelPresetButton(k desktopkit.Kit, cfg *form.Fields, keys []string, preset string, selected, conflict bool, commit func()) {
	label := keycap.Compact(keycap.Label(preset, d.tr))
	props := desktopkit.ButtonProps{
		Label:    d.tr("组合键") + " " + label,
		Disabled: d.host.ShowBusy() || !selected && len(keys) >= 8,
	}
	if selected && conflict {
		props.Variant = desktopkit.Destructive
	}
	panelChoice(k, label, selected, props).Key(preset).OnClick(func() {
		if d.host.Busy() || !selected && len(keys) >= 8 {
			return
		}
		next := slices.Clone(keys)
		if selected {
			physical := shortcutBindingKey(preset)
			next = slices.DeleteFunc(next, func(b string) bool { return shortcutBindingKey(b) == physical })
		} else {
			next = append(next, preset)
		}
		if d.applyShortcut(cfg, desktopkeys.TogglePanel, next) {
			commit()
		}
	})
}

func (d *Page) panelAddButton(k desktopkit.Kit, cfg *form.Fields, action desktopkeys.Action, keys []string, label string, hold bool, commit func()) {
	// Both add controls append to the same list. Keep the popover anchored
	// to its opener even if the user changes tabs while editing a draft.
	index := -1
	if hold {
		index = -2
	}
	name := label
	if action.Label != "" {
		name = d.tr(action.Label) + " · " + label
	}
	btn := k.Button(label, desktopkit.ButtonProps{Label: name, Size: desktopkit.SizeSmall, Icon: desktopkit.IconAdd, Disabled: d.host.ShowBusy() || len(keys) >= 8}).Key(label)
	btn.OnClick(func() {
		if d.host.Busy() || len(keys) >= 8 {
			return
		}
		d.shortcutEditor = newShortcutEditor(action, keys, index)
		if hold {
			d.shortcutEditor.mode = "hold"
		}
		d.host.Publish()
	})
	if d.shortcutEditor.id == action.ID && d.shortcutEditor.index == index {
		d.recordShortcut(k, cfg, keys, btn, commit)
	}
}

func (d *Page) panelDoubleTap(k desktopkit.Kit, cfg *form.Fields, save func(form.Edit)) {
	current := cfg.Desktop.QuickPanelDoubleTap
	wayland := d.showWaylandShortcutExport()
	hint := d.tr("快速连按两次同一个键。")
	if wayland {
		hint = d.tr("Wayland 不支持双击修饰键。")
	}
	k.SettingsRow(desktopkit.SettingsRowProps{Label: d.tr("双击修饰键"), Description: hint}, nil, func() {
		for _, item := range []desktopkit.SelectItem{
			{Value: "", Label: d.tr("关闭")}, {Value: "control", Label: keycap.HoldKey("ctrl")},
			{Value: "alt", Label: keycap.HoldKey("alt")}, {Value: "meta", Label: keycap.HoldKey("super")},
		} {
			selected := current == item.Value
			props := desktopkit.ButtonProps{
				Label:    d.tr("双击修饰键") + " " + item.Label,
				Disabled: d.host.ShowBusy() || wayland && item.Value != "",
			}
			panelChoice(k, item.Label, selected, props).Key("tap-" + item.Value).OnClick(func() {
				if d.host.Busy() || selected {
					return
				}
				save(d.sessions.Policy.PanelActivation(cfg.Desktop.QuickPanelShortcut, item.Value, cfg.Desktop.QuickPanelCache))
			})
		}
	}).Key("double-tap")
}
