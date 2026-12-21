package desktopui

import (
	"context"
	"time"
)

const detailReadLimit = 4

type detailRead struct {
	cancel   context.CancelFunc
	obsolete bool
	edge     int
}

// prefetchDetails consumes inclusive item indices from the list or grid viewport.
// Store IDs so background reconciliation cannot silently shift the window.
func (l *liveState) prefetchDetails(d *viewState, items []entry, first, last int) {
	l.detailWindow = nil
	if first >= 0 && last >= first && first < len(items) {
		last = min(last, len(items)-1)
		for i := first; i <= last; i++ {
			l.detailWindow = append(l.detailWindow, items[i].id)
		}
		for i := max(0, first-10); i < first; i++ {
			l.detailWindow = append(l.detailWindow, items[i].id)
		}
		for i := last + 1; i <= min(len(items)-1, last+10); i++ {
			l.detailWindow = append(l.detailWindow, items[i].id)
		}
	}
	l.loadDetail(d)
}

// The active detail retains one payload even when its list row scrolls away.
func (l *liveState) detailWanted(d *viewState, id string) bool {
	if _, ok := l.items[id]; !ok {
		return false
	}
	if id == d.selected {
		return true
	}
	for _, wanted := range l.detailWindow {
		if wanted == id {
			return true
		}
	}
	return false
}

func copyDetail(dst *entry, src entry) {
	dst.text, dst.image, dst.rich = src.text, src.image, src.rich
	dst.picture = src.picture
	dst.contentError, dst.folder = src.contentError, src.folder
	dst.contentLost, dst.contentBusy = src.contentLost, src.contentBusy
	dst.previewError = src.previewError
	dst.linkPreview, dst.verificationCode, dst.previewRevision = src.linkPreview, src.verificationCode, src.previewRevision
	dst.verificationCandidate = src.verificationCandidate
	dst.colorPreview, dst.jsonPreview, dst.qrPreview = src.colorPreview, src.jsonPreview, src.qrPreview
	dst.videoPreview = src.videoPreview
	dst.archivePreview = src.archivePreview
	dst.tablePreview = src.tablePreview
}

func samePreviews(a, b entry) bool {
	if a.verificationCode != b.verificationCode || a.qrPreview != b.qrPreview {
		return false
	}
	if (a.colorPreview == nil) != (b.colorPreview == nil) || (a.colorPreview != nil && *a.colorPreview != *b.colorPreview) {
		return false
	}
	if (a.jsonPreview == nil) != (b.jsonPreview == nil) || (a.jsonPreview != nil && *a.jsonPreview != *b.jsonPreview) {
		return false
	}
	if (a.videoPreview == nil) != (b.videoPreview == nil) || (a.videoPreview != nil && !a.videoPreview.Equal(*b.videoPreview)) {
		return false
	}
	if (a.archivePreview == nil) != (b.archivePreview == nil) || (a.archivePreview != nil && !a.archivePreview.Equal(*b.archivePreview)) {
		return false
	}
	if (a.tablePreview == nil) != (b.tablePreview == nil) || (a.tablePreview != nil && !a.tablePreview.Equal(*b.tablePreview)) {
		return false
	}
	if (a.linkPreview == nil) != (b.linkPreview == nil) {
		return false
	}
	if a.linkPreview != nil {
		al, bl := a.linkPreview, b.linkPreview
		if al.siteName != bl.siteName || al.title != bl.title || al.description != bl.description || al.canonical != bl.canonical ||
			(al.favicon == nil) != (bl.favicon == nil) || (al.thumbnail == nil) != (bl.thumbnail == nil) {
			return false
		}
	}
	return true
}

func (l *liveState) dropDetail(d *viewState, id string) {
	if read := l.detailReads[id]; read != nil {
		read.obsolete = true
		read.cancel()
	}
	if _, ok := l.details[id]; !ok {
		return
	}
	delete(l.details, id)
	if l.retained != nil && l.retained.id == id {
		copyDetail(l.retained, entry{})
	}
	for i := range d.entries {
		if d.entries[i].id == id {
			copyDetail(&d.entries[i], entry{})
		}
	}
	l.contentSerial++
}

func (l *liveState) replaceDetailPicture(d *viewState, id string, pic *historyImage) {
	v, ok := l.details[id]
	if !ok {
		return
	}
	v.picture = pic
	if pic != nil {
		v.image = pic.bitmap
	} else {
		v.image = nil
	}
	l.details[id] = v
	if l.retained != nil && l.retained.id == id {
		copyDetail(l.retained, v)
	}
	for i := range d.entries {
		if d.entries[i].id == id {
			copyDetail(&d.entries[i], v)
		}
	}
	l.contentSerial++
}

// releaseSelectedOriginal drops the selected preview tier (edge == 0) and
// cancels its reads when leaving the History workspace.
func (l *liveState) releaseSelectedOriginal(d *viewState) {
	for id, read := range l.detailReads {
		if read.edge == 0 {
			read.obsolete = true
			read.cancel()
		}
		_ = id
	}
	for id, v := range l.details {
		if v.picture != nil && v.picture.edge == 0 {
			l.dropDetail(d, id)
		}
	}
}

// All cache and scheduler changes run on the view thread. Canceled reads keep
// their slot until completion, bounding work even during rapid scrolling.
func (l *liveState) loadDetail(d *viewState) {
	if l.key != d.liveQueryKey() || l.ctx.Err() != nil || (l.foregroundLoading && l.key != l.displayedKey) {
		return
	}
	onHistory := d.page == "" || d.page == "history"
	edge := thumbnailEdge(len(l.detailWindow) + 1)
	wantedEdge := func(id string) int {
		if onHistory && id == d.selected {
			return 0
		}
		return edge
	}
	needsPreviews := func(id string, v entry) bool {
		// Enrichment increments the item revision. Refresh its annotation without
		// invalidating the cached clipboard content.
		it := l.items[id]
		if v.previewRevision == it.Revision {
			return false
		}
		return v.linkPreview != nil || v.canLoadPreviews(it)
	}
	for id, read := range l.detailReads {
		it := l.items[id]
		wrongTier := (it.Kind == "image" || it.Kind == "files") && ((read.edge == 0) != (wantedEdge(id) == 0) || (read.edge > wantedEdge(id) && wantedEdge(id) > 0))
		if !l.detailWanted(d, id) || wrongTier {
			read.obsolete = true
			read.cancel()
		}
	}
	// Once a job exhausts its retries, avoid repeating the same burst for
	// every neighbor. A new selection or query resumes the paused window.
	prefetchPaused := false
	for id, v := range l.details {
		if !l.detailWanted(d, id) || (v.contentBusy && l.detailKey != d.selected) {
			l.dropDetail(d, id)
			continue
		}
		prefetchPaused = prefetchPaused || v.contentBusy
		targetEdge := wantedEdge(id)
		if v.picture == nil || v.picture.matches(targetEdge) {
			continue
		}
		if !onHistory && v.picture.edge == 0 {
			l.dropDetail(d, id)
			continue
		}
		// Demote a deselected full-resolution preview directly back to its
		// cached thumbnail when available, releasing the full-size bitmap
		// immediately without a blank/shimmer frame or IPC refetch.
		if targetEdge > 0 && v.picture.edge == 0 && v.picture.thumbnail != nil && v.picture.thumbnail.matches(targetEdge) {
			l.replaceDetailPicture(d, id, v.picture.thumbnail)
		}
	}
	prevDetailKey := l.detailKey
	l.detailKey = d.selected
	selectedDetail, cached := l.details[d.selected]
	_, exists := l.items[d.selected]
	l.detailBusy = exists && !cached
	if l.detailReads == nil {
		l.detailReads = map[string]*detailRead{}
	}
	// Reserve the next per-view job for selection instead of leaving it behind
	// four neighbors waiting for the process-wide request slot. Cancelled jobs
	// keep their slot until completion, so the four-job bound remains intact.
	selectionNeedsRead := exists && (!cached || (selectedDetail.picture != nil && !selectedDetail.picture.matches(wantedEdge(d.selected))) || needsPreviews(d.selected, selectedDetail))
	if selectionNeedsRead {
		if l.detailLoadingSince.IsZero() || prevDetailKey != d.selected {
			l.detailLoadingSince = time.Now()
		}
	} else {
		l.detailLoadingSince = time.Time{}
	}
	if selectionNeedsRead && l.detailReads[d.selected] == nil && len(l.detailReads) >= detailReadLimit {
		cancelling := false
		for _, read := range l.detailReads {
			cancelling = cancelling || read.obsolete
		}
		if !cancelling {
			for _, read := range l.detailReads {
				if read.edge > 0 {
					read.obsolete = true
					read.cancel()
					break
				}
			}
		}
	}
	order := append([]string{d.selected}, l.detailWindow...)
	for _, id := range order {
		if len(l.detailReads) >= detailReadLimit || (prefetchPaused && id != d.selected) {
			break
		}
		it, ok := l.items[id]
		if !ok {
			continue
		}
		cached, hasDetail := l.details[id]
		hasWantedContent := hasDetail && (cached.picture == nil || cached.picture.matches(wantedEdge(id)))
		refreshPreviews := hasWantedContent && needsPreviews(id, cached)
		if hasWantedContent && !refreshPreviews {
			continue
		}
		if _, ok := l.detailReads[id]; ok {
			continue
		}
		ctx, cancel := context.WithTimeout(l.ctx, 8*time.Second)
		read := &detailRead{cancel: cancel, edge: wantedEdge(id)}
		l.detailReads[id] = read
		epoch, key := l.detailEpoch, l.key
		go func() {
			defer cancel()
			v := cached
			if refreshPreviews {
				v.refreshPreviews(ctx, l.client, it, read.edge)
			} else {
				v = loadSearchEntry(ctx, l.client, it, read.edge)
			}
			apply := func() {
				delete(l.detailReads, id)
				if l.trackPreviewHeap && (it.Kind == "image" || v.picture != nil) {
					l.previewHeapDue = time.Now().Add(previewHeapQuietPeriod)
				}
				current, present := l.items[id]
				if !read.obsolete && epoch == l.detailEpoch && key == d.liveQueryKey() && present && current.Revision == it.Revision && l.detailWanted(d, id) && (v.picture == nil || v.picture.matches(wantedEdge(id))) {
					prev, hadPrev := l.details[id]
					if v.picture != nil && v.picture.edge == 0 && v.picture.thumbnail == nil && hadPrev && prev.picture != nil {
						if prev.picture.edge > 0 {
							v.picture.thumbnail = prev.picture
						} else if prev.picture.thumbnail != nil {
							v.picture.thumbnail = prev.picture.thumbnail
						}
					}
					l.details[id] = v
					if l.retained != nil && l.retained.id == id {
						copyDetail(l.retained, v)
					}
					for i := range d.entries {
						if d.entries[i].id == id {
							copyDetail(&d.entries[i], v)
						}
					}
					if !refreshPreviews || !hadPrev || !samePreviews(prev, v) {
						l.contentSerial++
					}
				}
				l.loadDetail(d)
			}
			select {
			case l.results <- apply:
				l.wake()
			case <-l.ctx.Done():
			}
		}()
	}
}
