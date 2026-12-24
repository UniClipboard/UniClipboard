package desktopui

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
)

func (d *viewState) applyListSelection(page desktopmodel.HistoryPage) {
	l := d.live
	if page.Selected != d.live.Browse.Selected || page.Kind != "" || page.OpenedPending {
		d.quickLook = false
		d.selectEntry(page.Selected)
	}
	if page.OpenedPending {
		d.detailOpen, d.inspector = true, true
		d.list.ScrollTo(page.Selected)
	} else if page.Kind != "" || page.FollowedHead {
		d.list.ScrollToTop()
	}
	if page.Selected == "" {
		l.Browse.DetailKey = ""
		l.Browse.DetailLoadingSince = time.Time{}
		d.quickLook, d.detailOpen, d.inspector = false, false, false
	}
}

// The main list preserves the old visible anchor across a replacement.
// A panel has its own cursor and does not participate in list placement.
func (d *viewState) bindHistory() {
	v := d.live.Browse
	v.Original = func() bool { return d.page == "" || d.page == "history" }
	v.Viewport = func() history.Viewport {
		first, _ := d.list.VisibleRange()
		ids := d.list.Selection()
		return history.Viewport{Visible: v.Details.Viewport(), First: first, Single: len(ids) == 1 && ids[0] == v.Selected}
	}
	v.OnPage = func(page desktopmodel.HistoryPage, previous []browse.Entry) {
		first, _ := d.list.VisibleRange()
		var anchor string
		if page.Kind == "" && !page.FollowedHead && first >= 0 && first < len(previous) {
			anchor = previous[first].ID
		}
		if anchor != "" && (first >= len(v.Rows) || v.Rows[first].ID != anchor) {
			d.list.AnchorNextLayout(anchor)
		}
		d.applyListSelection(page)
	}
}
