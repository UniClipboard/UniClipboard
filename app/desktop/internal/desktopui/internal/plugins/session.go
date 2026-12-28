package plugins

import (
	"context"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/plugins"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/internal/localdata"
)

func (d *Page) Recover() {
	p := &d.state
	d.instances.Recover(p.form)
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
func (d *Page) syncPluginDetail(service string) {
	p := &d.state
	if !d.visible && p.form == nil && !d.instances.Active() {
		return
	}
	var item localdata.PluginInfo
	if d.visible && p.id != "" {
		item, _ = d.market.Find(p.id)
	}
	invalidated := d.instances.Select(d.host.Context, d.host.Post, service, item)
	if invalidated || !item.HasSettings {
		p.form = nil
	}
	if invalidated {
		p.channelPair = weTypePairing{}
	}
	if p.management != nil && !d.instances.Managing() {
		p.management.clear()
		p.management = nil
	}
	if item.HasSettings && p.form == nil && d.market.Task(pluginImplementationID(item)) == nil {
		p.form = plugins.NewForm(item.ID)
		d.requestPluginForm(item.ID, p.form, false)
	}
}

func (d *Page) requestPluginForm(id string, f *plugins.Form, save bool) {
	p := &d.state
	if p.id != id || p.form != f {
		return
	}
	report := func(status plugins.FormResult) {
		switch status {
		case plugins.FormTooLarge:
			d.host.Toasts.Error(d.tr("插件设置超过大小限制。"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		case plugins.FormConflict:
			d.host.Toasts.Error(d.tr("数据已变化。请刷新后重试。"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		case plugins.FormFailed:
			d.host.Toasts.Error(d.tr("无法应用插件设置。请检查字段后重试。"), desktopkit.ToastOptions{ID: toastIDPluginFeedback})
		}
	}
	if !save {
		d.instances.ReadForm(d.host.Context, d.host.Post, f, report)
		d.host.ScheduleWake()
		return
	}
	if d.host.Busy() || !d.instances.FormReadSince.IsZero() {
		return
	}
	run, status := d.instances.BeginSave(f)
	if run == nil {
		report(status)
		return
	}
	d.host.Submit(func(ctx context.Context) func() {
		apply := run(ctx)
		return func() {
			if p.form != f || p.id != id {
				return
			}
			report(apply())
		}
	}, 0)
}

func (d *Page) setExternalPluginEnabled(id string, on bool) {
	p := &d.state
	if d.host.Busy() {
		return
	}
	item, ok := d.market.Find(id)
	if !ok {
		item.ID = id
	}
	edit, run := d.instances.Enabled(item, on)
	if edit != nil {
		d.editSettingsThen(edit, func() {
			d.market.ApplyEnabled(id, on, nil)
		})
		d.host.Publish()
		return
	}
	if run == nil {
		return
	}
	p.installError, p.installNotice = "", ""
	generation := d.instances.Generation()
	visible, view, instance, selection := d.visible, p.view, p.id, p.marketSelected
	d.host.Submit(func(ctx context.Context) func() {
		info, err := run(ctx)
		return func() {
			d.host.Request(refresh.Plugins | refresh.Devices | refresh.Config)
			if generation != d.instances.Generation() {
				return
			}
			if err != nil {
				message := "停用失败"
				if on {
					message = "启动失败"
				}
				p.installError = d.tr(message) + " · " + d.host.ErrorMessage(err)
				d.host.Toasts.Error(p.installError, desktopkit.ToastOptions{ID: toastIDPluginFeedback})
				return
			}
			d.market.ApplyEnabled(id, on, &info)
			if on && info.NeedsSettings && d.visible == visible && p.view == view && p.id == instance && p.marketSelected == selection {
				d.selectView(id, "")
			}
		}
	}, 0)
}
