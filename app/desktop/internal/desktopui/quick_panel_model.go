package desktopui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
	"github.com/uniclipboard/unic/plugin"
)

type qpEntry struct {
	highlights                         []engineapi.HistorySearchRange
	id, title, text, kind, source, age string
	sourceAppName                      string
	sourceAppIcon                      ui.ImageSource
	linkFavicon                        ui.ImageSource
	colorSwatch                        *s.Color
	smartBadge                         string
	previewError                       string
	tags                               []string
	favorite, lost, monospaceTitle     bool
}
type qpFilter struct {
	dimension, value, label, matched string
	start, end                       int
	replace                          bool
}
type qpSuggestionKey struct {
	query, kind, language string
	start, end            int
	favoriteOnly          bool
	sourcesRevision       uint64
	live                  *quickLive
}

type qpSuggestionCache struct {
	key     qpSuggestionKey
	chips   []qpFilter
	options []qpFilter
	version uint64
}

type qpAction struct {
	id, label, shortcut string
	enabled             bool
}

type qpPanelMount struct {
	context     *ui.Context
	window      *mygo.Window
	deadline    time.Time
	cancelTimer func()
	posted      bool
	applying    bool
}

type qpRowClick struct {
	row   ui.Element
	id    string
	at    time.Time
	point ui.Point
}

type quickPanelState struct {
	colors *boardui.ColorTheme

	live      *quickLive
	telemetry *qpTelemetry

	revealSelection      bool
	keySequence          shortcutSequence
	windowZoom, textZoom int

	blurDue                       time.Time
	blurObservedDuringConsent     bool
	nativeFocused                 func() bool
	imageDragging                 bool
	imageDragStart, imagePanStart ui.Point

	quit        func()
	relaxCursor int
	actualSize  bool
	imageID     string
	imagePan    ui.Point

	theme, query, kind   string
	favoriteOnly         bool
	multiMode            bool
	listBrowsing         bool
	composing            bool
	suppressSpaceText    bool
	suppressSpaceQuery   string
	commandLabelOverride string
	multiIDs             []string
	multiEntries         map[string]qpEntry
	mergeSepID           string

	mergeBusy                                      bool
	mergeSince                                     time.Time
	mergeGen                                       uint64
	mergeCancel                                    context.CancelFunc
	mergeReqKey, mergeReqID, mergeCommittedID      string
	mergeReqUnconfirmed                            bool
	queryStart, queryEnd                           int
	entries, rows                                  []qpEntry
	chips                                          []qpFilter
	selected, hovered, gridTop                     int
	visible, keyboard, suggestOpen, suggestFocused bool
	bottomUp                                       bool
	suggestBelow                                   bool
	suggestCursor                                  int
	menu                                           string
	cursor                                         int
	previewID, pendingPreview, lastPreviewID       string
	expanded                                       bool
	satelliteScroll                                *ui.ScrollState
	queryDue, previewDue                           time.Time
	now                                            time.Time
	input                                          ui.Element
	panelMount                                     *qpPanelMount
	viewRevision                                   *ui.Signal[uint64]
	queryText                                      *ui.Signal[string]
	anchor, listViewport, searchInputBounds        ui.Rect
	lastRowClick                                   qpRowClick
	pointerX, pointerY                             float32
	pointerKnown                                   bool
	onUpdate                                       func()
	onStartStack                                   func([]string)
	measureText                                    func(float32, ui.Span) (float32, float32)
	stableSatellite                                bool
	satelliteWidth, satelliteHeight                int
	satelliteAnchor                                mygo.Rectangle
	satelliteMeasuredOK                            bool
	satelliteMeasuredKey                           qpSatelliteSizeKey
	satelliteMeasuredW, satelliteMeasuredH         int
	syncSuggestions                                func(mygo.Rectangle, int)
	suggestionCache                                qpSuggestionCache
}

func (p *quickPanelState) update() {
	if p.panelMount != nil {
		p.postPanelUpdate()
	} else if p.viewRevision != nil {
		p.advanceRevision()
	}
	if p.onUpdate != nil {
		p.onUpdate()
	}
}

func (p *quickPanelState) advanceRevision() {
	p.viewRevision.Update(func(revision uint64) uint64 { return revision + 1 })
}

func (p *quickPanelState) hasActiveFilter() bool {
	return p.query != "" || p.kind != "" || len(p.chips) > 0 || p.favoriteOnly
}

func (p *quickPanelState) activePrefixWord() (searchWord, bool) {
	words := searchWords(p.query)
	if len(words) == 0 {
		return searchWord{}, false
	}
	if p.queryStart > 0 || p.queryEnd > 0 {
		for _, w := range words {
			if w.dimension != "" && w.start <= p.queryStart && w.end >= p.queryEnd {
				return w, true
			}
		}
	}
	for i := len(words) - 1; i >= 0; i-- {
		if words[i].dimension != "" && !words[i].committed {
			return words[i], true
		}
	}
	return searchWord{}, false
}

func (p *quickPanelState) literalQuery() string {
	if p.suggestOpen {
		if w, ok := p.activePrefixWord(); ok && (w.partial == "" || len(p.suggestions()) > 0) {
			r := []rune(p.query)
			return strings.TrimSpace(string(r[:w.start]) + string(r[w.end:]))
		}
	}
	return strings.TrimSpace(p.query)
}

func (p *quickPanelState) queryChanged() {
	p.listBrowsing = false
	p.suggestOpen = true
	if opts := p.suggestions(); len(opts) > 0 {
		p.suggestFocused = true
		p.suggestCursor = 0
	} else {
		p.suggestOpen = false
		p.suggestFocused = false
		p.suggestCursor = 0
	}
	p.hovered = -1
	p.keyboard = true
	p.menu = ""
	p.queryDue = p.panelNow().Add(300 * time.Millisecond)
	p.update()
}
func (p *quickPanelState) isBlurPending() bool {
	return !p.blurDue.IsZero() && p.panelNow().Before(p.blurDue)
}

func (p *quickPanelState) isPortalConsentPending() bool {
	return p.live != nil && p.live.system != nil && p.live.system.PendingPortalConsent()
}

func (p *quickPanelState) handleNativeBlur(now, ignoreBlurUntil time.Time) {
	if p.isPortalConsentPending() {
		p.blurObservedDuringConsent = true
		p.blurDue = time.Time{}
		p.refreshPanelDeadline()
		return
	}
	due := now.Add(100 * time.Millisecond)
	if due.Before(ignoreBlurUntil) {
		due = ignoreBlurUntil
	}
	p.blurDue = due
	p.refreshPanelDeadline()
}

func (p *quickPanelState) handleNativeFocus() {
	p.blurDue = time.Time{}
	p.blurObservedDuringConsent = false
	p.refreshPanelDeadline()
	p.postPanelUpdate()
}

func (p *quickPanelState) reconcilePostConsentBlur() {
	if !p.blurObservedDuringConsent || p.isPortalConsentPending() || !p.visible {
		return
	}
	if p.live != nil && p.live.system != nil && p.live.system.Busy {
		return
	}
	p.blurObservedDuringConsent = false
	if p.nativeFocused == nil || p.nativeFocused() {
		return
	}
	if p.live != nil && p.live.system != nil && p.live.system.FailureMessage() != "" {
		p.blurDue = time.Time{}
		p.telemetry.setOutcome("dismissed_blur")
		p.live.system.Dismiss(false)
		p.visible = false
		p.update()
		return
	}
	p.dismissBlur()
}

func (p *quickPanelState) dismissBlur() {
	if !p.visible {
		return
	}
	p.blurDue = time.Time{}
	p.blurObservedDuringConsent = false
	p.invalidateMerge()
	p.telemetry.setOutcome("dismissed_blur")
	if p.live != nil && p.live.system != nil {
		p.live.system.Dismiss(false)
	}
	p.visible = false
	p.update()
}

func (p *quickPanelState) panelNow() time.Time {
	if m := p.panelMount; m != nil {
		return m.context.Now()
	}
	if !p.now.IsZero() {
		return p.now
	}
	return time.Now()
}

func (p *quickPanelState) panelRevision() *ui.Signal[uint64] {
	if p.viewRevision == nil {
		p.viewRevision = ui.NewSignal(uint64(0))
	}
	return p.viewRevision
}

func (p *quickPanelState) bindPanel(win *mygo.Window) {
	m := &qpPanelMount{context: ui.Current(), window: win}
	p.panelMount = m
	p.panelRevision()
	if p.queryText == nil {
		p.queryText = ui.NewSignal(p.query)
	}
	if p.now.IsZero() {
		p.now = p.panelNow()
		p.previewDue = time.Time{}
		p.pendingPreview = ""
		p.schedulePreview()
	}

	p.live.d.live.bindWake(func() { p.tickPanel(m) })
	if win != nil {
		ui.OnCleanup(win.OnFocus(p.handleNativeFocus))
	}
	ui.OnCleanup(func() {
		if m.cancelTimer != nil {
			m.cancelTimer()
			m.cancelTimer = nil
		}
		m.posted = false
		if p.panelMount == m {
			p.panelMount = nil
			p.input = ui.Element{}
		}
	})
	p.postPanelUpdate()
}

// Post local changes so bindings read the complete state of the event,
// including changes made by callers after update returns.
func (p *quickPanelState) postPanelUpdate() {
	m := p.panelMount
	if m == nil || m.posted || m.applying {
		return
	}
	m.posted = true
	m.context.Post(func() {
		if m.posted {
			p.tickPanel(m)
		}
	})
}

func (p *quickPanelState) refreshPanelDeadline() {
	m := p.panelMount
	if m == nil {
		return
	}
	now := p.panelNow()
	var due time.Time
	for _, deadline := range [...]time.Time{p.blurDue, p.queryDue, p.previewDue} {
		if !deadline.IsZero() && (due.IsZero() || deadline.Before(due)) {
			due = deadline
		}
	}
	if showAt := p.mergeSince.Add(foregroundLoadingIndicatorDelay); p.mergeBusy && !p.mergeSince.IsZero() && now.Before(showAt) && (due.IsZero() || showAt.Before(due)) {
		due = showAt
	}
	if due.Equal(m.deadline) {
		return
	}
	if m.cancelTimer != nil {
		m.cancelTimer()
		m.cancelTimer = nil
	}
	m.deadline = due
	if !due.IsZero() {
		m.cancelTimer = m.context.After(max(0, due.Sub(now)), func() {
			m.deadline, m.cancelTimer = time.Time{}, nil
			p.tickPanel(m)
		})
	}
}

func (p *quickPanelState) tickPanel(m *qpPanelMount) {
	if p.panelMount != m {
		return
	}
	m.posted = false
	if p.live == nil {
		return
	}
	m.applying = true
	defer func() { m.applying = false }()
	p.now = p.panelNow()
	if !p.blurDue.IsZero() && !p.now.Before(p.blurDue) {
		p.blurDue = time.Time{}
		if p.nativeFocused != nil && !p.nativeFocused() {
			if p.isPortalConsentPending() {
				p.blurObservedDuringConsent = true
			} else {
				p.dismissBlur()
				if p.live == nil {
					return
				}
			}
		}
	}
	p.reconcilePostConsentBlur()
	if p.live == nil {
		return
	}

	// Poll before clearing a due query so only its new service request can
	// publish results after the editor's debounce.
	p.live.poll(p)

	if !p.queryDue.IsZero() && !p.now.Before(p.queryDue) {
		p.queryDue = time.Time{}
		p.applySearch()
		p.live.d.live.scheduleWake(p.live.d)
	}
	if !p.previewDue.IsZero() && !p.now.Before(p.previewDue) {
		prevPreview := p.previewID
		p.previewDue = time.Time{}
		p.previewID = p.pendingPreview
		p.expanded = p.previewID != ""
		previewChanged := p.previewID != prevPreview
		if previewChanged && p.menu == "" {
			if e := p.previewEntry(); e != nil {
				p.telemetry.onPreviewStart(e.id, e.kind)
			}
		}
		p.update()
		if previewChanged {
			p.live.poll(p)
		}
	}
	p.refreshPanelDeadline()
	p.queryText.Set(p.query)
	p.advanceRevision()
	p.recordPanelFrame(m.window)
}

func (p *quickPanelState) recordPanelFrame(win *mygo.Window) {
	if !p.visible || p.telemetry == nil {
		return
	}
	focused := false
	if win != nil {
		focused = win.IsFocused()
	} else if p.nativeFocused != nil {
		focused = p.nativeFocused()
	}
	p.telemetry.onFrame(focused, strings.TrimSpace(p.query) != "", p.favoriteOnly || p.kind != "" || len(p.chips) > 0)
}

func (p *quickPanelState) normalizeFilters() {
	order := map[string]int{"type": 0, "tag": 1, "source": 2, "time": 3, "extension": 4}
	slices.SortStableFunc(p.chips, func(a, b qpFilter) int { return order[a.dimension] - order[b.dimension] })
	count, at := 0, -1
	for i, f := range p.chips {
		if f.dimension == "type" {
			count++
			at = i
		}
	}
	if count == 1 && p.kind == "" {
		p.kind = p.chips[at].value
		p.chips = slices.Delete(p.chips, at, at+1)
	}
}
func (p *quickPanelState) applySearch() {
	p.rows = nil
	p.entries = nil
	// Reopening the same query can reuse an unchanged service revision.
	// Rebuild the cleared projection even when no new result serial arrives.
	p.live.seen = 0
	p.live.resetSelection = true
	p.previewID = ""
	p.pendingPreview = ""
	p.previewDue = time.Time{}
	p.selected = 0
	p.hovered = -1
	p.gridTop = 0
	p.revealSelection = true
	p.keyboard = true
	p.anchor = ui.Rect{}
	p.update()
	p.normalizeFilters()
	l := p.live.d.live
	l.invalidateSearch()
	// The canceled request may still hold the search slot. Keep the query
	// pending even when an edit leaves its normalized key unchanged.
	l.key = ""
	p.telemetry.onSearchStart("remote_query")
	l.loadHistory(p.live.d, false)
}
func (p *quickPanelState) activeIndex() int {
	at := p.selected
	if p.hovered >= 0 && !p.keyboard {
		at = p.hovered
	}
	if at < 0 || at >= len(p.rows) {
		return -1
	}
	return at
}
func (p *quickPanelState) active() *qpEntry {
	at := p.activeIndex()
	if at < 0 {
		return nil
	}
	return &p.rows[at]
}
func (p *quickPanelState) previewEntry() *qpEntry {
	if p.menu != "" {
		return p.active()
	}
	if p.previewID == "" {
		return nil
	}
	for i := range p.entries {
		if p.entries[i].id == p.previewID {
			return &p.entries[i]
		}
	}
	return nil
}
func (p *quickPanelState) schedulePreview() {
	e := p.active()
	if e == nil {
		p.previewID = ""
		p.previewDue = time.Time{}
		return
	}
	if p.menu != "" || (p.previewID == e.id && p.previewDue.IsZero()) {
		return
	}
	if p.pendingPreview == e.id && !p.previewDue.IsZero() {
		return
	}
	p.pendingPreview = e.id
	delay := 500 * time.Millisecond
	if p.expanded {
		delay = 120 * time.Millisecond
	}
	p.previewDue = p.panelNow().Add(delay)
}
func (p *quickPanelState) selectRow(at int) {
	if len(p.rows) == 0 {
		return
	}
	p.selected = max(0, min(at, len(p.rows)-1))
	p.revealSelection = true
	p.input.Focus()
	p.hovered = -1
	p.keyboard = true
	p.suggestFocused = false
	p.clampGridTopForSelection()
	p.schedulePreview()
	p.update()
}
func (p *quickPanelState) suggestions() []qpFilter {
	cache := &p.suggestionCache
	if !p.suggestOpen || p.query == "" {
		if cache.key.query != "" {
			*cache = qpSuggestionCache{version: cache.version}
		}
		return nil
	}
	key := qpSuggestionKey{
		query: p.query, kind: p.kind, language: p.live.d.currentLanguage(),
		start: p.queryStart, end: p.queryEnd, favoriteOnly: p.favoriteOnly, live: p.live,
	}

	key.sourcesRevision = p.live.d.live.suggestionSourcesRevision

	if key == cache.key && slices.Equal(p.chips, cache.chips) {
		return cache.options
	}
	cache.key = key
	cache.chips = append(cache.chips[:0], p.chips...)
	cache.options = p.buildSuggestions()
	cache.version++
	return cache.options
}

type qpCandidate struct {
	filter       qpFilter
	matchDim     string
	matchValue   string
	displayLabel string
	rawLabel     string
}

func (p *quickPanelState) buildSuggestions() []qpFilter {
	w, ok := p.activePrefixWord()
	if !ok {
		return nil
	}
	var pool []qpCandidate
	switch w.dimension {
	case "type":
		for _, item := range [][2]string{{"text", "文本"}, {"richtext", "富文本"}, {"image", "图片"}, {"file", "文件"}, {"folder", "文件夹"}} {
			pool = append(pool, qpCandidate{
				filter:       qpFilter{dimension: "type", value: item[1], label: "/" + item[1]},
				matchDim:     "type",
				matchValue:   item[0],
				displayLabel: p.tr(item[1]),
				rawLabel:     item[1],
			})
		}
	case "tag":
		pool = p.tagSuggestionCandidates()
	case "source":
		pool = p.sourceSuggestionCandidates()
	case "time":
		for _, item := range [][2]string{
			{"today", "今天"},
			{"yesterday", "昨天"},
			{"day_before_yesterday", "前天"},
			{"last_7d", "最近 7 天"},
			{"last_30d", "最近 30 天"},
			{"this_week", "本周"},
			{"last_week", "上周"},
			{"this_month", "本月"},
			{"last_month", "上月"},
		} {
			pool = append(pool, qpCandidate{
				filter:       qpFilter{dimension: "time", value: item[1], label: item[1], replace: true},
				matchDim:     "time",
				matchValue:   item[0],
				displayLabel: p.tr(item[1]),
				rawLabel:     item[1],
			})
		}
	case "extension":
		pool = p.extensionSuggestionCandidates()
	}

	type rankedFilter struct {
		f    qpFilter
		rank int
	}
	var ranked []rankedFilter
	for _, cand := range pool {
		f := cand.filter
		accepted := (f.dimension == "type" && p.kind == f.value) || (f.dimension == "favorite" && p.favoriteOnly)
		for _, old := range p.chips {
			if old.dimension == f.dimension && old.value == f.value {
				accepted = true
			}
		}
		if accepted {
			continue
		}
		rank, ok := matchSearchCandidate(cand.matchDim, cand.matchValue, cand.displayLabel, cand.rawLabel, w.partial)
		if !ok {
			continue
		}
		if w.dimension == "tag" && strings.TrimSpace(w.partial) == "" && f.dimension == "favorite" {
			rank = -1
		}
		f.matched = w.raw
		f.start = w.start
		f.end = w.end
		ranked = append(ranked, rankedFilter{f: f, rank: rank})
	}
	slices.SortStableFunc(ranked, func(a, b rankedFilter) int { return a.rank - b.rank })
	result := make([]qpFilter, len(ranked))
	for i, r := range ranked {
		result[i] = r.f
	}
	return result
}

func (p *quickPanelState) tagSuggestionCandidates() []qpCandidate {
	var pool []qpCandidate
	if !p.favoriteOnly {
		pool = append(pool, qpCandidate{
			filter:       qpFilter{dimension: "favorite", value: plugin.TagFavorite, label: "★ " + p.tr("已收藏")},
			matchDim:     "favorite",
			matchValue:   plugin.TagFavorite,
			displayLabel: p.tr("已收藏"),
			rawLabel:     "已收藏",
		})
	}

	seen := map[string]bool{}
	addTag := func(id string) {
		if id == "" || id == plugin.TagFavorite || seen[id] {
			return
		}
		seen[id] = true
		lbl := p.live.d.tagLabel(id)
		raw := lbl
		if t := p.live.d.tagByID(id); t != nil {
			raw = t.name
		}
		pool = append(pool, qpCandidate{
			filter:       qpFilter{dimension: "tag", value: id, label: "#" + lbl},
			matchDim:     "tag",
			matchValue:   id,
			displayLabel: lbl,
			rawLabel:     raw,
		})
	}
	for _, v := range p.live.d.live.catalogue["tag"] {
		addTag(v.Value)
	}
	for _, t := range p.live.d.tags {
		addTag(t.id)
	}
	return pool
}

func (p *quickPanelState) sourceSuggestionCandidates() []qpCandidate {
	var pool []qpCandidate

	seen := map[string]bool{}
	for _, v := range p.live.d.live.catalogue["source"] {
		if v.Value == "" || seen[v.Value] {
			continue
		}
		seen[v.Value] = true
		raw := v.Label
		if raw == "" {
			raw = p.live.d.sourceName(v.Value)
		}
		lbl := p.live.d.historyOriginLabel(v.Value, raw)
		pool = append(pool, qpCandidate{
			filter:       qpFilter{dimension: "source", value: v.Value, label: "@" + lbl},
			matchDim:     "source",
			matchValue:   v.Value,
			displayLabel: lbl,
			rawLabel:     raw,
		})
	}
	for _, dev := range p.live.d.devices {
		if dev.id == "" || seen[dev.id] {
			continue
		}
		seen[dev.id] = true
		lbl := p.live.d.sourceName(dev.id)
		pool = append(pool, qpCandidate{
			filter:       qpFilter{dimension: "source", value: dev.id, label: "@" + lbl},
			matchDim:     "source",
			matchValue:   dev.id,
			displayLabel: lbl,
			rawLabel:     lbl,
		})
	}
	return pool
}

func (p *quickPanelState) extensionSuggestionCandidates() []qpCandidate {
	var pool []qpCandidate

	for _, v := range p.live.d.live.catalogue["extension"] {
		if v.Value == "" {
			continue
		}
		pool = append(pool, qpCandidate{
			filter:       qpFilter{dimension: "extension", value: v.Value, label: "." + v.Value, replace: true},
			matchDim:     "extension",
			matchValue:   v.Value,
			displayLabel: "." + v.Value,
			rawLabel:     v.Value,
		})
	}
	return pool
}
func (p *quickPanelState) accept(f qpFilter) {
	if f.dimension == "favorite" {
		p.favoriteOnly = true
	} else {
		if f.replace {
			p.chips = slices.DeleteFunc(p.chips, func(old qpFilter) bool { return old.dimension == f.dimension })
			if f.dimension == "type" {
				p.kind = ""
			}
		}

		if f.dimension == "type" && p.kind == "" && !slices.ContainsFunc(p.chips, func(old qpFilter) bool { return old.dimension == "type" }) {
			p.kind = f.value
		} else {
			if f.dimension == "type" && p.kind != "" {
				p.chips = append(p.chips, qpFilter{dimension: "type", value: p.kind, label: "/" + p.kind})
				p.kind = ""
			}
			if f.dimension == "time" || f.dimension == "extension" {
				p.chips = slices.DeleteFunc(p.chips, func(old qpFilter) bool { return old.dimension == f.dimension })
			}
			p.chips = append(p.chips, f)
		}
	}
	runes := []rune(p.query)
	if f.end > f.start && f.end <= len(runes) {
		p.query = strings.TrimSpace(string(runes[:f.start]) + string(runes[f.end:]))
		p.queryStart = len([]rune(p.query))
		p.queryEnd = p.queryStart
	} else if at := strings.LastIndex(p.query, f.matched); at >= 0 {
		p.query = strings.TrimSpace(p.query[:at] + p.query[at+len(f.matched):])
		p.queryStart = len([]rune(p.query))
		p.queryEnd = p.queryStart
	}
	p.queryChanged()
	p.suggestOpen = false
	p.suggestFocused = false
}
func (p *quickPanelState) clear() {
	p.query = ""
	p.queryStart, p.queryEnd = 0, 0
	p.kind = ""
	p.favoriteOnly = false
	p.chips = nil
	p.menu = ""
	p.queryChanged()
	p.suggestOpen = false
	p.suggestFocused = false
}
func (p *quickPanelState) tab(reverse bool) {
	options := p.suggestions()
	if len(options) > 0 {
		if reverse {
			p.suggestFocused = true
			p.suggestCursor = (p.suggestCursor - 1 + len(options)) % len(options)
			p.update()
			return
		}
		at := 0
		if p.suggestFocused {
			at = min(p.suggestCursor, len(options)-1)
		}
		p.accept(options[at])
		return
	}
	types := []string{"", "文本", "富文本", "图片", "文件", "文件夹"}
	at := slices.Index(types, p.kind)
	step := 1
	if reverse {
		step = -1
	}
	p.chips = slices.DeleteFunc(p.chips, func(f qpFilter) bool { return f.dimension == "type" })
	p.kind = types[(at+step+len(types))%len(types)]
	p.queryChanged()
	p.suggestOpen = false
	p.suggestFocused = false
}
func (p *quickPanelState) restore(paste, plain, keep bool) {
	if p.live.d.live.busy {
		return
	}
	e := p.active()
	if e == nil || !p.queryDue.IsZero() {
		return
	}
	if plain && e.kind != "文本" && e.kind != "富文本" {
		return
	}
	if p.live.system == nil {
		return
	}
	_ = p.live.system.Start(e.id, plain, paste, keep)
	p.menu = ""
	p.update()
}
func (p *quickPanelState) actions() []qpAction {
	if p.inMultiSelect() {
		canMerge, _ := p.mergeEligibility()
		visualBusy := p.showMergeBusy()
		canPaste := canMerge && !visualBusy && (p.live.system != nil && p.live.system.CanPaste)
		stackModeLabel := "悬浮形态：切换到底部固定胶囊"
		if p.currentStackDisplayMode() == config.StackDisplayCue {
			stackModeLabel = "悬浮形态：切换到跟随光标"
		}
		return []qpAction{
			{"merge_paste", "合并并粘贴", "⏎", canPaste},
			{"merge_copy", "合并并复制", p.commandLabel() + "C", canMerge && !visualBusy},
			{"start_stack", "悬浮", "⇧⏎", !visualBusy},
			{"toggle_stack_mode", stackModeLabel, "", !visualBusy},
			{"reverse_multi", "反转已选顺序", "", len(p.multiIDs) >= 2 && !visualBusy},
			{"clear_multi", "清空已选条目", "Esc", len(p.multiIDs) > 0 && !visualBusy},
			{"exit_multi", "退出多选模式", "", !visualBusy},
		}
	}
	e := p.active()

	available := e != nil && !p.live.d.live.busy && (p.live.system == nil || !p.live.system.Busy)
	canPaste := available && p.live.system != nil && p.live.system.CanPaste
	favorite := "收藏"
	if e != nil && e.favorite {
		favorite = "取消收藏"
	}
	overrides := p.live.d.live.config.Config.Desktop.Shortcuts
	sortActionLabel := "排序：切换到入库时间"
	if p.sortByCreatedAt() {
		sortActionLabel = "排序：切换到最近使用"
	}
	rows := []qpAction{
		{"paste", "粘贴到原应用", "⏎", canPaste},
		{"plain", "纯文本粘贴", "⇧⏎", canPaste && (e.kind == "文本" || e.kind == "富文本")},
		{"keep", "粘贴并保持面板", p.commandLabel() + "⏎", canPaste},
		{"copy", "复制到剪贴板", p.commandLabel() + "C", available},
	}
	rows = append(rows, p.quickSmartPreviewActions(e)...)
	return append(rows,
		qpAction{"enter_multi", "进入多选模式", "Space", !p.live.d.live.busy},
		qpAction{"favorite", favorite, shortcutHint(overrides, desktopkeys.PanelFavorite), available},
		qpAction{"toggle_sort", sortActionLabel, "", true},
		qpAction{"delete", "删除", p.commandLabel() + "⇧⌫", available},
		qpAction{"main", "打开主窗口", p.commandLabel() + "⇧O", true},
		qpAction{"settings", "设置…", p.commandLabel() + ",", true},
	)
}
func (p *quickPanelState) openActions() {
	p.input.Focus()
	if (!p.inMultiSelect() && p.active() == nil) || !p.queryDue.IsZero() {
		return
	}
	if p.menu != "" {
		p.menu = ""
		p.schedulePreview()
		p.update()
		return
	}
	p.menu = "main"
	p.expanded = true
	p.previewDue = time.Time{}
	p.cursor = 0
	for i, row := range p.actions() {
		if row.enabled {
			p.cursor = i
			break
		}
	}
	p.update()
}
func (p *quickPanelState) runAction(id string) {
	switch id {
	case "enter_multi":
		p.enterMultiSelect()
		return
	case "merge_paste":
		p.menu = ""
		p.mergeAndApply(true, false)
		return
	case "merge_copy":
		p.menu = ""
		p.mergeAndApply(false, false)
		return
	case "start_stack":
		p.menu = ""
		p.startFloatingStack()
		return
	case "toggle_stack_mode":
		p.menu = ""
		p.toggleStackDisplayMode()
		return
	case "toggle_sort":
		p.menu = ""
		p.toggleHistorySort()
		return
	case "reverse_multi":
		p.menu = ""
		p.reverseMultiSelect()
		return
	case "clear_multi":
		p.menu = ""
		p.clearMultiSelection()
		return
	case "exit_multi":
		p.menu = ""
		p.exitMultiSelect()
		return
	}

	if p.runSmartPreviewAction(id) {
		return
	}

	p.liveAction(id)
}
func (p *quickPanelState) navigate(down bool) {
	if p.menu != "" {
		rows := p.actions()
		step := 1
		if !down {
			step = -1
		}
		for n := 0; n < len(rows); n++ {
			p.cursor = (p.cursor + step + len(rows)) % len(rows)
			if rows[p.cursor].enabled {
				break
			}
		}
		p.update()
		return
	}
	options := p.suggestions()
	if len(options) > 0 {
		p.suggestFocused = true
		// Upward flyout (bottom-up): index 0 sits at the bottom closest to the input,
		// so Up moves upward to higher indices and Down moves back toward index 0.
		// Downward fallback flyout (top-to-bottom): index 0 sits at the top closest to
		// the input, so Down moves downward to higher indices and Up moves back toward index 0.
		step := 1
		if p.suggestBelow != down {
			step = -1
		}
		p.suggestCursor = (p.suggestCursor + step + len(options)) % len(options)
		p.update()
		return
	}
	if len(p.rows) == 0 {
		relaxOpts := p.relaxations()
		if len(relaxOpts) > 0 {
			step := 1
			if !down {
				step = -1
			}
			p.relaxCursor = (p.relaxCursor + step + len(relaxOpts)) % len(relaxOpts)
			p.update()
		}
		return
	}
	step := p.verticalListStep(down, 1, 3)
	p.listBrowsing = true
	p.selectRow(p.selected + step)
}

// verticalListStep converts a visual Down/Up key direction into an index delta
// for the main list or image grid. In bottom-up layout, index 0 sits at the
// bottom closest to the search field, so Up advances to higher indices and Down
// moves back toward index 0.
func (p *quickPanelState) verticalListStep(down bool, listMag, gridMag int) int {
	step := listMag
	if p.kind == "图片" {
		step = gridMag
	}
	if down == p.bottomUp {
		step = -step
	}
	return step
}

func (p *quickPanelState) pageNavigate(down bool) {
	if p.menu != "" || len(p.suggestions()) > 0 || len(p.rows) == 0 {
		return
	}
	step := p.verticalListStep(down, 8, 9)
	p.listBrowsing = true
	p.selectRow(p.selected + step)
}

func (p *quickPanelState) togglePreviewNow() {
	if p.menu != "" {
		return
	}
	if p.previewID != "" {
		p.previewID = ""
		p.pendingPreview = ""
		p.previewDue = time.Time{}
		p.expanded = false
		p.update()
		return
	}
	if e := p.active(); e != nil {
		p.previewID = e.id
		p.pendingPreview = e.id
		p.previewDue = time.Time{}
		p.expanded = true
		p.telemetry.onPreviewStart(e.id, e.kind)
		p.update()
	}
}

func (p *quickPanelState) satelliteScrollState() *ui.ScrollState {
	if p.satelliteScroll == nil {
		p.satelliteScroll = ui.NewScrollState()
	}
	return p.satelliteScroll
}

func (p *quickPanelState) scrollPreview(delta float32) {
	if p.menu != "" || p.previewEntry() == nil {
		return
	}
	scroll := p.satelliteScrollState()
	next := max(float32(0), min(scroll.MaxY(), scroll.Y()+delta))
	scroll.ScrollTo(0, next, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	p.update()
}

func (p *quickPanelState) toggleImageActualSize() bool {
	e := p.previewEntry()
	if p.menu != "" || e == nil || !p.quickHasImagePreview(*e) {
		return false
	}
	if !p.quickImage(*e).showsOriginalSize() || e.previewError != "" {
		return true
	}
	p.actualSize = !p.actualSize
	p.imagePan = ui.Point{}
	p.imageDragging = false
	p.update()
	return true
}

func (p *quickPanelState) escape() {
	// Cancel an active portal consent operation (including post-Start teardown)
	// even when Escape only clears a filter or selection.
	if p.live != nil && p.live.system != nil {
		p.live.system.CancelPortalOperation()
	}
	switch {
	case p.menu != "":
		p.menu = ""
		p.schedulePreview()
	case len(p.suggestions()) > 0:
		p.suggestOpen = false
		p.suggestFocused = false
	case p.hasActiveFilter():
		p.clear()
	case len(p.multiIDs) > 0:
		p.clearMultiSelection()
	case p.multiMode:
		p.exitMultiSelect()
	default:
		p.blurDue = time.Time{}
		p.blurObservedDuringConsent = false
		p.invalidateMerge()
		if p.live.system != nil {
			p.live.system.Dismiss(true)
		}
		p.visible = false
	}
	p.update()
}

// Relax each dimension independently. Show only proposals with matches.
type qpRelaxation struct {
	dimension, label string
	count            int
}

func (p *quickPanelState) relaxations() []qpRelaxation {
	return p.liveRelaxations()
}
func (p *quickPanelState) relax(dim string) {
	if dim == "favorite" {
		p.favoriteOnly = false
	}
	if dim == "type" {
		p.kind = ""
	}
	p.chips = slices.DeleteFunc(p.chips, func(f qpFilter) bool { return f.dimension == dim })
	p.queryChanged()
	p.suggestOpen = false
	p.suggestFocused = false
}

func (p *quickPanelState) host(action string) {
	if p.live.system != nil {
		p.live.system.Dismiss(false)
	}
	if p.live.root != nil {
		p.live.root(action)
	}
	p.visible = false
	p.update()
}

func (p *quickPanelState) toggleFavoriteFilter() {
	p.favoriteOnly = !p.favoriteOnly
	p.menu = ""
	p.suggestOpen, p.suggestFocused = false, false
	p.queryDue = time.Time{}
	p.applySearch()
	p.update()
}

func (p *quickPanelState) setFavoriteFilter(enabled bool) {
	p.chips = slices.DeleteFunc(p.chips, func(f qpFilter) bool { return f.dimension == "tag" && f.value == plugin.TagFavorite })
	p.favoriteOnly = enabled
	if enabled {
		p.query, p.kind, p.menu = "", "", ""
		p.queryStart, p.queryEnd = 0, 0
		p.chips = nil
		p.queryDue = time.Time{}
		p.suggestOpen, p.suggestFocused = false, false
	}
}

func (p *quickPanelState) currentHistorySort() engineapi.HistorySearchSort {
	if p.live == nil || p.live.d == nil {
		return engineapi.HistorySearchSortRecentUse
	}
	return p.live.d.historySortMode()
}

func (p *quickPanelState) sortByCreatedAt() bool {
	return p.currentHistorySort() == engineapi.HistorySearchSortCreatedAt
}

func (p *quickPanelState) toggleHistorySort() {
	if p.live == nil || p.live.d == nil {
		return
	}
	next := engineapi.HistorySearchSortCreatedAt
	if p.sortByCreatedAt() {
		next = engineapi.HistorySearchSortRecentUse
	}
	p.live.d.setHistorySortMode(next)
	p.queryDue = time.Time{}
	p.applySearch()
	p.update()
}
