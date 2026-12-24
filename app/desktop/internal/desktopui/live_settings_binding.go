package desktopui

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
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
	d.live.submitSettings(edit, fields, success, after, d.projectSettingsEdit)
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

// Prepare only once per admission. The opening projects its own fields on
// optimistic acceptance and again after the service reports its revision.
func (l *viewBinding) submitSettings(edit form.Edit, fields refresh.Set, success string, after func(), project func(bool)) {
	if l.busy {
		return
	}
	request, err := l.Settings.Prepare(edit)
	if err != nil {
		l.message = l.errorMessage(err)
		l.toastWarning(l.read.Tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
		l.Events.Request(refresh.Config)
		l.owner.Post()
		return
	}
	if l.mutateWithResult(fields, func(ctx context.Context) func() error {
		finish := request.Save(ctx)
		return func() error {
			err := finish()
			if project != nil {
				project(true)
			}
			return err
		}
	}, success, after) {
		if project != nil {
			project(false)
		}
	} else {
		request.Cancel()
	}
}
