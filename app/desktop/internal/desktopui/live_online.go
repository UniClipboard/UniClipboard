package desktopui

import (
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
)

func (d *viewState) cloudHost() cloud.Host {
	return cloud.Host{Post: d.live.Events.Post, OpenBrowser: d.openExternalURL, Edit: d.editSettings}
}

func (d *viewState) startCloud(op cloud.Operation) {
	d.live.Cloud.Start(d.live.Context, d.cloudHost(), op)
	d.live.scheduleWake(&d.historyView)
}

// Reconcile workspace demand on owner events. A retained render can read
// the resulting projection without scheduling I/O.
func (d *viewState) reconcileOnline() {
	l := d.live
	if d.workspaceLayout == nil || l.Context == nil || l.Context.Err() != nil {
		l.Announcements.Hide()
		l.Sponsors.Hide()
		l.Cloud.StopUsage()
		return
	}
	if l.loaded {
		ver, _ := d.aboutVersionParts()
		l.Announcements.Observe(l.Context, about.Audience{Version: ver, Channel: update.ReleaseChannel(ver, d.currentUpdateChannel()), Locale: d.currentLanguage()}, l.Events.Post)
	}
	if l.loaded && d.page == "settings" && d.settings.Value == "about" {
		l.Updates.Observe()
		l.Sponsors.Show(l.Context, l.Events.Post, d.decodeAvatar)
	} else {
		l.Sponsors.Hide()
	}
	if l.loaded && d.page == "settings" && (d.settings.Value == "sync" || d.settings.Value == "cloud") {
		l.Cloud.Observe(l.Context, d.cloudHost(), false)
	} else if l.Cloud.UsageLoading {
		l.Cloud.StopUsage()
	}
}

func (s *Desktop) CompleteUpdateCheck(owner string, supported bool, err error) {
	s.d.showUpdateResult(s.d.live.Updates.Complete(owner, supported, err))
}
