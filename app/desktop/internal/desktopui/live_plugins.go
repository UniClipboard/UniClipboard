package desktopui

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func (d *viewState) retirePluginDetail() {
	l, p := d.live, &d.pluginSettings
	l.pluginSession.Recover(p.form)
	if p.form != nil && !p.form.Ready() {
		p.form = nil
	}
	if p.management != nil {
		p.management.clear()
		p.management = nil
	}
	p.channelPair = weTypePairing{}
}

// Reconcile detail ownership on navigation and service changes. A rendered
// form or management row does not create work when its controls remount.
func (d *viewState) syncPluginDetail() {
	l, p := d.live, &d.pluginSettings
	if d.page != "plugins" && p.form == nil && !l.pluginSession.Active() {
		return
	}
	var item api.PluginInfo
	if d.workspaceLayout != nil && d.page == "plugins" && p.id != "" {
		item, _ = d.installedExternalPlugin(p.id)
	}
	invalidated := l.pluginSession.Select(l.ctx, l.client, l.post, l.history.ServiceID(), item)
	if invalidated || !item.HasSettings {
		p.form = nil
	}
	if invalidated {
		p.channelPair = weTypePairing{}
	}
	if p.management != nil && !l.pluginSession.Managing() {
		p.management.clear()
		p.management = nil
	}
	if item.HasSettings && p.form == nil && d.pluginInstallTask(pluginImplementationID(item)) == nil {
		p.form = plugins.NewForm(item.ID)
		d.requestPluginForm(item.ID, p.form, false)
	}
}

func (d *viewState) requestPluginForm(id string, f *plugins.Form, save bool) {
	l, p := d.live, &d.pluginSettings
	if p.id != id || p.form != f {
		return
	}
	report := func(status plugins.FormResult) {
		switch status {
		case plugins.FormTooLarge:
			d.toastError(d.tr("插件设置超过大小限制。"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		case plugins.FormConflict:
			d.toastError(d.tr("数据已变化。请刷新后重试。"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		case plugins.FormFailed:
			d.toastError(d.tr("无法应用插件设置。请检查字段后重试。"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		}
	}
	if !save {
		l.pluginSession.ReadForm(l.ctx, l.client, l.post, f, report)
		l.scheduleWake(&d.historyView)
		return
	}
	if l.busy || !l.pluginSession.FormReadSince.IsZero() {
		return
	}
	run, status := f.BeginSave(l.client)
	if run == nil {
		report(status)
		return
	}
	l.startBusy("")
	defer l.scheduleWake(&d.historyView)
	if !l.enqueue(func(ctx context.Context) func() {
		apply := run(ctx)
		return func() {
			l.stopBusy()
			if p.form != f || p.id != id {
				return
			}
			report(apply())
		}
	}) {
		l.stopBusy()
	}
}

func (d *viewState) setExternalPluginEnabled(id string, on bool) {
	l, p := d.live, &d.pluginSettings
	if l.busy {
		return
	}
	item, ok := d.installedExternalPlugin(id)
	if !ok {
		item.ID = id
	}
	edit, run := plugins.Enabled(l.client, item, on)
	if edit != nil {
		d.editSettingsThen(*edit, func() {
			l.market.Installed = plugins.ApplyEnabled(l.market.Installed, id, on, nil)
		})
		d.publishView()
		return
	}
	if run == nil {
		return
	}
	p.installError, p.installNotice = "", ""
	generation := l.pluginSession.Generation()
	page, view, instance, selection := d.page, p.view, p.id, p.marketSelected
	l.startBusy("")
	defer l.scheduleWake(&d.historyView)
	if !l.enqueue(func(ctx context.Context) func() {
		info, err := run(ctx)
		return func() {
			l.stopBusy()
			l.metadata.Request(refresh.Plugins | refresh.Devices | refresh.Config)
			if generation != l.pluginSession.Generation() {
				return
			}
			if err != nil {
				message := "停用失败"
				if on {
					message = "启动失败"
				}
				p.installError = d.tr(message) + " · " + liveErrorMessage(err)
				d.toastError(p.installError, desktopkit.ToastOptions{ID: toastIDPluginFeedback})
				return
			}
			l.market.Installed = plugins.ApplyEnabled(l.market.Installed, id, on, &info)
			if on && info.NeedsSettings && d.page == page && p.view == view && p.id == instance && p.marketSelected == selection {
				p.id, p.view, p.form = id, "", nil
			}
		}
	}) {
		l.stopBusy()
	}
}
