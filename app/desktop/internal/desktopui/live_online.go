package desktopui

import (
	"context"
	"net/http"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/cloud"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopapp/update"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/internal/cloudauth"
)

// SetCloudAccount binds a host-managed account and its cloud I/O.
func (s *Desktop) SetCloudAccount(session cloudauth.Session, client *http.Client,
	login func(context.Context, cloudauth.LoginOptions) (cloudauth.Session, error),
	usage func(context.Context, cloudauth.Session) (cloudauth.RelayUsage, cloudauth.Session, error),
) {
	account := &s.d.live.cloud
	account.SetAccount(session)
	account.HTTPClient, account.LoginFn, account.FetchUsage = client, login, usage
}

func (d *viewState) cloudHost() cloud.Host {
	return cloud.Host{Current: d.live.config.Current, Post: d.live.post, OpenBrowser: d.openExternalURL, Edit: d.editSettings}
}

func (d *viewState) startCloud(op cloud.Operation) {
	d.live.cloud.Start(d.live.ctx, d.cloudHost(), op)
	d.live.scheduleWake(&d.historyView)
}

// Reconcile workspace demand on owner events. A retained render can read
// the resulting projection without scheduling I/O.
func (d *viewState) reconcileOnline() {
	l := d.live
	if d.workspaceLayout == nil || l.ctx == nil || l.ctx.Err() != nil {
		l.announcements.Hide()
		l.sponsors.Hide()
		l.cloud.StopUsage()
		return
	}
	if l.loaded {
		ver, _ := d.aboutVersionParts()
		l.announcements.Observe(l.ctx, about.Audience{Version: ver, Channel: update.ReleaseChannel(ver, d.currentUpdateChannel()), Locale: d.currentLanguage()}, l.post)
	}
	if l.loaded && d.page == "settings" && d.settings.Value == "about" {
		l.updates.Observe()
		l.sponsors.Show(l.ctx, l.post, d.decodeAvatar)
	} else {
		l.sponsors.Hide()
	}
	if l.loaded && d.page == "settings" && (d.settings.Value == "sync" || d.settings.Value == "cloud") {
		l.cloud.Observe(l.ctx, d.cloudHost(), false)
	} else if l.cloud.UsageLoading {
		l.cloud.StopUsage()
	}
}

// SetUpdater connects the resident helper to the workspace on the owner thread.
func (s *Desktop) SetUpdater(read func() desktopmodel.UpdateStatus, check func(), setPrefs func(autoCheck, autoDownload *bool)) {
	u := &s.d.live.updates
	u.Read, u.Check, u.SetPreferences = read, check, setPrefs
}

func (s *Desktop) CompleteUpdateCheck(owner string, supported bool, err error) {
	s.d.showUpdateResult(s.d.live.updates.Complete(owner, supported, err))
}
