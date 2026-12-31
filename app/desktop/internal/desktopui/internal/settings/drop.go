package settings

import (
	"runtime"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/preferences"
)

func (d *Page) dropSettings(k desktopkit.Kit, cfg *preferences.DesktopDrop, save func()) {
	supported := preferences.DropSupported(runtime.GOOS, d.showWaylandShortcutExport())
	on := supported && cfg.Enabled
	liveSettingsGroup(k, "drop-activation", d.tr("唤起方式"), func() {
		desc := d.tr("按住鼠标左键，再长按下方按键。")
		if !supported {
			desc = d.tr("Wayland 暂不支持闪传，请使用 X11 会话。")
		}
		d.liveSettingsToggle(k, func() { cfg.Enabled = on; save() }, "drop-enabled", d.tr("启用闪传"), desc, &on, false, !supported)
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
	})
	k.SettingsGroup(desktopkit.SettingsGroupProps{Title: d.tr("如何使用"), Trailing: func() {
		k.Button(d.tr("打开闪传"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Icon: desktopkit.IconSend, Disabled: !on || d.host.Native.OpenDrop == nil}).OnClick(func() {
			if on && !d.host.Busy() && d.host.Native.OpenDrop != nil {
				d.host.Native.OpenDrop()
			}
		})
	}}, func() {
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("拖到设备头像上松开发送"),
			Description: d.tr("选中文字、图片、文件或文件夹。唤出雷达后可松开按键，继续拖动。松在空白处可取消。"),
		}, nil, nil)
		k.SettingsRow(desktopkit.SettingsRowProps{
			Label:       d.tr("只发送给选中的设备"),
			Description: d.tr("内容会加入剪贴板历史，保持本机系统剪贴板不变。"),
		}, nil, nil)
	}).Key("drop-help")
}
