package desktopui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Bind only the window that drains this binding. Services is weak and its
// invalidation method is safe on background workers and after window closure.
func (l *liveState) bindWake(c *ui.Context) {
	l.wakeMu.Lock()
	if l.ctx.Err() == nil {
		l.wakeServices = c.Services()
	}
	l.wakeMu.Unlock()
}

func (l *liveState) wake() {
	l.wakeMu.Lock()
	services := l.wakeServices
	l.wakeMu.Unlock()
	if l.ctx.Err() == nil {
		services.Invalidate()
	}
}

func (l *liveState) stopWake() {
	l.wakeMu.Lock()
	defer l.wakeMu.Unlock()
	if l.wakeTimer != nil {
		l.wakeTimer.Stop()
	}
	l.wakeServices = ui.Services{}
}

// Recovery, failed-page retry and invitation expiry are model deadlines, not
// frame heartbeats. Completions and events wake the window independently.
func (l *liveState) scheduleWake(d *viewState) {
	var due time.Time
	if !l.loading && !l.busy {
		due = l.nextRefresh
		if l.pageRetry.After(due) {
			due = l.pageRetry
		}
	}
	if l.foregroundLoading && !l.loadingSince.IsZero() {
		showAt := l.loadingSince.Add(foregroundLoadingIndicatorDelay)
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
	if recovery := d.derpRecovery; recovery != nil && recovery.output.Ticket != "" {
		expires := time.UnixMilli(recovery.output.ExpiresAtMs)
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
	if !l.opsLoading && !l.opsNextRefresh.IsZero() && (due.IsZero() || l.opsNextRefresh.Before(due)) {
		due = l.opsNextRefresh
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
