package settings

import (
	"runtime"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/preferences"
)

func (d *Page) dropSettings(k desktopkit.Kit, cfg *preferences.DesktopDrop, save func()) {
	supported := preferences.DropSupported(runtime.GOOS, d.showWaylandShortcutExport())
	on := supported && cfg.Enabled
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("唤起方式"), Trailing: func() {
		k.Button(d.tr("打开闪传"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconRadar, Disabled: !on || d.host.Native.OpenDrop == nil}).OnClick(func() {
			if on && !d.host.Busy() && d.host.Native.OpenDrop != nil {
				d.host.Native.OpenDrop()
			}
		})
	}}, func() {
		desc := ""
		if !supported {
			desc = d.tr("Wayland 暂不支持闪传，请使用 X11 会话。")
		}
		d.liveSettingsToggle(k, func() { cfg.Enabled = on; save() }, "drop-enabled", d.tr("启用闪传"), desc, &on, false, !supported)
		shake, hold := !cfg.DisableShake, !cfg.DisableHold
		d.liveSettingsToggle(k, func() { cfg.DisableShake = !shake; save() }, "drop-shake", d.tr("甩动光标"), d.tr("拖动文件时，快速来回移动光标。"), &shake, !on, !on)
		if shake {
			label := d.tr("甩动力度")
			k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Dim: !on}, nil, func() {
				k.Select(desktopkit.SelectProps{Label: label, Disabled: !on || d.host.ShowBusy(), Items: []desktopkit.SelectItem{
					{Value: "light", Label: d.tr("轻")}, {Value: "medium", Label: d.tr("中")}, {Value: "strong", Label: d.tr("重")},
				}, Value: desktopkit.SettingValue(cfg.ShakeStrength, func(next string) {
					if on && !d.host.Busy() {
						cfg.ShakeStrength = next
						save()
					}
				})})
			}).Key("drop-strength")
		}
		d.liveSettingsToggle(k, func() { cfg.DisableHold = !hold; save() }, "drop-key-enabled", d.tr("长按按键"), d.tr("按住鼠标左键，再长按下方按键。"), &hold, !on, !on)
		if !hold {
			return
		}
		label := d.tr("唤起键")
		k.SettingsRow(desktopkit.SettingsRowProps{Label: label, Dim: !on}, nil, func() {
			keys := preferences.DropKeys()
			opts := make([]desktopkit.SelectItem, 0, len(keys))
			for _, key := range keys {
				name := map[string]string{"alt": "Alt", "shift": "Shift", "ctrl": "Ctrl"}[key]
				if runtime.GOOS == "darwin" && key == "alt" {
					name = "Option"
				}
				opts = append(opts, desktopkit.SelectItem{Value: key, Label: name})
			}
			k.Select(desktopkit.SelectProps{Label: label, Value: desktopkit.SettingValue(cfg.Key, func(next string) {
				if on && !d.host.Busy() {
					cfg.Key = next
					save()
				}
			}), Items: opts, Disabled: !on || d.host.ShowBusy()})
		}).Key("drop-key")
		d.liveSettingsNumber(k, save, "drop-hold", d.tr("长按时长"), "", &cfg.HoldMS, preferences.DropDurations(), "ms", !on, !on)
	}).Key("drop-activation")
	liveSettingsGroup(k, "drop-help", d.tr("如何使用"), func() {
		if on && !cfg.DisableShake {
			d.dropPreview(k, cfg.ShakeStrength)
		}
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("拖到设备头像上松开发送"),
			Description: d.tr("支持文字、图片、文件和文件夹。在空白处松开可取消。"),
		}, nil, nil)
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("只发送给选中的设备"),
			Description: d.tr("内容会加入剪贴板历史，保持本机系统剪贴板不变。"),
		}, nil, nil)
	})
}
