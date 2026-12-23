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
	if l.marketplaceLoading && !l.marketplaceLoadingSince.IsZero() {
		showAt := l.marketplaceLoadingSince.Add(desktopkit.LazyLoadDelay)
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
	if l.busy && !l.busySince.IsZero() {
		showAt := l.busySince.Add(foregroundLoadingIndicatorDelay)
		if time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	if d.cloud.busy && !d.cloud.busySince.IsZero() {
		showAt := d.cloud.busySince.Add(foregroundLoadingIndicatorDelay)
		if time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
			due = showAt
		}
	}
	if d.page == "audit" {
		for _, started := range []time.Time{d.audit.management.writeSince, d.audit.management.exportSince, d.audit.detailLoadingSince} {
			showAt := started.Add(foregroundLoadingIndicatorDelay)
			if !started.IsZero() && time.Now().Before(showAt) && (due.IsZero() || showAt.Before(due)) {
				due = showAt
			}
		}
	}
	if d.page == "devices" && d.deviceTask == "invite" && d.inviteMode != "ticket" && !l.busy && l.code.ExpiresAtMs > 0 {
		expires := time.UnixMilli(l.code.ExpiresAtMs)
		if due.IsZero() || expires.Before(due) {
			due = expires
		}
	}
	if d.page == "settings" && d.settings.Value == "diagnostics" && !d.diagnostics.busy {
		if !d.diagnostics.nextRead.IsZero() && (due.IsZero() || d.diagnostics.nextRead.Before(due)) {
			due = d.diagnostics.nextRead
		}
		if d.diagnostics.loaded && (d.diagnostics.levels.Local.Expires != nil || d.diagnostics.levels.Remote.Expires != nil) {
			tick := time.Now().Add(time.Second)
			if due.IsZero() || tick.Before(due) {
				due = tick
			}
		}
	}
	if d.page == "settings" && d.settings.Value == "quickPanel" && !d.shortcuts.loading && !d.shortcuts.nextRead.IsZero() && (due.IsZero() || d.shortcuts.nextRead.Before(due)) {
		due = d.shortcuts.nextRead
	}
	if at := l.operations.Deadline(); !at.IsZero() && (due.IsZero() || at.Before(due)) {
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
