package desktopui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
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
	colorSwatch                        *style.Color
	smartBadge                         string
	previewError                       string
	tags                               []string
	favorite, lost, monospaceTitle     bool
}
type qpAction struct {
	id, label, shortcut string
	enabled             bool
	icon                desktopkit.IconName
	submenu             bool
	verbatim            bool
	separatorBefore     bool
	hasOnline           bool
	online              bool
}

type qpPanelMount struct {
	context     *ui.Context
	window      *mygo.Window
	deadline    time.Time
	cancelTimer func()
	posted      bool
	applying    bool
}

type quickPanelState struct {
	colors *boardui.ColorTheme

	live      *quickLive
	telemetry *qpTelemetry

	keepFocus bool   // The target app keeps keyboard focus.
	stopKeys  func() // Non-nil while the platform routes keys here.

	revealSelection      bool
	keySequence          shortcutSequence
	bindings             []shortcutCommand
	hints                map[string]string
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

	theme                string
	multiMode            bool
	listBrowsing         bool
	composing            bool
	suppressKeyText      bool
	suppressKeyQuery     string
	commandLabelOverride string
	multiIDs             []string
	multiEntries         map[string]qpEntry
	mergeSepID           string

	mergeBusy                                 bool
	mergeSince                                time.Time
	mergeGen                                  uint64
	mergeCancel                               context.CancelFunc
	mergeReqKey, mergeReqID, mergeCommittedID string
	mergeReqUnconfirmed                       bool
	sendBusy                                  bool
	sendSince                                 time.Time
	sendGen                                   uint64
	sendCancel                                context.CancelFunc
	entries, rows                             []qpEntry
	selected, hovered, gridTop                int
	visible, keyboard, suggestFocused         bool
	bottomUp                                  bool
	suggestBelow                              bool
	menu, menuReturn                          string
	cursor                                    int
	previewID, pendingPreview, lastPreviewID  string
	expanded                                  bool
	satelliteScroll                           *ui.ScrollState
	queryDue, previewDue                      time.Time
	now                                       time.Time
	input                                     ui.Element
	panelMount                                *qpPanelMount
	viewRevision                              *ui.Signal[uint64]
	queryText                                 *ui.Signal[string]
	anchor, listViewport, searchInputBounds   ui.Rect
	pointerX, pointerY                        float32
	pointerKnown                              bool
	onUpdate                                  func()
	onStartStack                              func([]string)
	onSendQueued                              func(cuehelper.SendNotice)
	measureText                               func(float32, ui.Span) (float32, float32)
	stableSatellite                           bool
	satelliteWidth, satelliteHeight           int
	previewLayoutHeight                       *ui.Signal[float32]
	satelliteAnchor                           mygo.Rectangle
	satelliteMeasuredOK                       bool
	satelliteMeasuredKey                      qpSatelliteSizeKey
	satelliteMeasuredW, satelliteMeasuredH    int
	syncSuggestions                           func(mygo.Rectangle, int)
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

func (p *quickPanelState) search() *historySearchState { return &p.live.d.search }

func (p *quickPanelState) showsImageGrid() bool {
	types := p.search().types
	return len(types) == 1 && types[0] == "image"
}

func (p *quickPanelState) hasActiveFilter() bool {
	s := p.search()
	return s.buffer != "" || p.live.d.activeFilterCount() != 0
}

func (p *quickPanelState) closeMenu() {
	p.menu = ""
	p.menuReturn = ""
}

func (p *quickPanelState) remoteDevices() []device {
	if p.live == nil || p.live.d == nil {
		return nil
	}
	var out []device
	for _, peer := range p.live.d.devices {
		if peer.id == "" || peer.id == "local" {
			continue
		}
		out = append(out, peer)
	}
	return out
}

func (p *quickPanelState) showSendBusy() bool {
	if p.sendBusy && !p.sendSince.IsZero() && !p.panelNow().Before(p.sendSince.Add(foregroundLoadingIndicatorDelay)) {
		return true
	}
	return p.live.d.live.showBusy()
}

func (p *quickPanelState) invalidateSend() {
	p.sendGen++
	if p.sendCancel != nil {
		p.sendCancel()
		p.sendCancel = nil
	}
	p.sendBusy = false
	p.sendSince = time.Time{}
}

func (p *quickPanelState) canSendActive() bool {
	if p.inMultiSelect() || !p.queryDue.IsZero() {
		return false
	}
	e := p.active()
	if e == nil || e.lost {
		return false
	}
	if p.live.d.live.busy || (p.live.system != nil && p.live.system.Busy) || p.showSendBusy() {
		return false
	}
	return len(p.remoteDevices()) > 0
}

func (p *quickPanelState) menuTitle() string {
	if p.menu == "send" {
		return p.tr("发送到")
	}
	return p.tr("操作")
}

func (p *quickPanelState) queryChanged() {
	p.listBrowsing = false
	p.suggestFocused = p.search().open
	p.hovered = -1
	p.keyboard = true
	p.closeMenu()
	p.invalidateSend()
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
	p.closeMenu()
	p.invalidateMerge()
	p.invalidateSend()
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
		p.queryText = ui.NewSignal(p.search().buffer)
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
	if showAt := p.sendSince.Add(foregroundLoadingIndicatorDelay); p.sendBusy && !p.sendSince.IsZero() && now.Before(showAt) && (due.IsZero() || showAt.Before(due)) {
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
	s := p.search()
	p.queryText.Set(s.buffer)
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
	p.telemetry.onFrame(focused, strings.TrimSpace(p.search().buffer) != "", p.live.d.activeFilterCount() > 0)
}

// A single type has its own compact control. Multiple types are displayed
// as individually removable chips, ahead of tags and sources.
func (p *quickPanelState) filterChips() []searchCandidate {
	s := p.search()
	var chips []searchCandidate
	add := func(dim, value string) {
		if value != "" {
			chips = append(chips, searchCandidate{dimension: dim, value: value})
		}
	}
	if len(s.types) > 1 {
		for _, value := range s.types {
			add("type", value)
		}
	}
	for _, value := range s.tags {
		add("tag", value)
	}
	for _, value := range s.sources {
		add("source", value)
	}
	add("time", s.timeRange)
	add("extension", s.extension)
	return chips
}

func (p *quickPanelState) removeFilter(f searchCandidate) {
	value := f.value
	if f.dimension == "time" || f.dimension == "extension" {
		value = ""
	}
	p.live.d.setSearchCondition(f.dimension, value)
	p.search().open = false
	p.queryChanged()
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
	var delay time.Duration
	switch {
	case !p.expanded:
		delay = 500 * time.Millisecond
	case p.previewLayoutHeight == nil:
		delay = 120 * time.Millisecond
	case p.keyboard:
		delay = 16 * time.Millisecond
	default:
		// Filter brief pointer crossings before loading another preview.
		delay = 50 * time.Millisecond
	}
	p.previewDue = p.panelNow().Add(delay)
}
func (p *quickPanelState) selectRow(at int) {
	if len(p.rows) == 0 {
		return
	}
	p.invalidateSend()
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
func (p *quickPanelState) suggestions() []searchCandidate {
	s := p.search()
	if !s.open {
		return nil
	}
	return s.options
}

func (p *quickPanelState) accept(f searchCandidate) {
	s := p.search()
	if at := slices.Index(s.options, f); at >= 0 {
		s.apply(p.live.d, at)
		p.queryChanged()
	}
}

func (p *quickPanelState) clear() {
	p.search().clear(p.live.d)
	p.closeMenu()
	p.queryChanged()
}

func (p *quickPanelState) tab(reverse bool) {
	options := p.suggestions()
	if len(options) > 0 {
		if reverse {
			p.suggestFocused = true
			p.search().highlight = (p.search().highlight - 1 + len(options)) % len(options)
			p.update()
			return
		}
		at := 0
		if p.suggestFocused {
			at = min(p.search().highlight, len(options)-1)
		}
		p.accept(options[at])
		return
	}
	s := p.search()
	next := 0
	if len(s.types) == 1 {
		next = 1 + slices.IndexFunc(searchTypes, func(kind [2]string) bool { return kind[0] == s.types[0] })
	}
	step := 1
	if reverse {
		step = -1
	}
	next = (next + step + len(searchTypes) + 1) % (len(searchTypes) + 1)
	s.types = nil
	if next != 0 {
		s.types = []string{searchTypes[next-1][0]}
	}
	s.open = false
	p.queryChanged()
}

func (p *quickPanelState) copyOnly() bool {
	return p.live != nil && p.live.d != nil && p.live.d.live != nil && p.live.d.live.config.Config.Desktop.QuickPanelCopyOnly
}
func (p *quickPanelState) canPaste() bool {
	return p.live.system != nil && p.live.system.CanPaste && !p.copyOnly()
}
func (p *quickPanelState) restore(paste, plain, keep bool) {
	p.restoreSelection(restoreOptions{paste: paste, plain: plain, keep: keep})
}

type restoreOptions struct {
	paste, plain, keep, reopen bool
}

func (p *quickPanelState) restoreSelection(action restoreOptions) {
	if p.live.d.live.busy {
		return
	}
	e := p.active()
	if e == nil || !p.queryDue.IsZero() {
		return
	}
	if action.plain && e.kind != "文本" && e.kind != "富文本" {
		return
	}
	if p.live.system == nil {
		return
	}
	if action.reopen && !p.copyOnly() {
		_ = p.live.system.StartPasteReopen(e.id)
	} else {
		_ = p.live.system.Start(e.id, action.plain, action.paste && !p.copyOnly(), action.keep)
	}
	p.closeMenu()
	p.update()
}
func (p *quickPanelState) actions() []qpAction {
	if p.menu == "send" {
		peers := p.remoteDevices()
		canSend := p.canSendActive()
		rows := make([]qpAction, 0, len(peers)+1)
		rows = append(rows, qpAction{
			id:      "send:all",
			label:   "所有设备",
			enabled: canSend,
			icon:    desktopkit.IconDevices,
		})
		for i, peer := range peers {
			rows = append(rows, qpAction{
				id:              "send:" + peer.id,
				label:           peer.name,
				enabled:         canSend,
				icon:            peer.icon,
				verbatim:        true,
				separatorBefore: i == 0,
				hasOnline:       true,
				online:          peer.online,
			})
		}
		return rows
	}
	if p.inMultiSelect() {
		canMerge, _ := p.mergeEligibility()
		visualBusy := p.showMergeBusy()
		canPaste := canMerge && !visualBusy && p.canPaste()
		stackModeLabel := "悬浮形态：切换到底部固定胶囊"
		if p.currentStackDisplayMode() == config.StackDisplayCue {
			stackModeLabel = "悬浮形态：切换到跟随光标"
		}
		return []qpAction{
			{id: "merge_paste", label: "合并并粘贴", shortcut: p.hint(desktopkeys.PanelPaste), enabled: canPaste},
			{id: "merge_copy", label: "合并并复制", shortcut: p.hint(desktopkeys.PanelCopy), enabled: canMerge && !visualBusy},
			{id: "start_stack", label: "悬浮", shortcut: p.hint(desktopkeys.PanelPlain), enabled: !visualBusy},
			{id: "toggle_stack_mode", label: stackModeLabel, enabled: !visualBusy},
			{id: "reverse_multi", label: "反转已选顺序", enabled: len(p.multiIDs) >= 2 && !visualBusy},
			{id: "clear_multi", label: "清空已选条目", shortcut: p.hint(desktopkeys.PanelEscape), enabled: len(p.multiIDs) > 0 && !visualBusy},
			{id: "exit_multi", label: "退出多选模式", enabled: !visualBusy},
		}
	}
	e := p.active()

	available := e != nil && !p.live.d.live.busy && (p.live.system == nil || !p.live.system.Busy)
	canPaste := available && p.canPaste()
	canSend := available && !e.lost && !p.showSendBusy() && len(p.remoteDevices()) > 0
	favorite := "收藏"
	if e != nil && e.favorite {
		favorite = "取消收藏"
	}
	sortActionLabel := "排序：切换到最近记录"
	if p.sortByCreatedAt() {
		sortActionLabel = "排序：切换到最近使用"
	}
	rows := []qpAction{
		{id: "paste", label: "粘贴到原应用", shortcut: p.hint(desktopkeys.PanelPaste), enabled: canPaste},
		{id: "plain", label: "纯文本粘贴", shortcut: p.hint(desktopkeys.PanelPlain), enabled: canPaste && (e.kind == "文本" || e.kind == "富文本")},
		{id: "keep", label: "粘贴并保持面板", shortcut: p.hint(desktopkeys.PanelKeep), enabled: canPaste},
		{id: "copy", label: "复制到剪贴板", shortcut: p.hint(desktopkeys.PanelCopy), enabled: available},
		{id: "send", label: "发送到…", shortcut: p.hint(desktopkeys.PanelSend), enabled: canSend, submenu: true},
	}
	rows = append(rows, p.quickSmartPreviewActions(e)...)
	return append(rows,
		qpAction{id: "enter_multi", label: "进入多选模式", shortcut: p.hint(desktopkeys.PanelSelect), enabled: !p.live.d.live.busy},
		qpAction{id: "favorite", label: favorite, shortcut: p.hint(desktopkeys.PanelFavorite), enabled: available},
		qpAction{id: "toggle_sort", label: sortActionLabel, enabled: true},
		qpAction{id: "delete", label: "删除", shortcut: p.hint(desktopkeys.PanelDelete), enabled: available},
		qpAction{id: "main", label: "打开主窗口", shortcut: p.hint(desktopkeys.PanelMain), enabled: true},
		qpAction{id: "settings", label: "设置…", shortcut: p.hint(desktopkeys.PanelSettings), enabled: true},
	)
}
func (p *quickPanelState) openActions() {
	p.input.Focus()
	if (!p.inMultiSelect() && p.active() == nil) || !p.queryDue.IsZero() {
		return
	}
	if p.menu != "" {
		p.closeMenu()
		p.schedulePreview()
		p.update()
		return
	}
	p.menu = "main"
	p.menuReturn = ""
	p.expanded = true
	p.previewDue = time.Time{}
	p.satelliteScrollState().ScrollTo(0, 0)
	p.cursor = 0
	for i, row := range p.actions() {
		if row.enabled {
			p.cursor = i
			break
		}
	}
	p.update()
}

func (p *quickPanelState) openSendMenu(fromMain bool) {
	p.input.Focus()
	if !p.canSendActive() {
		return
	}
	if p.menu == "send" && !fromMain {
		p.closeMenu()
		p.schedulePreview()
		p.update()
		return
	}
	if fromMain {
		p.menuReturn = "main"
	} else {
		p.menuReturn = ""
	}
	p.menu = "send"
	p.expanded = true
	p.previewDue = time.Time{}
	p.satelliteScrollState().ScrollTo(0, 0)
	p.cursor = 0
	for i, row := range p.actions() {
		if row.enabled {
			p.cursor = i
			break
		}
	}
	p.update()
}

func (p *quickPanelState) leaveSendMenu() {
	if p.menu != "send" {
		return
	}
	if p.menuReturn == "main" {
		p.menu = "main"
		p.menuReturn = ""
		p.satelliteScrollState().ScrollTo(0, 0)
		rows := p.actions()
		p.cursor = 0
		for i, row := range rows {
			if row.id == "send" && row.enabled {
				p.cursor = i
				break
			}
		}
		if len(rows) > 0 && !rows[p.cursor].enabled {
			for i, row := range rows {
				if row.enabled {
					p.cursor = i
					break
				}
			}
		}
	} else {
		p.closeMenu()
		p.schedulePreview()
	}
	p.update()
}

func (p *quickPanelState) runAction(id string) {
	switch id {
	case "send":
		p.openSendMenu(true)
		return
	case "enter_multi":
		p.enterMultiSelect()
		return
	case "merge_paste":
		p.closeMenu()
		p.mergeAndApply(true, false)
		return
	case "merge_copy":
		p.closeMenu()
		p.mergeAndApply(false, false)
		return
	case "start_stack":
		p.closeMenu()
		p.startFloatingStack()
		return
	case "toggle_stack_mode":
		p.closeMenu()
		p.toggleStackDisplayMode()
		return
	case "toggle_sort":
		p.closeMenu()
		p.toggleHistorySort()
		return
	case "reverse_multi":
		p.closeMenu()
		p.reverseMultiSelect()
		return
	case "clear_multi":
		p.closeMenu()
		p.clearMultiSelection()
		return
	case "exit_multi":
		p.closeMenu()
		p.exitMultiSelect()
		return
	}

	if target, ok := strings.CutPrefix(id, "send:"); ok {
		p.liveSendTo(target)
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
		if len(rows) == 0 {
			return
		}
		if p.cursor < 0 || p.cursor >= len(rows) {
			p.cursor = 0
		}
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
		p.search().highlight = (p.search().highlight + step + len(options)) % len(options)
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
	if p.showsImageGrid() {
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
	case p.menu == "send" && p.menuReturn == "main":
		p.leaveSendMenu()
		return
	case p.menu != "":
		p.closeMenu()
		p.schedulePreview()
	case len(p.suggestions()) > 0:
		p.search().dismissed = true
		p.search().open = false
		p.search().refresh(p.live.d)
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
		p.invalidateSend()
		if p.live.system != nil {
			p.live.system.Dismiss(true)
		}
		p.visible = false
	}
	p.update()
}

func (p *quickPanelState) relaxations() []historyRelaxation {
	if !p.queryDue.IsZero() || len(p.rows) > 0 {
		return nil
	}
	return p.live.d.activeRelaxations()
}

func (p *quickPanelState) relax(dim string) {
	p.live.d.relaxSearch(dim)
	p.queryChanged()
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
	p.live.d.setSearchCondition("favorite", plugin.TagFavorite)
	p.closeMenu()
	p.search().open, p.suggestFocused = false, false
	p.queryDue = time.Time{}
	p.applySearch()
	p.update()
}

func (p *quickPanelState) setFavoriteFilter(enabled bool) {
	if enabled {
		p.search().clear(p.live.d)
		p.closeMenu()
		p.queryDue = time.Time{}
		p.suggestFocused = false
	}
	p.search().favorite = enabled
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
