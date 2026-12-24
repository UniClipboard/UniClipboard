package desktopui

import (
	"time"
	"weak"

	"github.com/egoist/mygo/ui"
)

// Bind moves background completions onto the window's retained UI thread.
// Keep the context weak, and coalesce completions that arrive before the post.
func (l *liveState) bindWake(apply func()) {
	c := weak.Make(ui.Current())
	l.wakeMu.Lock()
	if l.ctx.Err() == nil {
		l.wakeContext = c
		l.wakeApply = apply
		l.wakePosted = false
	}
	l.wakeMu.Unlock()
	ui.OnCleanup(func() {
		l.wakeMu.Lock()
		defer l.wakeMu.Unlock()
		if l.wakeContext == c {
			l.wakeContext = weak.Pointer[ui.Context]{}
			l.wakeApply = nil
			l.wakePosted = false
		}
	})
}

func (l *liveState) wake() {
	l.wakeMu.Lock()
	owner := l.wakeContext
	c := owner.Value()
	if c == nil || l.wakePosted || l.ctx.Err() != nil {
		l.wakeMu.Unlock()
		return
	}
	l.wakePosted = true
	l.wakeMu.Unlock()
	c.Post(func() {
		l.wakeMu.Lock()
		if l.wakeContext != owner {
			l.wakeMu.Unlock()
			return
		}
		l.wakePosted = false
		apply := l.wakeApply
		l.wakeMu.Unlock()
		if apply != nil && l.ctx.Err() == nil {
			apply()
		}
	})
}

func (l *liveState) stopWake() {
	l.wakeMu.Lock()
	defer l.wakeMu.Unlock()
	if l.wakeTimer != nil {
		l.wakeTimer.Stop()
	}
	l.wakeContext = weak.Pointer[ui.Context]{}
	l.wakeApply = nil
	l.wakePosted = false
}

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
	if at := started.Add(foregroundLoadingIndicatorDelay); !started.IsZero() && time.Now().Before(at) {
		return earlier(due, at)
	}
	return due
}

func (l *liveState) scheduleWake(d *historyView) {
	var due time.Time
	if !l.history.Busy() && !l.busy {
		due = earlier(l.history.Deadline(), l.metadata.Deadline())
	}
	if len(l.details.Reads) == 0 {
		due = earlier(due, l.previewHeapDue)
	}
	if l.foregroundLoading {
		due = indicatorDeadline(due, l.loadingSince)
	}
	due = indicatorDeadline(due, l.detailLoadingSince)
	due = indicatorDeadline(due, l.busySince)
	if d.workspace != nil {
		due = d.workspace.workspaceDeadline(due)
	}
	due = earlier(due, l.delivery.Deadline())
	l.wakeMu.Lock()
	defer l.wakeMu.Unlock()
	if l.ctx.Err() != nil || due.Equal(l.wakeDue) {
		return
	}
	if l.wakeTimer != nil {
		l.wakeTimer.Stop()
	}
	l.wakeDue = due
	if !due.IsZero() {
		l.wakeTimer = time.AfterFunc(max(time.Millisecond, time.Until(due)), l.wake)
	}
}

func (d *viewState) workspaceDeadline(due time.Time) time.Time {
	l := d.live
	if l.market.Loading() {
		due = indicatorDeadline(due, l.market.LoadingSince)
	}
	due = indicatorDeadline(due, l.pluginSession.FormReadSince)
	if l.cloud.Busy() {
		due = indicatorDeadline(due, l.cloud.BusySince)
	}
	if l.audit != nil && l.audit.Visible() {
		due = earlier(due, l.audit.Deadline())
		for _, started := range []time.Time{d.audit.WriteSince, d.audit.ExportSince, d.audit.DetailLoadingSince, d.audit.Performance.LoadingSince} {
			due = indicatorDeadline(due, started)
		}
	}
	due = earlier(due, l.devices.Pairing.Deadline(d.invitationVisible(), d.inviteMode == "ticket"))
	if d.workspaceLayout != nil && d.page == "settings" && d.settings.Value == "diagnostics" {
		due = earlier(due, d.diagnostics.Deadline(time.Now()))
	}
	if d.page == "settings" && d.settings.Value == "quickPanel" && !d.shortcuts.loading {
		due = earlier(due, d.shortcuts.nextRead)
	}
	return earlier(due, l.announcements.Deadline())
}
