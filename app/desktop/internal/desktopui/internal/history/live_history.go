package history

import (
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
)

func (d *Page) applyListSelection(page desktopmodel.HistoryPage) {
	if page.Selected != d.browser.Selected || page.Kind != "" || page.OpenedPending {
		d.quickLook = false
		d.Select(page.Selected)
	}
	if page.OpenedPending {
		d.OpenDetails()
		d.ScrollTo(page.Selected)
	} else if page.Kind != "" || page.FollowedHead {
		d.list.ScrollToTop()
	}
	if page.Selected == "" {
		d.browser.DetailKey = ""
		d.browser.DetailLoadingSince = time.Time{}
		d.quickLook = false
		d.CloseDetails()
	}
}

// Keep the main list anchored across a page replacement. Quick Panel
// owns a different browser and supplies its own selection policy.
func (d *Page) bindList() {
	v := d.browser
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

func kindName(kind desktopkit.ContentKind) string {
	return [...]string{
		desktopkit.KindText:   "文本",
		desktopkit.KindCode:   "代码",
		desktopkit.KindImage:  "图片",
		desktopkit.KindFile:   "文件",
		desktopkit.KindFolder: "文件夹",
	}[kind]
}

func (d *Page) setActiveEntry(id string) {
	d.browser.Selected = id
	d.browser.History.Select(id)
}

func (d *Page) Select(id string) {
	changed := d.browser.Selected != id
	if changed {
		d.tagEditor = tagEditorState{}
	}
	d.setActiveEntry(id)
	if id == "" {
		d.list.Select()
	} else {
		d.list.Select(id)
	}
	d.host.Notice("")
	if changed {
		d.host.Post()
	}
}

func (d *Page) markDockCopied(id string, asImage bool) {
	d.dockCopiedID, d.dockCopiedImage = id, asImage
	now := d.host.Now()
	d.dockCopiedUntil = now.Add(1500 * time.Millisecond)
}

func (d *Page) Copy() {
	if d.browser.Busy() || d.browser.Current() == nil {
		return
	}

	id := d.browser.Selected
	restore := d.host.PrepareRestore(id)
	d.host.Writer.MutateOnSuccess(refresh.History, restore, "已复制", func() {
		d.markDockCopied(id, false)
	})
}

func (d *Page) copyFileImage(id string) {
	if d.browser.Busy() || d.browser.Selected != id || d.fileImageLabel(d.browser.Current()) == "" {
		return
	}
	copyImage := d.browser.History.PrepareImageCopy(id)
	d.host.Writer.MutateOnSuccess(refresh.History, copyImage, "已复制图片", func() {
		d.markDockCopied(id, true)
	})
}

// ScrollTo exposes a record without replacing the current selection.
func (d *Page) ScrollTo(id string) { d.list.ScrollTo(id) }
