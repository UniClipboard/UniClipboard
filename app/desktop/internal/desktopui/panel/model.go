package panel

import (
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"
	devmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/devices"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/preferences"
	"github.com/uniclipboard/unic/plugin"
)

type qpEntry struct {
	highlights                     []engineapi.HistorySearchRange
	id, title, text, source, age   string
	kind                           panelmodel.Kind
	sourceAppName                  string
	sourceAppIcon                  ui.ImageSource
	linkFavicon                    ui.ImageSource
	colorSwatch                    *style.Color
	smartBadge                     string
	previewError                   string
	tags                           []string
	favorite, lost, monospaceTitle bool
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

// View owns the keyboard cursor, pointer, delayed preview and satellites
// for one opening. Its browser and queue never belong to a main window.
type View struct {
	colors *boardui.ColorTheme

	live      *quickLive
	telemetry *qpTelemetry

	keepFocus bool   // The target app keeps keyboard focus.
	stopKeys  func() // Non-nil while the platform routes keys here.

	revealSelection      bool
	layout               *panelLayout
	keySequence          shortcutkey.Sequence
	bindings             []shortcutkey.Command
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

	theme                                    string
	multiMode                                bool
	listBrowsing                             bool
	composing                                bool
	suppressKeyText                          bool
	suppressKeyQuery                         string
	commandLabelOverride                     string
	queue                                    panelmodel.Queue
	multiEntries                             map[string]qpEntry
	sendSince                                time.Time
	entries, rows                            []qpEntry
	selected, hovered, gridTop               int
	visible, keyboard, suggestFocused        bool
	bottomUp                                 bool
	suggestBelow                             bool
	menu, menuReturn                         string
	cursor                                   int
	previewID, pendingPreview, lastPreviewID string
	expanded                                 bool
	satelliteScroll                          *ui.ScrollState
	queryDue, previewDue                     time.Time
	now                                      time.Time
	input                                    ui.Element
	panelMount                               *qpPanelMount
	panelSignal                              *ui.Signal[uint64]
	queryText                                *ui.Signal[string]
	anchor, listViewport, searchInputBounds  ui.Rect
	pointerX, pointerY                       float32
	pointerKnown                             bool
	onUpdate                                 func()
	onStartStack                             func([]string)
	OnSendQueued                             func(cuemodel.SendNotice)
	measureText                              func(float32, ui.Span) (float32, float32)
	stableSatellite                          bool
	satelliteWidth, satelliteHeight          int
	satelliteAnchor                          mygo.Rectangle
	satelliteMeasuredOK                      bool
	satelliteMeasuredKey                     qpSatelliteSizeKey
	previewLayoutHeight                      *ui.Signal[float32]
	satelliteMeasuredW, satelliteMeasuredH   int
	syncSuggestions                          func(mygo.Rectangle, int)
}

func (p *View) update() {
	if p.panelMount != nil {
		p.postPanelUpdate()
	} else if p.panelSignal != nil {
		p.advanceRevision()
	}
	p.syncNativeWindow()
}

func (p *View) syncNativeWindow() {
	if p.onUpdate != nil {
		p.onUpdate()
	}
}

func (p *View) advanceRevision() {
	p.panelSignal.Update(func(revision uint64) uint64 { return revision + 1 })
}

func (p *View) search() *browse.Editor { return &p.live.binding.Browse.Search }

func (p *View) showsImageGrid() bool {
	types := p.search().Types
	return len(types) == 1 && types[0] == "image"
}

func (p *View) hasActiveFilter() bool {
	s := p.search()
	return s.Buffer != "" || p.live.binding.Browse.ActiveFilterCount() != 0
}

func (p *View) closeMenu() {
	p.menu = ""
	p.menuReturn = ""
}

// Visible reports content visibility, including while a hidden handoff finishes.
func (p *View) Visible() bool { return p.visible }

func (p *View) sending() bool {
	return p.live != nil && p.live.binding != nil && p.live.binding.Delivery.Sending()
}

func (p *View) ShowSendBusy() bool {
	if p.sending() && !p.sendSince.IsZero() && !p.panelNow().Before(p.sendSince.Add(desktopkit.LazyLoadDelay)) {
		return true
	}
	return p.live.binding.ShowBusy()
}

func (p *View) invalidateSend() {
	if p.sending() {
		p.live.binding.Delivery.DetachPanel()
	}
	p.sendSince = time.Time{}
}

func (p *View) CanSendActive() bool {
	if p.inMultiSelect() || !p.queryDue.IsZero() {
		return false
	}
	e := p.active()
	if e == nil || e.lost {
		return false
	}
	if p.live.binding.Busy || (p.live.system != nil && p.live.system.IsBusy()) || p.ShowSendBusy() {
		return false
	}
	return len(p.live.binding.Devices.Peers()) > 0
}

func (p *View) menuTitle() string {
	if p.menu == "send" {
		return p.tr("发送到")
	}
	return p.tr("操作")
}

func (p *View) queryChanged() {
	p.listBrowsing = false
	p.suggestFocused = p.search().Open
	p.hovered = -1
	p.keyboard = true
	p.closeMenu()
	p.invalidateSend()
	p.queryDue = p.panelNow().Add(300 * time.Millisecond)
	p.update()
}
func (p *View) isBlurPending() bool {
	return !p.blurDue.IsZero() && p.panelNow().Before(p.blurDue)
}

func (p *View) isPortalConsentPending() bool {
	return p.live != nil && p.live.system != nil && p.live.system.PendingPortalConsent()
}

func (p *View) handleNativeBlur(now, ignoreBlurUntil time.Time) {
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

func (p *View) handleNativeFocus() {
	p.blurDue = time.Time{}
	p.blurObservedDuringConsent = false
	p.refreshPanelDeadline()
	p.postPanelUpdate()
}

func (p *View) reconcilePostConsentBlur() {
	if !p.blurObservedDuringConsent || p.isPortalConsentPending() || !p.visible {
		return
	}
	if p.live != nil && p.live.system != nil && p.live.system.IsBusy() {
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

func (p *View) dismissBlur() {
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

func (p *View) panelNow() time.Time {
	if m := p.panelMount; m != nil {
		return m.context.Now()
	}
	if !p.now.IsZero() {
		return p.now
	}
	return time.Now()
}

func (p *View) panelRevision() *ui.Signal[uint64] {
	if p.panelSignal == nil {
		p.panelSignal = ui.NewSignal(uint64(0))
	}
	return p.panelSignal
}

func (p *View) bindPanel(win *mygo.Window) {
	m := &qpPanelMount{context: ui.Current(), window: win}
	p.panelMount = m
	p.panelRevision()
	if p.queryText == nil {
		p.queryText = ui.NewSignal(p.search().Buffer)
	}
	if p.now.IsZero() {
		p.now = p.panelNow()
		p.previewDue = time.Time{}
		p.pendingPreview = ""
		p.schedulePreview()
	}

	p.live.binding.Owner.Bind(func() { p.tickPanel(m) })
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
func (p *View) postPanelUpdate() {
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

func (p *View) refreshPanelDeadline() {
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
	if showAt := p.queue.Started().Add(desktopkit.LazyLoadDelay); p.queue.Busy() && !p.queue.Started().IsZero() && now.Before(showAt) && (due.IsZero() || showAt.Before(due)) {
		due = showAt
	}
	if showAt := p.sendSince.Add(desktopkit.LazyLoadDelay); p.sending() && !p.sendSince.IsZero() && now.Before(showAt) && (due.IsZero() || showAt.Before(due)) {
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

func (p *View) tickPanel(m *qpPanelMount) {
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
	p.Poll()

	if !p.queryDue.IsZero() && !p.now.Before(p.queryDue) {
		p.ApplySearch()
		p.live.binding.Schedule()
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
			p.Poll()
		}
	}
	p.refreshPanelDeadline()
	s := p.search()
	p.queryText.Set(s.Buffer)
	p.advanceRevision()
	p.recordPanelFrame(m.window)
}

func (p *View) recordPanelFrame(win *mygo.Window) {
	if !p.visible || p.telemetry == nil {
		return
	}
	focused := false
	if win != nil {
		focused = win.IsFocused()
	} else if p.nativeFocused != nil {
		focused = p.nativeFocused()
	}
	p.telemetry.onFrame(focused, strings.TrimSpace(p.search().Buffer) != "", p.live.binding.Browse.ActiveFilterCount() > 0)
}

// A single type has its own compact control. Multiple types are displayed
// as individually removable chips, ahead of tags and sources.
func (p *View) filterChips() []browse.Candidate {
	s := p.search()
	var chips []browse.Candidate
	add := func(dim, value string) {
		if value != "" {
			chips = append(chips, browse.Candidate{Dimension: dim, Value: value})
		}
	}
	if len(s.Types) > 1 {
		for _, value := range s.Types {
			add("type", value)
		}
	}
	for _, value := range s.Tags {
		add("tag", value)
	}
	for _, value := range s.Sources {
		add("source", value)
	}
	add("time", s.TimeRange)
	add("extension", s.Extension)
	return chips
}

func (p *View) removeFilter(f browse.Candidate) {
	value := f.Value
	if f.Dimension == "time" || f.Dimension == "extension" {
		value = ""
	}
	p.live.binding.Browse.EditFilter(f.Dimension, value)
	p.search().Open = false
	p.queryChanged()
}

// ApplySearch commits the current editor state, consuming its debounce.
func (p *View) ApplySearch() {
	p.queryDue = time.Time{}
	p.invalidateSend()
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
	l := p.live.binding
	l.Browse.Invalidate()
	l.Browse.History.Select("")
	p.telemetry.onSearchStart("remote_query")
	// A completion posted during debounce could not release its read slot
	// while polling was paused. Drain it after invalidating the old edit.
	p.live.advance(p)
}

// ActiveIndex is the row addressed by the next panel action.
func (p *View) ActiveIndex() int {
	at := p.selected
	if p.hovered >= 0 && !p.keyboard {
		at = p.hovered
	}
	if at < 0 || at >= len(p.rows) {
		return -1
	}
	return at
}
func (p *View) active() *qpEntry {
	at := p.ActiveIndex()
	if at < 0 {
		return nil
	}
	return &p.rows[at]
}

// Preview reports the displayed row, the row awaiting its delay and the
// next preview deadline. The keyboard cursor can refer to a different row.
func (p *View) Preview() (visible, pending string, deadline time.Time) {
	return p.previewID, p.pendingPreview, p.previewDue
}

func (p *View) previewEntry() *qpEntry {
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
func (p *View) schedulePreview() {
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
func (p *View) SelectRow(at int) {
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
func (p *View) Suggestions() []browse.Candidate {
	s := p.search()
	if !s.Open {
		return nil
	}
	return s.Options
}

func (p *View) accept(f browse.Candidate) {
	s := p.search()
	if at := slices.Index(s.Options, f); at >= 0 {
		s.Apply(p.live.binding.Browse, at)
		p.queryChanged()
	}
}

func (p *View) clear() {
	p.search().Clear(p.live.binding.Browse)
	p.closeMenu()
	p.queryChanged()
}

func (p *View) tab(reverse bool) {
	options := p.Suggestions()
	if len(options) > 0 {
		if reverse {
			p.suggestFocused = true
			p.search().Highlight = (p.search().Highlight - 1 + len(options)) % len(options)
			p.update()
			return
		}
		at := 0
		if p.suggestFocused {
			at = min(p.search().Highlight, len(options)-1)
		}
		p.accept(options[at])
		return
	}
	s := p.search()
	next := 0
	if len(s.Types) == 1 {
		next = 1 + slices.IndexFunc(browse.Types, func(kind [2]string) bool { return kind[0] == s.Types[0] })
	}
	step := 1
	if reverse {
		step = -1
	}
	next = (next + step + len(browse.Types) + 1) % (len(browse.Types) + 1)
	s.Types = nil
	if next != 0 {
		s.Types = []string{browse.Types[next-1][0]}
	}
	s.Open = false
	p.queryChanged()
}

func (p *View) copyOnly() bool {
	return p.live != nil && p.live.binding != nil && p.live.binding.Settings.View().Config.Desktop.QuickPanelCopyOnly
}
func (p *View) canPaste() bool {
	return p.live.system != nil && p.live.system.PasteAvailable() && !p.copyOnly()
}
func (p *View) restore(paste, plain, keep bool) {
	p.restoreSelection(restoreOptions{paste: paste, plain: plain, keep: keep})
}

type restoreOptions struct {
	paste, plain, keep, reopen bool
}

func (p *View) restoreSelection(action restoreOptions) {
	if p.live.binding.Busy {
		return
	}
	e := p.active()
	if e == nil || !p.queryDue.IsZero() {
		return
	}
	if action.plain && e.kind != panelmodel.Text && e.kind != panelmodel.RichText {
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
func (p *View) actions() []qpAction {
	if p.menu == "send" {
		peers := p.live.binding.Devices.Peers()
		canSend := p.CanSendActive()
		rows := make([]qpAction, 0, len(peers)+1)
		rows = append(rows, qpAction{
			id:      "send:all",
			label:   "所有设备",
			enabled: canSend,
			icon:    desktopkit.IconDevices,
		})
		for i, peer := range peers {
			rows = append(rows, qpAction{
				id:              "send:" + peer.ID,
				label:           peer.Name,
				enabled:         canSend,
				icon:            browse.DeviceKindIcon(peer.DeviceInfo),
				verbatim:        true,
				separatorBefore: i == 0,
				hasOnline:       true,
				online:          devmodel.PeerConnection(peer, &p.live.binding.Settings.View().Config.Sync).Connected > 0,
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
			{id: "reverse_multi", label: "反转已选顺序", enabled: len(p.queue.IDs()) >= 2 && !visualBusy},
			{id: "clear_multi", label: "清空已选条目", shortcut: p.hint(desktopkeys.PanelEscape), enabled: len(p.queue.IDs()) > 0 && !visualBusy},
			{id: "exit_multi", label: "退出多选模式", enabled: !visualBusy},
		}
	}
	e := p.active()

	available := e != nil && !p.live.binding.Busy && (p.live.system == nil || !p.live.system.IsBusy())
	canPaste := available && p.canPaste()
	canSend := available && !e.lost && !p.ShowSendBusy() && len(p.live.binding.Devices.Peers()) > 0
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
		{id: "plain", label: "纯文本粘贴", shortcut: p.hint(desktopkeys.PanelPlain), enabled: canPaste && (e.kind == panelmodel.Text || e.kind == panelmodel.RichText)},
		{id: "keep", label: "粘贴并保持面板", shortcut: p.hint(desktopkeys.PanelKeep), enabled: canPaste},
		{id: "copy", label: "复制到剪贴板", shortcut: p.hint(desktopkeys.PanelCopy), enabled: available},
		{id: "send", label: "发送到…", shortcut: p.hint(desktopkeys.PanelSend), enabled: canSend, submenu: true},
	}
	rows = append(rows, p.quickSmartPreviewActions(e)...)
	return append(rows,
		qpAction{id: "enter_multi", label: "进入多选模式", shortcut: p.hint(desktopkeys.PanelSelect), enabled: !p.live.binding.Busy},
		qpAction{id: "favorite", label: favorite, shortcut: p.hint(desktopkeys.PanelFavorite), enabled: available},
		qpAction{id: "toggle_sort", label: sortActionLabel, enabled: true},
		qpAction{id: "delete", label: "删除", shortcut: p.hint(desktopkeys.PanelDelete), enabled: available},
		qpAction{id: "main", label: "打开主窗口", shortcut: p.hint(desktopkeys.PanelMain), enabled: true},
		qpAction{id: "settings", label: "设置…", shortcut: p.hint(desktopkeys.PanelSettings), enabled: true},
	)
}
func (p *View) openActions() {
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

func (p *View) openSendMenu(fromMain bool) {
	p.input.Focus()
	if !p.CanSendActive() {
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

func (p *View) leaveSendMenu() {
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

func (p *View) RunAction(id string) {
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
func (p *View) navigate(down bool) {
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
	options := p.Suggestions()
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
		p.search().Highlight = (p.search().Highlight + step + len(options)) % len(options)
		p.update()
		return
	}
	if len(p.rows) == 0 {
		relaxOpts := p.Relaxations()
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
	p.SelectRow(p.selected + step)
}

// verticalListStep converts a visual Down/Up key direction into an index delta
// for the main list or image grid. In bottom-up layout, index 0 sits at the
// bottom closest to the search field, so Up advances to higher indices and Down
// moves back toward index 0.
func (p *View) verticalListStep(down bool, listMag, gridMag int) int {
	step := listMag
	if p.showsImageGrid() {
		step = gridMag
	}
	if down == p.bottomUp {
		step = -step
	}
	return step
}

func (p *View) pageNavigate(down bool) {
	if p.menu != "" || len(p.Suggestions()) > 0 || len(p.rows) == 0 {
		return
	}
	step := p.verticalListStep(down, 8, 9)
	p.listBrowsing = true
	p.SelectRow(p.selected + step)
}

func (p *View) TogglePreview() {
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

func (p *View) satelliteScrollState() *ui.ScrollState {
	if p.satelliteScroll == nil {
		p.satelliteScroll = ui.NewScrollState()
	}
	return p.satelliteScroll
}

func (p *View) scrollPreview(delta float32) {
	if p.menu != "" || p.previewEntry() == nil {
		return
	}
	scroll := p.satelliteScrollState()
	next := max(float32(0), min(scroll.MaxY(), scroll.Y()+delta))
	scroll.ScrollTo(0, next, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	p.update()
}

func (p *View) toggleImageActualSize() bool {
	e := p.previewEntry()
	if p.menu != "" || e == nil || !p.quickHasImagePreview(*e) {
		return false
	}
	if !p.quickImage(*e).ShowsOriginalSize() || e.previewError != "" {
		return true
	}
	p.actualSize = !p.actualSize
	p.imagePan = ui.Point{}
	p.imageDragging = false
	p.update()
	return true
}

func (p *View) escape() {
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
	case len(p.Suggestions()) > 0:
		p.search().Dismissed = true
		p.search().Open = false
		p.search().Refresh(p.live.binding.Browse)
		p.suggestFocused = false
	case p.mode() == desktopkeys.Insert:
		p.setMode(p.browseMode())
	case p.mode() == desktopkeys.Visual:
		p.exitMultiSelect()
	case p.hasActiveFilter():
		p.clear()
	case len(p.queue.IDs()) > 0:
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

func (p *View) Relaxations() []browse.Relaxation {
	if !p.queryDue.IsZero() || len(p.rows) > 0 {
		return nil
	}
	return p.live.binding.Browse.ActiveRelaxations()
}

func (p *View) RelaxSearch(dim string) {
	p.live.binding.Browse.RelaxSearch(dim)
	p.queryChanged()
}

func (p *View) host(action string) {
	if p.live.system != nil {
		p.live.system.Dismiss(false)
	}
	if p.live.root != nil {
		p.live.root(action)
	}
	p.visible = false
	p.update()
}

func (p *View) toggleFavoriteFilter() {
	p.live.binding.Browse.EditFilter("favorite", plugin.TagFavorite)
	p.closeMenu()
	p.search().Open, p.suggestFocused = false, false
	p.ApplySearch()
	p.update()
}

func (p *View) setFavoriteFilter(enabled bool) {
	if enabled {
		p.search().Clear(p.live.binding.Browse)
		p.closeMenu()
		p.queryDue = time.Time{}
		p.suggestFocused = false
	}
	p.search().Favorite = enabled
}

func (p *View) currentHistorySort() engineapi.HistorySearchSort {
	if p.live == nil || p.live.binding == nil {
		return engineapi.HistorySearchSortRecentUse
	}
	return p.live.binding.Browse.SortMode()
}

func (p *View) sortByCreatedAt() bool {
	return p.currentHistorySort() == engineapi.HistorySearchSortCreatedAt
}

func (p *View) toggleHistorySort() {
	if p.live == nil || p.live.binding == nil {
		return
	}
	next := engineapi.HistorySearchSortCreatedAt
	if p.sortByCreatedAt() {
		next = engineapi.HistorySearchSortRecentUse
	}
	p.live.binding.Browse.SetSortMode(next, p.live.editSettings)
	p.ApplySearch()
	p.update()
}

func qpKindLabel(kind panelmodel.Kind) string {
	switch kind {
	case panelmodel.RichText:
		return "富文本"
	case panelmodel.Code:
		return "代码"
	case panelmodel.Link:
		return "链接"
	case panelmodel.Image:
		return "图片"
	case panelmodel.File:
		return "文件"
	case panelmodel.Folder:
		return "文件夹"
	default:
		return "文本"
	}
}
