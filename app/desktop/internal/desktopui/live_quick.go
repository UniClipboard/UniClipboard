package desktopui

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
)

type quickLive struct {
	system            panelmodel.System
	history           *historyView
	seen, contentSeen uint64
	resetSelection    bool
	root              func(string)
	mergeDone         chan func()
	sendDone          chan func()
}

func bindQuick(session window.Panel, theme string, root func(string)) *quickPanelState {
	p := &quickPanelState{queue: session.Queue, theme: theme, visible: true, hovered: -1, keyboard: true}
	d := &historyView{isQuickPanel: true, theme: "system", nav: desktopkit.NavState{Value: "all"}, live: bindBrowser(session.Browser)}
	d.applySelection = d.applyPanelSelection
	d.live.Events.Start(window.Observer{Wake: d.live.wake, Update: d.applyPanelMetadata, Recover: d.projectTheme})
	d.search.initialized = true
	benchRegisterView(d)
	p.live = &quickLive{history: d, root: root, mergeDone: make(chan func(), 4), sendDone: make(chan func(), 4)}
	return p
}

func (q *quickLive) editSettings(edit form.Edit, after func()) {
	d := q.history
	d.live.submitSettings(edit, refresh.Config, "设置已保存", after, d)
}

// The cursor and the delayed preview need not point to the same entry.
func (d *historyView) applyPanelSelection(page desktopmodel.HistoryPage) {
	if d.selected == "" || d.current() == nil {
		d.selected = page.Selected
	}
}

func (d *historyView) applyPanelMetadata(m window.Metadata) {
	if m.Fields&refresh.Config != 0 {
		d.projectTheme()
	}
	labelsChanged := d.applyHistoryMetadata(m)
	if m.Fields&refresh.Devices != 0 {
		d.live.connected = true
		labelsChanged = d.projectDevices() || labelsChanged
	}
	if labelsChanged {
		// Repaint labels without publishing a new result page or moving the cursor.
		d.live.contentSerial++
	}
}

// Keep keyboard selection independent of the delayed hover preview.
func (q *quickLive) advance(p *quickPanelState) {
	d := q.history
	l := d.live
	if p.selected >= 0 && p.selected < len(p.rows) && q.seen == l.appliedSerial {
		l.History.Select(p.rows[p.selected].id)
	}
	if p.previewID != "" {
		d.selected = p.previewID
	}
	d.receiveUpdates()
	d.browseHistory(history.Reconcile)
	l.loadDetail(d)
	l.releasePreviewHeap()
	l.scheduleWake()
}

func (q *quickLive) poll(p *quickPanelState) {
	if !p.isBlurPending() {
		if q.mergeDone != nil {
			for {
				select {
				case fn := <-q.mergeDone:
					fn()
				default:
					goto drainedMerge
				}
			}
		}
	drainedMerge:
		if q.sendDone != nil {
			for {
				select {
				case fn := <-q.sendDone:
					fn()
				default:
					goto drained
				}
			}
		}
	}
drained:
	d := q.history
	l := d.live
	// The existing 300 ms editor debounce remains authoritative.
	if p.queryDue.IsZero() {
		q.advance(p)
	}
	if !l.loaded && l.readError != "" {
		p.telemetry.onHistoryReady(true)
	}
	// Do not project entries belonging to a superseded query while a new
	// search or filter request is still in flight.
	staleQuery := l.displayedKey != "" && l.displayedKey != d.liveQueryKey()
	if !staleQuery && (q.seen != l.appliedSerial || q.contentSeen != l.contentSerial) {
		resultsChanged := q.seen != l.appliedSerial
		q.seen, q.contentSeen = l.appliedSerial, l.contentSerial
		previousIndex := p.selected
		var previousID string
		if previousIndex >= 0 && previousIndex < len(p.rows) {
			previousID = p.rows[previousIndex].id
		}
		p.entries = nil
		for _, v := range d.entries {
			kind := panelmodel.Content(l.items[v.id])
			text := v.text
			if text == "" {
				text = v.preview
			}
			title, smartBadge, colorSwatch, linkFavicon, mono := d.projectQuickSmartRow(v)
			p.entries = append(p.entries, qpEntry{
				highlights:     v.highlights,
				id:             v.id,
				title:          title,
				text:           text,
				kind:           kind,
				source:         d.sourceName(v.source),
				age:            d.displayDate(d.entryDisplayDate(v)),
				sourceAppName:  v.sourceAppName,
				sourceAppIcon:  v.sourceAppIcon,
				linkFavicon:    linkFavicon,
				colorSwatch:    colorSwatch,
				smartBadge:     smartBadge,
				tags:           slices.Clone(v.tags),
				favorite:       v.pinned,
				lost:           v.contentLost,
				monospaceTitle: mono,
				previewError:   cmp.Or(v.previewError, v.contentError),
			})
		}
		wasEmpty := len(p.rows) == 0
		p.rows = slices.Clone(p.entries)
		p.refreshMultiEntriesCache()
		if q.resetSelection {
			q.resetSelection = false
			p.selected = 0
			p.hovered = -1
			p.gridTop = 0
			p.revealSelection = true
			p.keyboard = true
			p.anchor = ui.Rect{}
		} else {
			p.selected = max(0, slices.IndexFunc(p.rows, func(row qpEntry) bool { return row.id == l.History.ActiveID() }))
			if p.selected != previousIndex || previousID != l.History.ActiveID() {
				p.revealSelection = true
				p.clampGridTopForSelection()
			}
			if wasEmpty && len(p.rows) > 0 {
				p.revealSelection = true
			}
		}
		if p.sending() {
			if row := p.active(); row == nil || !l.Delivery.OwnsSend(row.id) {
				p.invalidateSend()
			}
		}
		if resultsChanged {
			p.telemetry.onHistoryReady(false)
			p.telemetry.onSearchEnd("succeeded")
			p.hovered = -1
			p.schedulePreview()
		}
		p.update()
	}

	if p.menu != "" {
		if rows := p.actions(); len(rows) > 0 && p.cursor >= len(rows) {
			p.cursor = len(rows) - 1
		}
	}

	if p.queryDue.IsZero() {
		l.browseRange(d, -1, max(p.selected, p.hovered), len(p.rows))
	}
	benchNotifyView(d)
}

func (p *quickPanelState) quickImageSize(e qpEntry) (float32, float32) {
	for _, v := range p.live.history.entries {
		if v.id == e.id {
			return imageDimensions(v)
		}
	}

	return 0, 0
}

func (p *quickPanelState) quickImage(e qpEntry) bitmapPreview {
	for _, v := range p.live.history.entries {
		if v.id == e.id {
			return v.bitmapPreview()
		}
	}
	return bitmapPreview{}
}
func (p *quickPanelState) quickImageAvailable(e qpEntry) bool {
	for _, v := range p.live.history.entries {
		if v.id == e.id {
			return v.picture != nil || v.image != nil
		}
	}
	return false
}
func (p *quickPanelState) quickImageLoading(e qpEntry) bool {
	if e.kind != panelmodel.File || e.lost {
		return false
	}
	l := p.live.history.live
	if _, cached := l.Details.Cached(e.id); cached {
		return false
	}
	for _, v := range p.live.history.entries {
		if v.id == e.id {
			return p.live.history.expectImagePreview(v)
		}
	}
	return false
}
func (p *quickPanelState) quickHasImagePreview(e qpEntry) bool {
	return e.kind == panelmodel.Image || (e.kind == panelmodel.File && (p.quickImageAvailable(e) || p.quickImageLoading(e)))
}
func (p *quickPanelState) liveAction(id string) {
	if id == "main" || id == "settings" {
		p.host(id)
		return
	}
	e := p.active()
	if e == nil {
		return
	}
	d := p.live.history
	if p.live.system != nil && p.live.system.IsBusy() {
		return
	}
	switch id {
	case "paste":
		p.restore(true, false, false)
	case "plain":
		p.restore(true, true, false)
	case "keep":
		p.restore(true, false, true)
	case "copy":
		p.restore(false, false, false)
	case "delete":
		if !d.live.busy {
			d.deleteLiveEntries([]string{e.id}, nil)
			if d.live.busy && !p.keyboard {
				p.selectRow(p.activeIndex())
			}
		}
	case "favorite":
		d.toggleFavorites([]string{e.id})
	}
	p.closeMenu()
	p.update()
}

func (p *quickPanelState) finishQuickSend(notice cuemodel.SendNotice, succeeded bool) {
	if !p.visible {
		return
	}
	p.sendSince = time.Time{}
	if !succeeded {
		p.update()
		return
	}
	if p.onSendQueued != nil {
		p.onSendQueued(notice)
	}
	p.closeMenu()
	if p.live.system != nil {
		p.live.system.Dismiss(true)
	}
	p.visible = false
	p.update()
}

func (q *quickLive) postSend(ctx context.Context, fn func()) {
	select {
	case q.sendDone <- fn:
		q.history.live.wake()
	case <-ctx.Done():
	}
}

func (p *quickPanelState) liveSendTo(target string) {
	q := p.live
	if q == nil || !p.visible || !p.canSendActive() {
		return
	}
	if q.sendDone == nil {
		q.sendDone = make(chan func(), 4)
	}
	l := q.history.live
	if l.Delivery.SendFromPanel(l.Devices.Peers(), p.active().id, target, q.postSend, p.finishQuickSend) {
		p.sendSince = p.panelNow()
		p.update()
	}
}

// OpenQuickPanel uses the same target capture path for tray and global activation.
func (s *Desktop) OpenQuickPanel() {
	if s.d.nativeSettings.OpenPanel != nil {
		s.d.nativeSettings.OpenPanel()
	}
}

func (p *quickPanelState) startMergedApply(historyID string, paste, keep bool, gen uint64) {
	q := p.live
	if q == nil || q.system == nil || !p.visible || p.queue.Generation() != gen {
		return
	}
	err := q.system.StartLocalOnly(historyID, false, paste, keep, func(succeeded bool) {
		if succeeded && !keep && p.queue.Generation() == gen {
			p.resetMultiSelect()
			p.update()
		}
	})
	if err != nil {
		p.update()
		return
	}
	p.menu = ""
	p.update()
}

func (p *quickPanelState) liveMergeAndApply(paste, keep bool) {
	q := p.live
	if q == nil || p.queue.Busy() || q.history.live.busy || q.system == nil || q.system.IsBusy() {
		return
	}
	if paste && !q.system.PasteAvailable() {
		return
	}

	l := q.history.live
	p.queue.Merge(l.Context, l.items, p.panelNow(), q.postMerge, func(id string, gen uint64) {
		if id != "" {
			p.startMergedApply(id, paste, keep, gen)
		} else {
			p.update()
		}
	})
	p.update()
}
func (q *quickLive) postMerge(ctx context.Context, fn func()) {
	select {
	case q.mergeDone <- fn:
		q.history.live.wake()
	case <-ctx.Done():
	}
}

// Rehydrate the selected labels only in the reopened view. Do not read every
// source or depend on the current query including the entire selection.
func (p *quickPanelState) restoreMerge(r panelmodel.Resume) {
	p.multiMode = true
	p.queue.Restore(r)
	p.multiEntries = make(map[string]qpEntry, len(r.Items))
	for id, item := range r.Items {
		p.multiEntries[id] = qpEntry{id: id, kind: item.Kind, lost: item.Lost, title: p.tr(qpKindLabel(item.Kind))}
	}
	l := p.live.history.live
	ids := slices.Clone(r.IDs)
	queue := p.queue
	l.enqueue(func(ctx context.Context) func() {
		texts := queue.ReadResume(ctx, r)
		return func() {
			for i, text := range texts {
				id := ids[i]
				if row, ok := p.multiEntries[id]; ok && row.text == "" {
					row.text = text
					row.title = shortText(text, 90)
					p.multiEntries[id] = row
				}
			}
			p.update()
		}
	})
}
