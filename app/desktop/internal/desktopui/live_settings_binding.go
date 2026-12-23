package desktopui

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

func (d *viewState) editSettings(edit settings.Edit) {
	d.editSettingsThen(edit, nil)
}

func (d *viewState) editSettingsThen(edit settings.Edit, after func()) {
	d.saveSettings(edit, refresh.Config, "设置已保存", after)
}

func (d *viewState) saveSettings(edit settings.Edit, fields refresh.Set, success string, after func()) {
	l := d.live
	if l.busy {
		return
	}
	request, err := l.config.Begin(edit)
	if err != nil {
		l.message = liveErrorMessage(err)
		d.toastWarning(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
		l.metadata.Request(refresh.Config)
		l.wake()
		return
	}
	client := l.client
	if d.mutateWithResult(fields, func(ctx context.Context) func() error {
		result := request.Save(ctx, client)
		return func() error {
			err := l.config.Finish(result)
			d.projectSavedSettings()
			return err
		}
	}, success, after) {
		d.projectLiveConfig()
	} else {
		l.config.Cancel(request)
	}
}

func (d *viewState) projectSavedSettings() {
	saved := d.live.config.Current()
	if saved.ApplyError == "" || !saved.Config.Audit.Enabled {
		d.setAuditEnabled(saved.Config.Audit.Enabled)
	}
	d.projectLiveConfig()
}
