package desktopui

import "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"

func (l *viewBinding) browseRange(d *historyView, first, last, total int) {
	if direction := l.History.Range(first, last, total); direction != history.Reconcile {
		d.browseHistory(direction)
	}
}
