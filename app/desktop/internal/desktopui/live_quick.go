package desktopui

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	"github.com/egoist/mygo/ui"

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
	binding           *viewBinding
	seen, contentSeen uint64
	resetSelection    bool
	root              func(string)
	mergeDone         chan func()
	sendDone          chan func()
}

func bindQuick(session window.Panel, theme string, root func(string)) *quickPanelState {
	p := &quickPanelState{queue: session.Queue, theme: theme, visible: true, hovered: -1, keyboard: true}
	d := bindBrowser(session.Browser)
	d.read.Multiple = true
	d.read.OnPage = d.applyPanelSelection
	d.Events.Start(window.Observer{Wake: d.owner.Post, Update: d.applyPanelMetadata})
	d.read.Search.Initialized = true
	browse.RegisterProbe(d.read)
	p.live = &quickLive{binding: d, root: root, mergeDone: make(chan func(), 4), sendDone: make(chan func(), 4)}
	return p
}

func (q *quickLive) editSettings(edit form.Edit, after func()) {
	d := q.binding
	d.submitSettings(edit, refresh.Config, "设置已保存", after, nil)
}

// The cursor and the delayed preview need not point to the same entry.
func (d *viewBinding) applyPanelSelection(page desktopmodel.HistoryPage, _ []browse.Entry) {
	if d.read.Selected == "" || d.read.Current() == nil {
		d.read.Selected = page.Selected
	}
}

func (d *viewBinding) applyPanelMetadata(m window.Metadata) {
	labelsChanged := d.read.ObserveMetadata(m.Fields, m.Tags, m.PreviousLanguage)
	if m.Fields&refresh.Devices != 0 {
		d.read.Connected = true
		labelsChanged = d.read.ObserveDevices(d.Devices.SessionState, d.Devices.Peers()) || labelsChanged
	}
	if labelsChanged {
		d.read.ContentRevision++
	}
}

// Keep keyboard selection independent of the delayed hover preview.
func (q *quickLive) advance(p *quickPanelState) {
	d := q.binding
	if p.selected >= 0 && p.selected < len(p.rows) && q.seen == d.read.Revision {
		d.read.History.Select(p.rows[p.selected].id)
	}
	if p.previewID != "" {
		d.read.Selected = p.previewID
	}
	d.receiveUpdates()
	d.read.Browse(history.Reconcile)
	d.read.LoadDetail()
	d.read.ReleasePreviewHeap()
	d.scheduleWake()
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
	d := q.binding
	// The existing 300 ms editor debounce remains authoritative.
	if p.queryDue.IsZero() {
		q.advance(p)
	}
	if !d.read.Loaded && d.read.Problem != "" {
		p.telemetry.onHistoryReady(true)
	}
	// Do not project entries belonging to a superseded query while a new
	// search or filter request is still in flight.
	staleQuery := d.read.DisplayedKey != "" && d.read.DisplayedKey != d.read.QueryKey()
	if !staleQuery && (q.seen != d.read.Revision || q.contentSeen != d.read.ContentRevision) {
		q.projectRows(p)
	}

	if p.menu != "" {
		if rows := p.actions(); len(rows) > 0 && p.cursor >= len(rows) {
			p.cursor = len(rows) - 1
		}
	}

	if p.queryDue.IsZero() {
		d.read.BrowseRange(-1, max(p.selected, p.hovered), len(p.rows))
	}
	browse.NotifyProbe(d.read)
}

func (q *quickLive) projectRows(p *quickPanelState) {
	d := q.binding
	resultsChanged := q.seen != d.read.Revision
	q.seen, q.contentSeen = d.read.Revision, d.read.ContentRevision
	previousIndex := p.selected
	var previousID string
	if previousIndex >= 0 && previousIndex < len(p.rows) {
		previousID = p.rows[previousIndex].id
	}
	p.entries = make([]qpEntry, 0, len(d.read.Rows))
	for _, v := range d.read.Rows {
		kind := panelmodel.Content(d.read.Items[v.ID])
		text := v.Text
		if text == "" {
			text = v.Preview
		}
		title, smartBadge, colorSwatch, linkFavicon, mono := d.projectQuickSmartRow(v)
		p.entries = append(p.entries, qpEntry{
			highlights:     v.Highlights,
			id:             v.ID,
			title:          title,
			text:           text,
			kind:           kind,
			source:         d.read.SourceName(v.Source),
			age:            d.read.DisplayDate(d.read.EntryDisplayDate(v)),
			sourceAppName:  v.SourceAppName,
			sourceAppIcon:  v.SourceAppIcon,
			linkFavicon:    linkFavicon,
			colorSwatch:    colorSwatch,
			smartBadge:     smartBadge,
			tags:           slices.Clone(v.Tags),
			favorite:       v.Pinned,
			lost:           v.ContentLost,
			monospaceTitle: mono,
			previewError:   cmp.Or(v.PreviewError, v.ContentError),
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
		p.selected = max(0, slices.IndexFunc(p.rows, func(row qpEntry) bool { return row.id == d.read.History.ActiveID() }))
		if p.selected != previousIndex || previousID != d.read.History.ActiveID() {
			p.revealSelection = true
			p.clampGridTopForSelection()
		}
		if wasEmpty && len(p.rows) > 0 {
			p.revealSelection = true
		}
	}
	if p.sending() {
		if row := p.active(); row == nil || !d.Delivery.OwnsSend(row.id) {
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

func (p *quickPanelState) quickImageSize(e qpEntry) (float32, float32) {
	for _, v := range p.live.binding.read.Rows {
		if v.ID == e.id {
			return browse.ImageDimensions(v)
		}
	}

	return 0, 0
}

func (p *quickPanelState) quickImage(e qpEntry) browse.Preview {
	for _, v := range p.live.binding.read.Rows {
		if v.ID == e.id {
			return v.PreviewImage()
		}
	}
	return browse.Preview{}
}
func (p *quickPanelState) quickImageAvailable(e qpEntry) bool {
	for _, v := range p.live.binding.read.Rows {
		if v.ID == e.id {
			return v.Picture != nil || v.Image != nil
		}
	}
	return false
}
func (p *quickPanelState) quickImageLoading(e qpEntry) bool {
	if e.kind != panelmodel.File || e.lost {
		return false
	}
	l := p.live.binding
	if _, cached := l.read.Details.Cached(e.id); cached {
		return false
	}
	for _, v := range p.live.binding.read.Rows {
		if v.ID == e.id {
			return p.live.binding.read.ExpectImagePreview(v)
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
	d := p.live.binding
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
		if !d.busy {
			d.deleteLiveEntries([]string{e.id}, nil)
			if d.busy && !p.keyboard {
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
		q.binding.owner.Post()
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
	l := q.binding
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
	if q == nil || p.queue.Busy() || q.binding.busy || q.system == nil || q.system.IsBusy() {
		return
	}
	if paste && !q.system.PasteAvailable() {
		return
	}

	l := q.binding
	p.queue.Merge(l.Context, l.read.Items, p.panelNow(), q.postMerge, func(id string, gen uint64) {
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
		q.binding.owner.Post()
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
	l := p.live.binding
	ids := slices.Clone(r.IDs)
	queue := p.queue
	l.enqueue(func(ctx context.Context) func() {
		texts := queue.ReadResume(ctx, r)
		return func() {
			for i, text := range texts {
				id := ids[i]
				if row, ok := p.multiEntries[id]; ok && row.text == "" {
					row.text = text
					row.title = browse.ShortText(text, 90)
					p.multiEntries[id] = row
				}
			}
			p.update()
		}
	})
}
