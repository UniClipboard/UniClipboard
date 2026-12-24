package desktopui

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

func (d *viewState) editSettings(edit form.Edit) {
	d.editSettingsThen(edit, nil)
}

func (d *viewState) editSettingsThen(edit form.Edit, after func()) {
	d.saveSettings(edit, refresh.Config, "设置已保存", after)
}

func (d *viewState) saveSettings(edit form.Edit, fields refresh.Set, success string, after func()) {
	d.live.SubmitSettings(edit, fields, success, after, d.projectSettingsEdit)
}

func (d *viewState) projectSettingsEdit(saved bool) {
	if saved {
		d.projectSavedSettings()
		d.settings.UpdateWaylandExport()
	} else {
		d.projectLiveConfig()
	}
}

func (d *viewState) projectSavedSettings() {
	saved := d.live.Settings.View()
	if saved.ApplyError == "" || !saved.Config.AuditEnabled {
		d.setAuditEnabled(saved.Config.AuditEnabled)
	}
	d.projectLiveConfig()
}
