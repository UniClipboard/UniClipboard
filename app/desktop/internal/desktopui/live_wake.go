package desktopui

import (
	"time"
	"weak"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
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
func (l *liveState) scheduleWake(d *viewState) {
	var due time.Time
	if !l.history.Busy() && !l.busy {
		due = l.history.Deadline()
		if retry := l.metadata.Deadline(); !retry.IsZero() && (due.IsZero() || retry.Before(due)) {
			due = retry
		}
	}
	if len(l.details.Reads) == 0 && !l.previewHeapDue.IsZero() && (due.IsZero() || l.previewHeapDue.Before(due)) {
		due = l.previewHeapDue
	}
	if l.foregroundLoading && !l.loadingSince.IsZero() {
		showAt := l.loadingSince.Add(foregroundLoadingIndicatorDelay)
		if time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	if l.market.Loading() {
		showAt := l.market.LoadingSince.Add(desktopkit.LazyLoadDelay)
		if time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	if !l.detailLoadingSince.IsZero() {
		showAt := l.detailLoadingSince.Add(foregroundLoadingIndicatorDelay)
		if time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	for _, started := range []time.Time{l.busySince, l.pluginSession.FormReadSince} {
		showAt := started.Add(foregroundLoadingIndicatorDelay)
		if !started.IsZero() && time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	if l.cloud.Busy() && !l.cloud.BusySince.IsZero() {
		showAt := l.cloud.BusySince.Add(foregroundLoadingIndicatorDelay)
		if time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	if l.audit != nil && l.audit.Visible() {
		if next := l.audit.Deadline(); !next.IsZero() && (due.IsZero() || next.Before(due)) {
			due = next
		}
		for _, started := range []time.Time{d.audit.WriteSince, d.audit.ExportSince, d.audit.DetailLoadingSince, d.audit.Performance.LoadingSince} {
			showAt := started.Add(foregroundLoadingIndicatorDelay)
			if !started.IsZero() && time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
				due = showAt
			}
		}
	}
	if expires := l.devices.Pairing.Deadline(d.invitationVisible(), d.inviteMode == "ticket"); !expires.IsZero() && (due.IsZero() || expires.Before(due)) {
		due = expires
	}
	if d.workspaceLayout != nil && d.page == "settings" && d.settings.Value == "diagnostics" {
		if at := d.diagnostics.Deadline(time.Now()); !at.IsZero() && (due.IsZero() || at.Before(due)) {
			due = at
		}
	}
	if d.page == "settings" && d.settings.Value == "quickPanel" && !d.shortcuts.loading && !d.shortcuts.nextRead.IsZero() && (due.IsZero() || d.shortcuts.nextRead.Before(due)) {
		due = d.shortcuts.nextRead
	}
	if at := l.announcements.Deadline(); !at.IsZero() && (due.IsZero() || at.Before(due)) {
		due = at
	}
	if at := l.delivery.Deadline(); !at.IsZero() && (due.IsZero() || at.Before(due)) {
		due = at
	}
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
