package desktopui

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
)

func (d *viewState) workspaceDeadline(due time.Time) time.Time {
	l := d.live
	if l.Market.Loading() {
		due = opening.IndicatorDeadline(due, l.Market.LoadingSince)
	}
	due = opening.IndicatorDeadline(due, l.Plugins.FormReadSince)
	if l.Cloud.Busy() {
		due = opening.IndicatorDeadline(due, l.Cloud.BusySince)
	}
	if d.audit != nil {
		due = opening.Earlier(due, d.audit.Deadline())
	}
	due = opening.Earlier(due, d.peers.Deadline())
	if d.workspaceLayout != nil && d.page == "settings" {
		due = opening.Earlier(due, d.settings.Deadline())
	}
	return opening.Earlier(due, l.Announcements.Deadline())
}
