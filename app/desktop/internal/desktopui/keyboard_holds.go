package desktopui

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

func isShortcutHold(binding string) bool {
	hold, _ := desktopkeys.ParseHold(binding)
	return hold.Key != ""
}

func suggestedHoldSeconds(actionID string) string {
	switch actionID {
	case desktopkeys.TogglePanel, desktopkeys.TogglePanelKeepFocus, desktopkeys.ShowFavorites:
		return "0.5"
	default:
		return "2"
	}
}

func newShortcutEditor(action desktopkeys.Action, keys []string, index int) shortcutEditor {
	editor := shortcutEditor{id: action.ID, index: index}
	if action.Scope != desktopkeys.Global {
		return editor
	}
	editor.mode, editor.holdKey, editor.seconds = "keys", "ctrl", suggestedHoldSeconds(action.ID)
	if index >= 0 && index < len(keys) {
		if hold, _ := desktopkeys.ParseHold(keys[index]); hold.Key != "" {
			editor.mode, editor.holdKey, editor.seconds = "hold", hold.Key, holdSeconds(hold.Duration)
		}
	}
	return editor
}

// Preserve all fractional digits of holds loaded from the configuration file.
func holdSeconds(duration time.Duration) string {
	seconds := fmt.Sprintf("%d.%09d", duration/time.Second, duration%time.Second)
	return strings.TrimSuffix(strings.TrimRight(seconds, "0"), ".")
}

func (e shortcutEditor) binding() string {
	if e.mode != "hold" {
		return e.value
	}
	seconds := strings.ReplaceAll(strings.TrimSpace(e.seconds), ",", ".")
	_, fraction, _ := strings.Cut(seconds, ".")
	if len(fraction) > 9 || strings.Trim(seconds, "0123456789.") != "" {
		return ""
	}
	duration, err := time.ParseDuration(seconds + "s")
	if err != nil || duration <= 0 {
		return ""
	}
	return "hold:" + e.holdKey + ":" + duration.String()
}

func holdKeyLabel(key string) string {
	switch key {
	case "super":
		switch runtime.GOOS {
		case "darwin":
			return "Cmd"
		case "windows":
			return "Win"
		}
	case "alt":
		return shortcutkey.DisplayLabel("Alt")
	case "pageup":
		return "Page Up"
	case "pagedown":
		return "Page Down"
	}
	name := desktopkeys.Accelerator(key)
	return strings.ToUpper(name[:1]) + name[1:]
}

func (d *viewState) shortcutLabel(binding string) string {
	if hold, _ := desktopkeys.ParseHold(binding); hold.Key != "" {
		return fmt.Sprintf(d.tr("长按 %s %s 秒"), holdKeyLabel(hold.Key), holdSeconds(hold.Duration))
	}
	return formatShortcutBindings([]string{binding})
}

// Modifier-only presses do not consistently reach key-down handlers. Offer
// the same single-key vocabulary as the configuration file on every platform.
func holdKeyChoices() []desktopkit.SelectItem {
	keys := []string{"ctrl", "super", "alt", "shift"}
	keys = append(keys, desktopkeys.NamedKeys...)
	for _, key := range "abcdefghijklmnopqrstuvwxyz0123456789" {
		keys = append(keys, string(key))
	}
	items := make([]desktopkit.SelectItem, 0, len(keys))
	for _, key := range keys {
		items = append(items, desktopkit.SelectItem{Value: key, Label: holdKeyLabel(key)})
	}
	return items
}

func (d *viewState) holdSettings(k desktopkit.Kit, draft *ui.Signal[shortcutEditor], save func()) {
	editor := &d.shortcutEditor
	key := settingsValue(editor.holdKey, func(value string) {
		editor.holdKey, editor.error = value, ""
		draft.Set(*editor)
	})
	seconds := settingsValue(editor.seconds, func(value string) {
		editor.seconds, editor.error = value, ""
		draft.Set(*editor)
	})
	ui.Row().Key("recommendations").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
		k.Text(d.tr("推荐"), secondary)
		other := "alt"
		if runtime.GOOS == "darwin" {
			other = "super"
		}
		suggested := suggestedHoldSeconds(editor.id)
		for _, name := range []string{"ctrl", other} {
			label := fmt.Sprintf(d.tr("%s · %s 秒"), holdKeyLabel(name), suggested)
			k.Button(label, desktopkit.ButtonProps{Size: desktopkit.SizeSmall}).Key(name).OnClick(func() {
				key.Set(name)
				seconds.Set(suggested)
			})
		}
	})
	ui.Row().Key("hold-fields").Style(style.Gap(12)).Children(func() {
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4)).Children(func() {
			k.Text(d.tr("按键"), secondary)
			k.Select(desktopkit.SelectProps{Label: d.tr("按键"), Value: key, Items: holdKeyChoices()})
		})
		ui.Column().Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Gap(4)).Children(func() {
			k.Text(d.tr("时长（秒）"), secondary)
			field := k.TextField(desktopkit.TextFieldProps{Label: d.tr("时长（秒）"), Value: seconds, OnSubmit: save})
			field.Element.Style(style.Radius(10), style.BorderWidth(1), style.BorderColor(k.Color("border-button-default")))
		})
	})
}

func (d *viewState) holdHint() string {
	if d.showWaylandShortcutExport() {
		return d.tr("Wayland 不支持长按快捷键。")
	}
	if runtime.GOOS == "darwin" {
		return d.tr("需要辅助功能权限。按其他键不会中断计时。")
	}
	return d.tr("按其他键不会中断计时。")
}

func (d *viewState) globalShortcutEditor(k desktopkit.Kit, draft *ui.Signal[shortcutEditor], strokes, save func()) {
	editor := &d.shortcutEditor
	mode := settingsValue(editor.mode, func(value string) {
		editor.mode, editor.error = value, ""
		draft.Set(*editor)
	})
	k.SegmentedControl(desktopkit.SegmentedControlProps{
		Label: d.tr("触发方式"), Value: mode,
		Items: []desktopkit.SegmentedItem{
			{Value: "keys", Label: d.tr("组合键")},
			{Value: "hold", Label: d.tr("长按")},
		},
	}).Key("mode").Style(style.AlignSelf(style.Start))
	ui.Column().Key("binding").Style(style.Gap(10), style.MinHeight(98), style.Justify(style.Center)).Children(func() {
		ui.DynamicOn(mode.Get, func(value string) {
			if value == "hold" {
				d.holdSettings(k, draft, save)
				return
			}
			k.Text(d.tr("按下一组或两组组合键"), secondary)
			ui.Box().Style(style.Padding(8), style.Radius(7), style.Background(k.SubtleCardSurface())).Children(strokes)
		})
	})
}

func (d *viewState) shortcutEditorMessage(k desktopkit.Kit, draft *ui.Signal[shortcutEditor]) {
	message := func() string {
		e := draft.Get()
		if e.mode == "hold" && e.binding() == "" {
			return d.tr("请输入大于 0 的秒数。")
		}
		return e.error
	}
	row := ui.Column().Key("feedback")
	if draft.Peek().mode != "" {
		row.Style(style.MinHeight(34))
	}
	row.Children(func() {
		ui.DynamicOn(func() string {
			if message() != "" {
				return "error"
			}
			return draft.Get().mode
		}, func(state string) {
			switch state {
			case "error":
				ui.Text(message).Key("error").Role(ui.RoleAlert).Style(style.FontSize(12), style.TextColor(k.Color("text-error-primary")))
			case "hold":
				k.Text(d.holdHint(), footnote)
			case "keys":
				k.Text(d.tr("按 Enter 确认，按 Esc 取消。"), footnote)
			}
		})
	})
}
