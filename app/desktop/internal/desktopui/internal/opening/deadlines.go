package opening

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// Recovery, failed-page retry and invitation expiry are model deadlines, not
// frame heartbeats. Completions and events wake the window independently.
// A zero deadline leaves the owner asleep. A busy indicator wakes once.
func Earlier(due, at time.Time) time.Time {
	if !at.IsZero() && (due.IsZero() || at.Before(due)) {
		return at
	}
	return due
}

func IndicatorDeadline(due, started time.Time) time.Time {
	if at := started.Add(desktopkit.LazyLoadDelay); !started.IsZero() && time.Now().Before(at) {
		return Earlier(due, at)
	}
	return due
}

func (l *Binding) Schedule() {
	var due time.Time
	if !l.Browse.History.Busy() && !l.Busy {
		due = Earlier(l.Browse.History.Deadline(), l.Events.Deadline())
	}
	if l.Browse.Details.Pending() == 0 {
		due = Earlier(due, l.Browse.PreviewHeapDue)
	}
	if l.Browse.ForegroundLoading {
		due = IndicatorDeadline(due, l.Browse.LoadingSince)
	}
	due = IndicatorDeadline(due, l.Browse.DetailLoadingSince)
	due = IndicatorDeadline(due, l.BusySince)
	if l.WorkspaceDeadline != nil {
		due = l.WorkspaceDeadline(due)
	}
	due = Earlier(due, l.Delivery.Deadline())
	l.Owner.Schedule(due)
}
