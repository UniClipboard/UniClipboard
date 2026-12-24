package desktopui

import "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"

func (l *liveState) browseRange(d *historyView, first, last, total int) {
	if direction := l.history.Range(first, last, total); direction != history.Reconcile {
		d.browseHistory(direction)
	}
}
