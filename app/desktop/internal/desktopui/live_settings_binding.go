package desktopui

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
)

func (d *historyView) editSettings(edit form.Edit) {
	d.editSettingsThen(edit, nil)
}

func (d *historyView) editSettingsThen(edit form.Edit, after func()) {
	d.saveSettings(edit, refresh.Config, "设置已保存", after)
}

func (d *historyView) saveSettings(edit form.Edit, fields refresh.Set, success string, after func()) {
	l := d.live
	if l.busy {
		return
	}
	request, err := l.Settings.Prepare(edit)
	if err != nil {
		l.message = l.errorMessage(err)
		d.toastWarning(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
		l.Events.Request(refresh.Config)
		l.wake()
		return
	}

	if d.mutateWithResult(fields, func(ctx context.Context) func() error {
		finish := request.Save(ctx)
		return func() error {
			err := finish()
			d.projectSavedSettings()
			if d.workspace != nil {
				d.workspace.updateWaylandExport()
			}
			return err
		}
	}, success, after) {
		d.projectLiveConfig()
	} else {
		request.Cancel()
	}
}

func (d *historyView) projectSavedSettings() {
	saved := d.live.Settings.View()
	if d.workspace != nil && (saved.ApplyError == "" || !saved.Config.AuditEnabled) {
		d.workspace.setAuditEnabled(saved.Config.AuditEnabled)
	}
	d.projectLiveConfig()
}
