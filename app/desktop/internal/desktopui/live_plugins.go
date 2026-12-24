package desktopui

import (
	"context"
	"time"

	pluginui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/plugins"
	"github.com/uniclipboard/unic/internal/localdata"
)

func (d *viewState) bindPlugins() {
	l := d.live
	d.plugins = pluginui.New(&l.Plugins, &l.Market, l.Settings, pluginui.Host{
		Context: l.Context, Post: l.Events.Post, Request: l.Events.Request, Invalidate: l.Events.Invalidate,
		ScheduleWake: l.scheduleWake, Backends: func() []localdata.SyncBackendInfo { return l.syncBackends },
		Channel: l.Devices.Pairing.Channel, Channels: l.Devices.Channels,
		Busy: func() bool { return l.busy }, ShowBusy: l.showBusy, Submit: l.submitPlugin,
		SaveSettings: d.saveSettings, SettingsChanged: d.projectSavedSettings, ErrorMessage: l.errorMessage,
		Publish: d.publishView, Back: d.returnToHistory, OpenPlugin: d.openPluginSettings,
		CollapseSidebar: func() {
			if d.compact {
				d.sidebarHidden = true
			}
		},
		Translate: d.tr, TagLabel: d.live.read.TagLabel, Language: d.live.read.CurrentLanguage, Scale: func() float32 { return zoomScale(d.zoomStep) }, Toasts: &d.live.toasts,
	})
}

// Plugin saves, activation and channel pairing use the same exclusion as
// other Desktop writes. Marketplace installs retain their independent jobs.
func (l *viewBinding) submitPlugin(job func(context.Context) func(), budget time.Duration) bool {
	if l.busy {
		return false
	}
	l.startBusy("")
	defer l.scheduleWake()
	run := func(ctx context.Context) func() {
		apply := job(ctx)
		return func() {
			defer l.stopBusy()
			apply()
		}
	}
	if budget == 0 {
		if l.enqueue(run) {
			return true
		}
	} else if l.enqueueWithin(run, budget) {
		return true
	}
	l.stopBusy()
	return false
}

func (d *viewState) openPluginSettings(instanceID string) {
	d.quickLook = false
	d.tagsOpen = false
	d.tagEditor = tagEditorState{}
	d.actionResult = actionResultState{}
	d.confirm = nil
	d.activateWorkspace("plugins")
	d.plugins.Open(instanceID)
	d.publishView()
}
