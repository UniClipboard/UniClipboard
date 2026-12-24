package desktopui

import (
	"strings"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/about"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/update"
	"github.com/uniclipboard/unic/internal/releaseinfo"
)

// Reconcile workspace demand on owner events. A retained render can read
// the resulting projection without scheduling I/O.
func (d *viewState) reconcileOnline() {
	l := d.live
	active := d.workspaceLayout != nil && l.Context != nil && l.Context.Err() == nil
	if !active {
		l.Announcements.Hide()
	} else if l.Browse.Loaded {
		ver, _ := d.versionParts()
		l.Announcements.Observe(l.Context, about.Audience{Version: ver, Channel: update.ReleaseChannel(ver, d.currentUpdateChannel()), Locale: d.live.Browse.CurrentLanguage()}, l.Events.Post)
	}
	d.settings.ObserveOnline(active && l.Browse.Loaded && d.page == "settings")
}

func (s *Desktop) CompleteUpdateCheck(owner string, supported bool, err error) {
	s.d.settings.ShowUpdateResult(s.d.live.Updates.Complete(owner, supported, err))
}

func (d *viewState) versionParts() (version, build string) {
	version = strings.TrimSpace(d.version)
	build = strings.TrimSpace(d.buildNumber)
	if version == "" {
		version = strings.TrimSpace(releaseinfo.Version)
	}
	if build == "" {
		build = strings.TrimSpace(releaseinfo.BuildNumber)
	}
	return version, build
}

func (d *viewState) currentUpdateChannel() string {
	return update.ConfiguredChannel(d.live.Settings.View().Config.Desktop.UpdateChannel)
}
