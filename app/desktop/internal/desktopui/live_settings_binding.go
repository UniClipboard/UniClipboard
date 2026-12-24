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
	d.live.submitSettings(edit, fields, success, after, d)
}

func (d *viewState) projectSettingsEdit(saved bool) {
	if saved {
		d.projectSavedSettings()
		d.settings.UpdateWaylandExport()
	} else {
		d.projectLiveConfig()
	}
}

func (d *historyView) projectSettingsEdit(bool) { d.projectTheme() }

func (d *historyView) showSettingsConflict(message string) {
	d.toastWarning(d.tr(message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
}

func (d *viewState) projectSavedSettings() {
	saved := d.live.Settings.View()
	if saved.ApplyError == "" || !saved.Config.AuditEnabled {
		d.setAuditEnabled(saved.Config.AuditEnabled)
	}
	d.projectLiveConfig()
}

// Each opening supplies feedback for its own writer. Only the main
// window reconciles Audit and the host shortcut export.
type settingsOwner interface {
	mutateWithResult(refresh.Set, func(context.Context) func() error, string, func()) bool
	projectSettingsEdit(bool)
	showSettingsConflict(string)
}

// Prepare only once per admission. The opening projects its own fields on
// optimistic acceptance and again after the service reports its revision.
func (l *viewBinding) submitSettings(edit form.Edit, fields refresh.Set, success string, after func(), owner settingsOwner) {
	if l.busy {
		return
	}
	request, err := l.Settings.Prepare(edit)
	if err != nil {
		l.message = l.errorMessage(err)
		owner.showSettingsConflict(l.message)
		l.Events.Request(refresh.Config)
		l.wake()
		return
	}
	if owner.mutateWithResult(fields, func(ctx context.Context) func() error {
		finish := request.Save(ctx)
		return func() error {
			err := finish()
			owner.projectSettingsEdit(true)
			return err
		}
	}, success, after) {
		owner.projectSettingsEdit(false)
	} else {
		request.Cancel()
	}
}
