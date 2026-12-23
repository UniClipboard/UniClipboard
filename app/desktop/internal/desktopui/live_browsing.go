package desktopui

import "time"

const historyWindowLimit = 500
const historyRecoveryInterval = 30 * time.Second

func (l *liveState) loadPrevious(d *viewState) {
	if l.windowOffset == 0 || l.loading {
		return
	}
	l.previousPage = true
	l.loadHistory(d, false)
}

func (l *liveState) browseRange(d *viewState, first, last, total int) {
	if l.loading || l.busy || l.key != d.liveQueryKey() || time.Now().Before(l.pageRetry) {
		return
	}
	if first >= 0 && first < 10 && l.windowOffset > 0 {
		l.loadPrevious(d)
		return
	}
	if last >= 0 && last+10 >= total && l.window.HasMore() {
		l.loadHistory(d, true)
	}
}
