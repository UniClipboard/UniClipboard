package panel

import (
	"cmp"
	"context"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/refresh"
	form "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/settings"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/window"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/opening"
)

type quickLive struct {
	system            panelmodel.System
	binding           *opening.Binding
	seen, contentSeen uint64
	resetSelection    bool
	root              func(string)
	mergeDone         chan func()
	sendDone          chan func()
}

// NewView binds one panel to its own browser and queue. A caller can supply
// already-loaded rows without opening a service connection or a native window.
func NewView(d *opening.Binding, queue panelmodel.Queue, theme string, root func(string)) *View {
	p := &View{queue: queue, theme: theme, visible: true, hovered: -1, keyboard: true}
	d.Browse.Multiple = true
	// Only completed image jobs arm the panel's one-shot deadline.
	d.Browse.PreviewHeapDelay = time.Second
	d.Browse.Search.Initialized = true
	browse.RegisterProbe(d.Browse)
	p.live = &quickLive{binding: d, root: root, mergeDone: make(chan func(), 4), sendDone: make(chan func(), 4)}
	d.Browse.OnPage = p.live.applyPanelSelection
	return p
}

// Start attaches the service observer for a live opening. The session owner
// closes it together with the view.
func (p *View) Start() {
	d := p.live.binding
	d.Events.Start(window.Observer{Wake: d.Owner.Post, Update: p.live.applyPanelMetadata, Recover: func() {
		p.live.applyPanelMetadata(window.Metadata{Fields: refresh.Devices, StatusUnavailable: true})
	}})
}

func (q *quickLive) editSettings(edit form.Edit, after func()) {
	d := q.binding
	d.SubmitSettings(edit, refresh.Config, "设置已保存", after, nil)
}

// The cursor and the delayed preview need not point to the same entry.
func (q *quickLive) applyPanelSelection(page desktopmodel.HistoryPage, _ []browse.Entry) {
	d := q.binding
	if d.Browse.Selected == "" || d.Browse.Current() == nil {
		d.Browse.Selected = page.Selected
	}
}

func (q *quickLive) applyPanelMetadata(m window.Metadata) {
	d := q.binding
	labelsChanged := d.Browse.ObserveMetadata(m.Fields, m.Tags, m.PreviousLanguage)
	if m.Fields&refresh.Devices != 0 {
		d.Browse.Connected = !m.StatusUnavailable
	}
	if m.Fields&(refresh.Devices|refresh.Config) != 0 {
		labelsChanged = d.Browse.ObserveDevices(d.Devices.SessionState, d.Devices.Peers()) || labelsChanged
	}
	if labelsChanged {
		d.Browse.ContentRevision++
	}
}

// Keep keyboard selection independent of the delayed hover preview.
func (q *quickLive) advance(p *View) {
	d := q.binding
	if p.selected >= 0 && p.selected < len(p.rows) && q.seen == d.Browse.Revision {
		d.Browse.History.Select(p.rows[p.selected].id)
	}
	if id, _, _ := p.Preview(); id != "" {
		d.Browse.Selected = id
	}
	d.Drain()
	d.Browse.Browse(history.Reconcile)
	d.Browse.LoadDetail()
	d.Browse.ReleasePreviewHeap()
	d.Schedule()
}

func drainCompletions(done <-chan func()) {
	for {
		select {
		case apply := <-done:
			apply()
		default:
			return
		}
	}
}

// Poll applies completed reads and writes on the serial window owner.
func (p *View) Poll() {
	q := p.live
	if !p.isBlurPending() {
		drainCompletions(q.mergeDone)
		drainCompletions(q.sendDone)
	}
	d := q.binding
	// The existing 300 ms editor debounce remains authoritative.
	if p.queryDue.IsZero() {
		q.advance(p)
	}
	if !d.Browse.Loaded && d.Browse.Problem != "" {
		p.telemetry.onHistoryReady(true)
	}
	// Do not project entries belonging to a superseded query while a new
	// search or filter request is still in flight.
	staleQuery := d.Browse.DisplayedKey != "" && d.Browse.DisplayedKey != d.Browse.QueryKey()
	if !staleQuery && (q.seen != d.Browse.Revision || q.contentSeen != d.Browse.ContentRevision) {
		q.projectRows(p)
	}

	if p.menu != "" {
		if rows := p.actions(); len(rows) > 0 && p.cursor >= len(rows) {
			p.cursor = len(rows) - 1
		}
	}

	if p.queryDue.IsZero() {
		d.Browse.BrowseRange(-1, max(p.selected, p.hovered), len(p.rows))
	}
	browse.NotifyProbe(d.Browse)
}

func (q *quickLive) projectRows(p *View) {
	d := q.binding
	resultsChanged := q.seen != d.Browse.Revision
	q.seen, q.contentSeen = d.Browse.Revision, d.Browse.ContentRevision
	previousIndex := p.selected
	var previousID string
	if previousIndex >= 0 && previousIndex < len(p.rows) {
		previousID = p.rows[previousIndex].id
	}
	p.entries = make([]qpEntry, 0, len(d.Browse.Rows))
	for _, v := range d.Browse.Rows {
		kind := panelmodel.Content(d.Browse.Items[v.ID])
		text := v.Text
		if text == "" {
			text = v.Preview
		}
		title, smartBadge, colorSwatch, linkFavicon, mono := q.projectQuickSmartRow(v)
		p.entries = append(p.entries, qpEntry{
			highlights:     v.Highlights,
			id:             v.ID,
			title:          title,
			text:           text,
			kind:           kind,
			source:         d.Browse.SourceName(v.Source),
			age:            d.Browse.DisplayDate(d.Browse.EntryDisplayDate(v)),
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
	// Both projections are read-only until the next revision replaces them.
	p.rows = p.entries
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
		p.selected = max(0, slices.IndexFunc(p.rows, func(row qpEntry) bool { return row.id == d.Browse.History.ActiveID() }))
		if p.selected != previousIndex || previousID != d.Browse.History.ActiveID() {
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

func (p *View) quickImageSize(e qpEntry) (float32, float32) {
	for _, v := range p.live.binding.Browse.Rows {
		if v.ID == e.id {
			return browse.ImageDimensions(v)
		}
	}

	return 0, 0
}

func (p *View) quickImage(e qpEntry) browse.Preview {
	for _, v := range p.live.binding.Browse.Rows {
		if v.ID == e.id {
			return v.PreviewImage()
		}
	}
	return browse.Preview{}
}
func (p *View) quickImageAvailable(e qpEntry) bool {
	for _, v := range p.live.binding.Browse.Rows {
		if v.ID == e.id {
			return v.Picture != nil || v.Image != nil
		}
	}
	return false
}
func (p *View) quickImageLoading(e qpEntry) bool {
	if e.kind != panelmodel.File || e.lost {
		return false
	}
	l := p.live.binding
	if _, cached := l.Browse.Details.Cached(e.id); cached {
		return false
	}
	for _, v := range p.live.binding.Browse.Rows {
		if v.ID == e.id {
			return p.live.binding.Browse.ExpectImagePreview(v)
		}
	}
	return false
}
func (p *View) quickHasImagePreview(e qpEntry) bool {
	return e.kind == panelmodel.Image || (e.kind == panelmodel.File && (p.quickImageAvailable(e) || p.quickImageLoading(e)))
}
func (p *View) liveAction(id string) {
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
		if !d.Busy {
			d.Delete([]string{e.id}, nil)
			if d.Busy && !p.keyboard {
				p.SelectRow(p.ActiveIndex())
			}
		}
	case "favorite":
		d.ToggleFavorites([]string{e.id})
	}
	p.closeMenu()
	p.update()
}

func (p *View) finishQuickSend(notice cuemodel.SendNotice, succeeded bool) {
	if !p.visible {
		return
	}
	p.sendSince = time.Time{}
	if !succeeded {
		p.update()
		return
	}
	if p.OnSendQueued != nil {
		p.OnSendQueued(notice)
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
		q.binding.Owner.Post()
	case <-ctx.Done():
	}
}

func (p *View) liveSendTo(target string) {
	q := p.live
	if q == nil || !p.visible || !p.CanSendActive() {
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

func (p *View) startMergedApply(historyID string, paste, keep bool, gen uint64) {
	q := p.live
	if q == nil || q.system == nil || !p.visible || p.queue.Generation() != gen {
		return
	}
	err := q.system.StartLocalOnly(historyID, false, paste && !p.copyOnly(), keep, func(succeeded bool) {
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

func (p *View) liveMergeAndApply(paste, keep bool) {
	q := p.live
	if q == nil || p.queue.Busy() || q.binding.Busy || q.system == nil || q.system.IsBusy() {
		return
	}
	paste = paste && !p.copyOnly()
	var allowSubmit func(context.Context) bool
	if paste && !q.system.PasteAvailable() && p.queue.CommittedID() == "" {
		// Only copy can proceed without a target. Confirm the preference
		// in the merge worker before creating history.
		allowSubmit = q.system.RequiresCopyOnly
		paste = false
	}

	l := q.binding
	p.queue.Merge(l.Context, l.Browse.Items, p.panelNow(), allowSubmit, q.postMerge, func(id string, gen uint64) {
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
		q.binding.Owner.Post()
	case <-ctx.Done():
	}
}

// Rehydrate the selected labels only in the reopened view. Do not read every
// source or depend on the current query including the entire selection.
func (p *View) restoreMerge(r panelmodel.Resume) {
	p.multiMode = true
	p.queue.Restore(r)
	p.multiEntries = make(map[string]qpEntry, len(r.Items))
	for id, item := range r.Items {
		p.multiEntries[id] = qpEntry{id: id, kind: item.Kind, lost: item.Lost, title: p.tr(qpKindLabel(item.Kind))}
	}
	l := p.live.binding
	ids := slices.Clone(r.IDs)
	queue := p.queue
	l.Enqueue(func(ctx context.Context) func() {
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
