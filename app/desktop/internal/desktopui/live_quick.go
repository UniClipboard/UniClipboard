package desktopui

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

type quickLive struct {
	system            *quickpanel.Controller
	d                 *viewState
	seen, contentSeen uint64
	resetSelection    bool
	root              func(string)
	mergeDone         chan func()
}

func newLiveQuick(ctx context.Context, client *api.Client, theme string, root func(string)) *quickPanelState {
	p := &quickPanelState{theme: theme, visible: true, hovered: -1, keyboard: true}
	desktop := NewDesktop(ctx, client)
	p.live = &quickLive{d: desktop.d, root: root, mergeDone: make(chan func(), 4)}
	p.live.d.queryOverride = func() engineapi.HistorySearchQuery { return p.searchQuery() }
	return p
}
func (p *quickPanelState) searchQuery() engineapi.HistorySearchQuery {
	q := engineapi.HistorySearchQuery{TextTerms: queryLiteral(p.literalQuery()), TagMatch: "all", Sort: p.live.d.historySortMode()}
	add := func(dim, value string) {
		switch dim {
		case "type":
			switch value {
			case "文本":
				q.Types = append(q.Types, "text")
			case "富文本":
				q.Types = append(q.Types, "richtext")
			case "图片":
				q.Types = append(q.Types, "image")
			case "文件":
				q.Types = append(q.Types, "files")
			case "文件夹":
				q.Types = append(q.Types, "directory", "directory_reference")
			}
		case "tag":
			if !slices.Contains(q.Tags, value) {
				q.Tags = append(q.Tags, value)
			}
		case "source":
			q.Sources = append(q.Sources, searchSource(value))
		case "time":
			d := viewState{timeRange: map[string]string{
				"今天":      "today",
				"昨天":      "yesterday",
				"前天":      "day_before_yesterday",
				"最近 7 天":  "last_7d",
				"最近 30 天": "last_30d",
				"本周":      "this_week",
				"上周":      "last_week",
				"本月":      "this_month",
				"上月":      "last_month",
			}[value]}
			t := d.liveQuery()
			q.CreatedFromMs, q.CreatedBeforeMs = t.FromMs, t.BeforeMs
		case "extension":
			ext := strings.TrimPrefix(strings.ToLower(value), ".")
			if ext != "" && !slices.Contains(q.Extensions, ext) {
				q.Extensions = append(q.Extensions, ext)
			}
		}
	}
	if p.favoriteOnly {
		add("tag", plugin.TagFavorite)
	}
	if p.kind != "" {
		add("type", p.kind)
	}
	for _, f := range p.chips {
		add(f.dimension, f.value)
	}
	return q
}
func (q *quickLive) poll(p *quickPanelState) {
	if !p.isBlurPending() && q.mergeDone != nil {
		for {
			select {
			case fn := <-q.mergeDone:
				fn()
			default:
				goto drained
			}
		}
	}
drained:
	d := q.d
	l := d.live
	// The existing 300 ms editor debounce remains authoritative.
	if p.queryDue.IsZero() {
		d.search.buffer = p.query
		d.search.start = len([]rune(p.query))
		d.search.end = d.search.start
		if p.previewID != "" {
			d.selected = p.previewID
		}
		l.poll(d)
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
		previousRows := p.rows
		p.entries = nil
		for _, v := range d.entries {
			kind := kindName(v.kind)
			for _, part := range l.items[v.id].Parts {
				if v.kind == 0 && part.MIME == "text/html" {
					kind = "富文本"
				}
			}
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
			p.reconcileSelection(previousRows)
			if wasEmpty && len(p.rows) > 0 {
				p.revealSelection = true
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

	if p.queryDue.IsZero() && !l.loading && !time.Now().Before(l.pageRetry) && l.cursor != "" && (p.selected >= len(p.rows)-8 || p.hovered >= len(p.rows)-8) {
		l.loadHistory(d, true)
	}
	benchNotifyView(d)
}

func (p *quickPanelState) reconcileSelection(previousRows []qpEntry) {
	if p.selected < 0 || p.selected >= len(previousRows) || len(p.rows) == 0 {
		p.selected = 0
		return
	}
	selectedID := previousRows[p.selected].id
	if at := slices.IndexFunc(p.rows, func(row qpEntry) bool { return row.id == selectedID }); at >= 0 {
		p.selected = at
		return
	}
	// After removal the next result occupies the vacated position.
	p.selected = min(p.selected, len(p.rows)-1)
	p.revealSelection = true
	p.clampGridTopForSelection()
}

func (p *quickPanelState) quickImageSize(e qpEntry) (float32, float32) {
	for _, v := range p.live.d.entries {
		if v.id == e.id {
			return imageDimensions(v)
		}
	}

	return 0, 0
}

func (p *quickPanelState) quickImage(e qpEntry) bitmapPreview {
	for _, v := range p.live.d.entries {
		if v.id == e.id {
			return v.bitmapPreview()
		}
	}
	return bitmapPreview{}
}
func (p *quickPanelState) quickImageAvailable(e qpEntry) bool {
	for _, v := range p.live.d.entries {
		if v.id == e.id {
			return v.picture != nil || v.image != nil
		}
	}
	return false
}
func (p *quickPanelState) quickImageLoading(e qpEntry) bool {
	if e.kind != "文件" || e.lost {
		return false
	}
	l := p.live.d.live
	if _, cached := l.details[e.id]; cached {
		return false
	}
	for _, v := range p.live.d.entries {
		if v.id == e.id {
			return p.live.d.expectImagePreview(v)
		}
	}
	return false
}
func (p *quickPanelState) quickHasImagePreview(e qpEntry) bool {
	return e.kind == "图片" || (e.kind == "文件" && (p.quickImageAvailable(e) || p.quickImageLoading(e)))
}
func (p *quickPanelState) liveRelaxations() []qpRelaxation {
	q := p.searchQuery()
	queries := []engineapi.HistorySearchQuery{}
	dims := []string{}
	add := func(dim string, on bool, edit func(*engineapi.HistorySearchQuery)) {
		if !on {
			return
		}
		trial := copySearchQuery(q)
		edit(&trial)
		dims = append(dims, dim)
		queries = append(queries, trial)
	}
	add("favorite", p.favoriteOnly, func(q *engineapi.HistorySearchQuery) {
		q.Tags = slices.DeleteFunc(q.Tags, func(t string) bool { return t == plugin.TagFavorite })
	})
	add("type", len(q.Types) > 0, func(q *engineapi.HistorySearchQuery) { q.Types = nil })
	hasNonFavTag := slices.ContainsFunc(q.Tags, func(t string) bool { return t != plugin.TagFavorite })
	add("tag", hasNonFavTag, func(q *engineapi.HistorySearchQuery) {
		if p.favoriteOnly {
			q.Tags = []string{plugin.TagFavorite}
		} else {
			q.Tags = nil
		}
	})
	add("time", q.CreatedFromMs > 0 || q.CreatedBeforeMs > 0, func(q *engineapi.HistorySearchQuery) { q.CreatedFromMs = 0; q.CreatedBeforeMs = 0 })
	add("source", len(q.Sources) > 0, func(q *engineapi.HistorySearchQuery) { q.Sources = nil })
	add("extension", len(q.Extensions) > 0, func(q *engineapi.HistorySearchQuery) { q.Extensions = nil })
	l := p.live.d.live
	l.requestCounts(queries)
	out := []qpRelaxation{}
	labels := map[string]string{"favorite": "去掉 ★ 已收藏", "type": "去掉所有类型", "tag": "去掉所有标签", "time": "时间范围扩大到全部", "source": "包含所有设备", "extension": "去掉扩展名限制"}
	for i, q := range queries {
		if n, ok := l.counts[searchQueryKey(q)]; ok && n > 0 {
			out = append(out, qpRelaxation{dimension: dims[i], label: p.tr(labels[dims[i]]), count: int(n)})
		}
	}
	if len(out) > 3 {
		out = out[:3]
	}
	return out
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
	d := p.live.d
	if p.live.system != nil && p.live.system.Busy {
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
	p.menu = ""
	p.update()
}

// OpenQuickPanel uses the same target capture path for tray and global activation.
func (s *Desktop) OpenQuickPanel() {
	if s.d.openQuickPanel != nil {
		s.d.openQuickPanel()
	}
}

var (
	errMergeTooLarge    = errors.New("merged content exceeds limit")
	errMergeNoPlainText = errors.New("history item has no plain-text representation")
	errMergeUnavailable = errors.New("history item content unavailable")
)

func qpIsPlainTextMIME(raw string) bool {
	if raw == "" {
		return false
	}
	media, _, err := mime.ParseMediaType(raw)
	if err != nil {
		return strings.EqualFold(strings.TrimSpace(raw), engine.MimeText)
	}
	return strings.EqualFold(media, engine.MimeText)
}

func qpFindPlainTextPart(it api.HistoryItem) (int, bool) {
	for i, part := range it.Parts {
		if qpIsPlainTextMIME(part.MIME) {
			return i, true
		}
	}
	return -1, false
}

func qpMergeRequestID() string {
	var raw [8]byte
	_, _ = rand.Read(raw[:])
	return "qp-merge-" + hex.EncodeToString(raw[:])
}

func resolvePlainTextPart(ctx context.Context, client *api.Client, id string, cached map[string]api.HistoryItem) (int, error) {
	it, ok := cached[id]
	if !ok || len(it.Parts) == 0 {
		fetched, err := client.GetHistory(ctx, id)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return -1, err
			}
			return -1, fmt.Errorf("%w: %w", errMergeUnavailable, err)
		}
		it = fetched
	}
	idx, ok := qpFindPlainTextPart(it)
	if !ok {
		return -1, errMergeNoPlainText
	}
	return idx, nil
}

func resolveUnconfirmedMerge(ctx context.Context, client *api.Client, reqID string) (historyID, nextReqID string, stillUnconfirmed bool, err error) {
	sub, err := client.Submission(ctx, reqID)
	if err != nil {
		var apiErr *api.Error
		if api.ReasonOf(err) == string(engineapi.CodeNotFound) || (errors.As(err, &apiErr) && apiErr.Status == 404) {
			return "", reqID, false, nil
		}
		return "", reqID, true, err
	}
	switch sub.Phase {
	case engineapi.SubmissionCommitted:
		if sub.HistoryID != "" {
			return string(sub.HistoryID), reqID, false, nil
		}
	case engineapi.SubmissionFailed:
		return "", qpMergeRequestID(), false, nil
	}
	return "", reqID, false, nil
}

func isUnconfirmedSubmitError(err error) bool {
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if api.ReasonOf(err) == string(engineapi.CodeTimeout) {
		return true
	}
	var apiErr *api.Error
	return !errors.As(err, &apiErr)
}

func readMergedTextParts(ctx context.Context, client *api.Client, ids []string, cached map[string]api.HistoryItem, sep string) (string, error) {
	const maxMergedBytes = 16 << 20
	sepBytes := max(0, len(ids)-1) * len(sep)
	if sepBytes > maxMergedBytes {
		return "", errMergeTooLarge
	}
	budget := maxMergedBytes - sepBytes

	parts := make([]string, 0, len(ids))
	totalBytes := 0
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		partIdx, err := resolvePlainTextPart(ctx, client, id, cached)
		if err != nil {
			return "", err
		}
		rc, err := client.HistoryContent(ctx, id, partIdx)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return "", err
			}
			return "", fmt.Errorf("%w: %w", errMergeUnavailable, err)
		}
		if rc.MIME != "" && !qpIsPlainTextMIME(rc.MIME) {
			_ = rc.Close()
			return "", errMergeNoPlainText
		}
		raw, err := io.ReadAll(io.LimitReader(rc, int64(budget-totalBytes)+1))
		_ = rc.Close()
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
				return "", err
			}
			return "", fmt.Errorf("%w: %w", errMergeUnavailable, err)
		}
		totalBytes += len(raw)
		if totalBytes > budget {
			return "", errMergeTooLarge
		}
		parts = append(parts, string(raw))
	}
	return strings.Join(parts, sep), nil
}

func fetchAndSubmitMergedText(ctx context.Context, client *api.Client, reqID string, unconfirmed bool, ids []string, cached map[string]api.HistoryItem, sep string) (historyID, nextReqID string, nextUnconfirmed bool, err error) {
	if unconfirmed && reqID != "" {
		historyID, reqID, nextUnconfirmed, err = resolveUnconfirmedMerge(ctx, client, reqID)
		if err != nil || historyID != "" {
			return historyID, reqID, nextUnconfirmed, err
		}
	}
	if reqID == "" {
		reqID = qpMergeRequestID()
	}

	merged, err := readMergedTextParts(ctx, client, ids, cached, sep)
	if err != nil {
		return "", reqID, false, err
	}
	if err := ctx.Err(); err != nil {
		return "", reqID, false, err
	}
	res, err := client.Submit(ctx, api.SubmitInput{
		RequestID:   reqID,
		LocalOnly:   true,
		SuppressCue: true,
		Snapshot: clip.Snapshot{
			Parts: []clip.Part{{Format: engine.MimeText, Data: []byte(merged)}},
		},
	})
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", reqID, false, err
		}
		if isUnconfirmedSubmitError(err) {
			return "", reqID, true, err
		}
		return "", "", false, err
	}
	if res.Error != nil {
		return "", "", false, res.Error
	}
	if res.Phase == engineapi.SubmissionFailed {
		return "", "", false, errors.New("merged commit failed")
	}
	if res.HistoryID == "" {
		return "", reqID, true, errors.New("merged commit returned empty history id")
	}
	return string(res.HistoryID), reqID, false, nil
}

func (p *quickPanelState) startMergedApply(historyID string, paste, keep bool, gen uint64) {
	q := p.live
	if q == nil || q.system == nil || !p.visible || p.mergeGen != gen {
		return
	}
	err := q.system.StartLocalOnly(historyID, false, paste, keep, func(succeeded bool) {
		if succeeded && !keep && p.mergeGen == gen {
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
	if q == nil || p.mergeBusy || q.d.live.busy || q.system == nil || q.system.Busy {
		return
	}
	if paste && !q.system.CanPaste {
		return
	}
	ids := slices.Clone(p.multiIDs)
	if len(ids) < 2 {
		return
	}

	selKey := p.mergeSelectionKey()
	if p.mergeReqKey != selKey {
		p.mergeReqKey = selKey
		p.mergeReqID = qpMergeRequestID()
		p.mergeReqUnconfirmed = false
		p.mergeCommittedID = ""
	}
	if p.mergeReqID == "" {
		p.mergeReqID = qpMergeRequestID()
	}
	gen := p.mergeGen
	if p.mergeCommittedID != "" {
		p.startMergedApply(p.mergeCommittedID, paste, keep, gen)
		return
	}

	cached := make(map[string]api.HistoryItem, len(ids))
	for _, id := range ids {
		if it, ok := q.d.live.items[id]; ok {
			cached[id] = it
		}
	}
	reqID := p.mergeReqID
	unconfirmed := p.mergeReqUnconfirmed
	sep := p.mergeSeparator().value
	client := q.d.live.client
	baseCtx := q.d.live.ctx
	mergeCtx, cancel := context.WithCancel(baseCtx)
	p.mergeCancel = cancel
	p.mergeBusy = true
	p.mergeSince = p.panelNow()
	p.update()

	go func() {
		callCtx, timeoutCancel := context.WithTimeout(mergeCtx, 15*time.Second)
		defer timeoutCancel()

		historyID, nextReqID, nextUnconfirmed, mergeErr := fetchAndSubmitMergedText(callCtx, client, reqID, unconfirmed, ids, cached, sep)
		if q.mergeDone == nil || mergeCtx.Err() != nil {
			cancel()
			return
		}
		fn := func() {
			defer cancel()
			if p.mergeGen != gen || !p.visible || mergeCtx.Err() != nil {
				return
			}
			p.mergeCancel = nil
			p.mergeBusy = false
			p.mergeSince = time.Time{}
			p.mergeReqID = nextReqID
			p.mergeReqUnconfirmed = nextUnconfirmed
			if mergeErr != nil {
				p.update()
				return
			}
			p.mergeCommittedID = historyID
			p.startMergedApply(historyID, paste, keep, gen)
		}
		select {
		case q.mergeDone <- fn:
			q.d.live.wake()
		case <-mergeCtx.Done():
			cancel()
		}
	}()
}
