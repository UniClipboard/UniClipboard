package desktopui

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Recovery, failed-page retry and invitation expiry are model deadlines, not
// frame heartbeats. Completions and events wake the window independently.
// A zero deadline leaves the owner asleep. A busy indicator wakes once.
func earlier(due, at time.Time) time.Time {
	if !at.IsZero() && (due.IsZero() || at.Before(due)) {
		return at
	}
	return due
}

func indicatorDeadline(due, started time.Time) time.Time {
	if at := started.Add(desktopkit.LazyLoadDelay); !started.IsZero() && time.Now().Before(at) {
		return earlier(due, at)
	}
	return due
}

func (l *viewBinding) scheduleWake() {
	var due time.Time
	if !l.read.History.Busy() && !l.busy {
		due = earlier(l.read.History.Deadline(), l.Events.Deadline())
	}
	if l.read.Details.Pending() == 0 {
		due = earlier(due, l.read.PreviewHeapDue)
	}
	if l.read.ForegroundLoading {
		due = indicatorDeadline(due, l.read.LoadingSince)
	}
	due = indicatorDeadline(due, l.read.DetailLoadingSince)
	due = indicatorDeadline(due, l.busySince)
	if l.workspaceDeadline != nil {
		due = l.workspaceDeadline(due)
	}
	due = earlier(due, l.Delivery.Deadline())
	l.owner.Schedule(due)
}

func (d *viewState) workspaceDeadline(due time.Time) time.Time {
	l := d.live
	if l.Market.Loading() {
		due = indicatorDeadline(due, l.Market.LoadingSince)
	}
	due = indicatorDeadline(due, l.Plugins.FormReadSince)
	if l.Cloud.Busy() {
		due = indicatorDeadline(due, l.Cloud.BusySince)
	}
	if d.audit != nil {
		due = earlier(due, d.audit.Deadline())
	}
	due = earlier(due, d.peers.Deadline())
	if d.workspaceLayout != nil && d.page == "settings" {
		due = earlier(due, d.settings.Deadline())
	}
	return earlier(due, l.Announcements.Deadline())
}
