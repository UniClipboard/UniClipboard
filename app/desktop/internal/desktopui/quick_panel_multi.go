package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

type qpMultiDragItem struct {
	id string
}

type qpMergeSeparator struct {
	id    string
	label string
	value string
}

var qpMergeSeparators = []qpMergeSeparator{
	{id: "nl", label: "换行", value: "\n"},
	{id: "blank", label: "空行", value: "\n\n"},
	{id: "space", label: "空格", value: " "},
	{id: "comma", label: "逗号", value: ", "},
	{id: "tab", label: "制表符", value: "\t"},
	{id: "none", label: "无分隔", value: ""},
}

func (p *quickPanelState) inMultiSelect() bool {
	return p.multiMode || len(p.multiIDs) > 0
}

// canSpaceToggleMulti reports whether bare Space should toggle multi-select on
// the active row instead of inserting a space into the search box.
func (p *quickPanelState) canSpaceToggleMulti() bool {
	if p.menu != "" || len(p.suggestions()) > 0 {
		return false
	}
	return p.query == "" || p.listBrowsing
}

func (p *quickPanelState) multiOrder(id string) int {
	if idx := slices.Index(p.multiIDs, id); idx >= 0 {
		return idx + 1
	}
	return 0
}

func (p *quickPanelState) entryByID(id string) (qpEntry, bool) {
	for _, e := range p.rows {
		if e.id == id {
			return e, true
		}
	}
	for _, e := range p.entries {
		if e.id == id {
			return e, true
		}
	}
	if p.multiEntries != nil {
		if e, ok := p.multiEntries[id]; ok {
			return e, true
		}
	}
	return qpEntry{}, false
}

func (p *quickPanelState) multiSelectedEntries() []qpEntry {
	if len(p.multiIDs) == 0 {
		return nil
	}
	out := make([]qpEntry, 0, len(p.multiIDs))
	for _, id := range p.multiIDs {
		if e, ok := p.entryByID(id); ok {
			out = append(out, e)
		}
	}
	return out
}

func (p *quickPanelState) refreshMultiEntriesCache() {
	if len(p.multiIDs) == 0 || p.multiEntries == nil {
		return
	}
	for _, e := range p.entries {
		if _, ok := p.multiEntries[e.id]; ok {
			p.multiEntries[e.id] = e
		}
	}
}

func (p *quickPanelState) invalidateMerge() {
	p.mergeGen++
	if p.mergeCancel != nil {
		p.mergeCancel()
		p.mergeCancel = nil
	}
	if p.live != nil && p.live.system != nil && p.live.system.Busy {
		p.live.system.Cancel()
	}
	p.mergeBusy = false
	p.mergeSince = time.Time{}
	p.mergeReqKey = ""
	p.mergeReqID = ""
	p.mergeReqUnconfirmed = false
	p.mergeCommittedID = ""
}

func (p *quickPanelState) mergeSelectionKey() string {
	return p.mergeSeparator().id + "\x00" + strings.Join(p.multiIDs, "\x00")
}

func (p *quickPanelState) showMergeBusy() bool {
	if p.mergeBusy && !p.mergeSince.IsZero() && !p.now.IsZero() && !p.now.Before(p.mergeSince.Add(foregroundLoadingIndicatorDelay)) {
		return true
	}
	return p.live != nil && p.live.d.live.showBusy()
}

func (p *quickPanelState) clampGridTopForSelection() {
	if p.kind != "图片" || len(p.rows) == 0 {
		return
	}
	visRows := p.imageGridVisibleRows()
	row := p.selected / 3
	if row < p.gridTop {
		p.gridTop = row
	}
	if row >= p.gridTop+visRows {
		p.gridTop = row - visRows + 1
	}
	p.gridTop = min(p.gridTop, max(0, (len(p.rows)+2)/3-visRows))
}

func (p *quickPanelState) enterMultiSelect() {
	p.multiMode = true
	p.listBrowsing = true
	p.menu = ""
	p.pasteFailure = ""
	p.clampGridTopForSelection()
	p.update()
}

func (p *quickPanelState) toggleMultiSelect(e qpEntry) {
	p.invalidateMerge()
	p.multiMode = true
	p.listBrowsing = true
	p.menu = ""
	p.pasteFailure = ""
	if p.multiEntries == nil {
		p.multiEntries = map[string]qpEntry{}
	}
	if idx := slices.Index(p.multiIDs, e.id); idx >= 0 {
		p.multiIDs = slices.Delete(p.multiIDs, idx, idx+1)
		delete(p.multiEntries, e.id)
	} else {
		p.multiIDs = append(p.multiIDs, e.id)
		p.multiEntries[e.id] = e
	}
	p.clampGridTopForSelection()
	p.update()
}

func (p *quickPanelState) addMultiEntry(e qpEntry) {
	p.multiMode = true
	p.listBrowsing = true
	p.menu = ""
	if p.multiEntries == nil {
		p.multiEntries = map[string]qpEntry{}
	}
	if !slices.Contains(p.multiIDs, e.id) {
		p.invalidateMerge()
		p.pasteFailure = ""
		p.multiIDs = append(p.multiIDs, e.id)
	}
	p.multiEntries[e.id] = e
	p.clampGridTopForSelection()
}

func (p *quickPanelState) extendMultiSelect(delta int) {
	if len(p.rows) == 0 || p.menu != "" || len(p.suggestions()) > 0 {
		return
	}
	if cur := p.selected; cur >= 0 && cur < len(p.rows) {
		p.addMultiEntry(p.rows[cur])
	}
	next := max(0, min(len(p.rows)-1, p.selected+delta))
	p.selectRow(next)
	if next >= 0 && next < len(p.rows) {
		p.addMultiEntry(p.rows[next])
	}
	p.update()
}

func (p *quickPanelState) moveMultiSelect(idx, delta int) {
	next := idx + delta
	if idx < 0 || idx >= len(p.multiIDs) || next < 0 || next >= len(p.multiIDs) {
		return
	}
	p.invalidateMerge()
	p.multiIDs[idx], p.multiIDs[next] = p.multiIDs[next], p.multiIDs[idx]
	p.pasteFailure = ""
	p.update()
}

func (p *quickPanelState) reorderMultiSelect(fromID string, toIdx int) {
	fromIdx := slices.Index(p.multiIDs, fromID)
	if fromIdx < 0 || toIdx < 0 || toIdx >= len(p.multiIDs) || fromIdx == toIdx {
		return
	}
	p.invalidateMerge()
	p.multiIDs = slices.Delete(p.multiIDs, fromIdx, fromIdx+1)
	p.multiIDs = slices.Insert(p.multiIDs, toIdx, fromID)
	p.pasteFailure = ""
	p.update()
}

func (p *quickPanelState) removeMultiSelect(id string) {
	p.invalidateMerge()
	if idx := slices.Index(p.multiIDs, id); idx >= 0 {
		p.multiIDs = slices.Delete(p.multiIDs, idx, idx+1)
	}
	if p.multiEntries != nil {
		delete(p.multiEntries, id)
	}
	p.pasteFailure = ""
	p.update()
}

func (p *quickPanelState) reverseMultiSelect() {
	if len(p.multiIDs) < 2 {
		return
	}
	p.invalidateMerge()
	slices.Reverse(p.multiIDs)
	p.pasteFailure = ""
	p.update()
}

func (p *quickPanelState) clearMultiSelection() {
	p.invalidateMerge()
	p.multiIDs = nil
	p.multiEntries = nil
	p.pasteFailure = ""
	p.update()
}

func (p *quickPanelState) exitMultiSelect() {
	p.invalidateMerge()
	p.multiMode = false
	p.listBrowsing = false
	p.multiIDs = nil
	p.multiEntries = nil
	p.pasteFailure = ""
	p.schedulePreview()
	p.update()
}

func (p *quickPanelState) resetMultiSelect() {
	p.invalidateMerge()
	p.multiMode = false
	p.listBrowsing = false
	p.multiIDs = nil
	p.multiEntries = nil
	p.pasteFailure = ""
}

func (p *quickPanelState) mergeSeparator() qpMergeSeparator {
	for _, s := range qpMergeSeparators {
		if s.id == p.mergeSepID {
			return s
		}
	}
	return qpMergeSeparators[0]
}

func (p *quickPanelState) setMergeSeparator(id string) {
	for _, s := range qpMergeSeparators {
		if s.id == id {
			if p.mergeSepID != id {
				p.invalidateMerge()
				p.mergeSepID = id
				p.pasteFailure = ""
				p.update()
			}
			return
		}
	}
}

func (p *quickPanelState) cycleMergeSeparator() {
	cur := p.mergeSeparator().id
	for i, s := range qpMergeSeparators {
		if s.id != cur {
			continue
		}
		p.invalidateMerge()
		p.mergeSepID = qpMergeSeparators[(i+1)%len(qpMergeSeparators)].id
		p.pasteFailure = ""
		p.update()
		return
	}
}

func qpIsTextMergeableKind(kind string) bool {
	switch kind {
	case "文本", "富文本", "代码", "链接":
		return true
	default:
		return false
	}
}

func (p *quickPanelState) mergeEligibility() (bool, string) {
	items := p.multiSelectedEntries()
	if len(items) < 2 {
		return false, "至少选择 2 条文本条目即可按序合并"
	}
	for _, e := range items {
		if e.lost {
			return false, "所选条目包含不可用内容，无法合并。"
		}
		if !qpIsTextMergeableKind(e.kind) {
			return false, "所选条目包含图片或文件，不支持文本合并。"
		}
		if p.live != nil {
			if it, ok := p.live.d.live.items[e.id]; ok && len(it.Parts) > 0 {
				if _, okPlain := qpFindPlainTextPart(it); !okPlain {
					return false, "所选条目缺少纯文本表示，无法合并。"
				}
			}
		}
	}
	return true, ""
}

func (p *quickPanelState) entryPreviewText(e qpEntry) string {
	if p.live != nil {
		if detail, ok := p.live.d.live.details[e.id]; ok && detail.text != "" {
			return detail.text
		}
	}
	if e.text != "" {
		return e.text
	}
	return e.title
}

func (p *quickPanelState) mergedPreviewText() string {
	items := p.multiSelectedEntries()
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, len(items))
	for i, e := range items {
		parts[i] = p.entryPreviewText(e)
	}
	return strings.Join(parts, p.mergeSeparator().value)
}

func (p *quickPanelState) mergeAndApply(paste, keep bool) {
	if p.mergeBusy || !p.queryDue.IsZero() {
		return
	}
	ok, reason := p.mergeEligibility()
	if !ok {
		p.pasteFailure = reason
		p.update()
		return
	}
	if p.live != nil {
		p.liveMergeAndApply(paste, keep)
		return
	}
	merged := p.mergedPreviewText()
	action := "merge_copy"
	if paste {
		action = "merge_paste"
	}
	p.effects = append(p.effects, qpEffect{
		Action:   action,
		Entry:    strings.Join(p.multiIDs, ","),
		Target:   "TextEdit",
		Text:     merged,
		Plain:    true,
		KeepOpen: keep,
	})
	p.menu = ""
	if !keep {
		p.visible = false
		p.resetMultiSelect()
	}
	p.update()
}

func (p *quickPanelState) currentStackDisplayMode() string {
	if p.live != nil {
		return p.live.d.live.config.Config.Desktop.Stack.DisplayModeOrDefault()
	}
	if p.stackDisplayMode == config.StackDisplayCue {
		return config.StackDisplayCue
	}
	return config.StackDisplayCursor
}

func (p *quickPanelState) toggleStackDisplayMode() {
	next := config.StackDisplayCue
	if p.currentStackDisplayMode() == config.StackDisplayCue {
		next = config.StackDisplayCursor
	}
	if p.live != nil {
		cfg := p.live.d.live.config.Config
		cfg.Desktop.Stack.DisplayMode = next
		p.live.d.live.config.Config.Desktop.Stack.DisplayMode = next
		p.live.d.saveLiveConfig(cfg)
	} else {
		p.stackDisplayMode = next
	}
	p.update()
}

func (p *quickPanelState) startFloatingStack() {
	if p.mergeBusy || !p.queryDue.IsZero() {
		return
	}
	ids := slices.Clone(p.multiIDs)
	if p.onStartStack != nil {
		p.onStartStack(ids)
	} else {
		p.effects = append(p.effects, qpEffect{
			Action: "start_stack",
			Entry:  strings.Join(ids, ","),
		})
	}
	p.menu = ""
	p.resetMultiSelect()
	if p.live != nil && p.live.system != nil {
		p.live.system.Dismiss(true)
	}
	p.visible = false
	p.update()
}

func (p *quickPanelState) renderMultiFooter(c *ui.Context, a qpPalette) {
	items := p.multiSelectedEntries()
	scale := zoomScale(p.textZoom)
	ui.Column(c.Key("multi-footer")).FillWidth().Shrink(0).Padding(7, 10, 8, 12).Gap(6).Background(a.muted.Alpha(.45)).BorderWidth(1, 0, 0, 0).BorderColor(a.border).Children(func() {
		p.renderMultiFooterTop(c, a, len(items), scale)
		p.renderMultiFooterActions(c, a, len(items), scale)
	})
}

func (p *quickPanelState) renderMultiFooterTop(c *ui.Context, a qpPalette, count int, scale float32) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
		ui.Text(c, fmt.Sprintf(p.tr("已选 %d 项（按勾选顺序）"), count)).FontSize(11.5 * scale).FontWeight(600).TextColor(a.foreground)
		ui.Spacer(c)
		clearLabel := p.tr("退出多选")
		if count > 0 {
			clearLabel = p.tr("清空")
		}
		clearBtn := ui.ButtonBase(c.Key("multi-clear")).Label(clearLabel).KeepFocus().Row().Gap(4).AlignItems(ui.Center).Padding(2, 5).Radius(5)
		if clearBtn.Hovered() {
			clearBtn.Background(a.muted)
		}
		clearBtn.Children(func() {
			ui.Text(c, clearLabel).FontSize(11.5 * scale).TextColor(a.quiet)
			qpKeycap(c, "Esc", a)
		})
		clearBtn.OnClick(func() {
			if len(p.multiIDs) > 0 {
				p.clearMultiSelection()
			} else {
				p.exitMultiSelect()
			}
			p.input.Focus()
		})
		actBtn := ui.ButtonBase(c.Key("actions")).Label(p.tr("操作")).KeepFocus().Row().Gap(4).AlignItems(ui.Center).Padding(2, 5).Radius(5)
		if p.menu != "" {
			actBtn.Background(a.primary.Alpha(.14))
		} else if actBtn.Hovered() {
			actBtn.Background(a.muted)
		}
		actBtn.Children(func() {
			ui.Text(c, p.tr("操作")).FontSize(11.5 * scale).TextColor(a.quiet)
			hint := p.commandLabel() + "K"
			if p.live != nil {
				hint = shortcutHint(p.live.d.live.config.Config.Desktop.Shortcuts, desktopkeys.PanelActions)
			}
			if hint != "" {
				qpKeycap(c, hint, a)
			}
		})
		actBtn.OnClick(p.openActions)
	})
}

func (p *quickPanelState) multiFooterActionWidth(label, keycap string, gap, textScale float32) float32 {
	labelW := p.measureSingleLineWidth(label, 12*textScale) * 1.06
	if p.measureText != nil {
		if w, _ := p.measureText(10000, ui.Span{Text: label, Size: 12 * textScale, Weight: 500}); w > 0 {
			labelW = w
		}
	}
	keycapW := max(float32(18), p.measureSingleLineWidth(keycap, 10.5)+10)
	if p.measureText != nil {
		if w, _ := p.measureText(10000, ui.Span{Text: keycap, Font: "monospace", Size: 10.5}); w > 0 {
			keycapW = max(float32(18), w+10)
		}
	}
	// PaddingX(8) on both sides (16) + border/rounding headroom (4).
	return labelW + gap + keycapW + 20
}

func (p *quickPanelState) multiFooterActionRows(rowWidth float32, count int, textScale float32) int {
	pasteLabel := p.tr("合并粘贴")
	if count > 0 {
		pasteLabel = fmt.Sprintf(p.tr("合并粘贴 (%d)"), count)
	}
	pasteW := p.multiFooterActionWidth(pasteLabel, "⏎", 6, textScale)
	copyW := p.multiFooterActionWidth(p.tr("合并复制"), p.commandLabel()+"C", 6, textScale)
	stackW := p.multiFooterActionWidth(p.tr("悬浮"), "⇧⏎", 4, textScale)
	if pasteW+copyW+stackW+12 <= rowWidth {
		return 1
	}
	if copyW+stackW+6 <= rowWidth {
		return 2
	}
	return 3
}

func (p *quickPanelState) renderMultiFooterActions(c *ui.Context, a qpPalette, count int, scale float32) {
	canMerge, reason := p.mergeEligibility()
	canPaste := canMerge && (p.live == nil || (p.live.system != nil && p.live.system.CanPaste))
	pasteLabel := p.tr("合并粘贴")
	if count > 0 {
		pasteLabel = fmt.Sprintf(p.tr("合并粘贴 (%d)"), count)
	}
	rowWidth := max(float32(1), float32(qpSatellitePreviewWidth)*zoomScale(p.windowZoom)-2*qpSatelliteBorder-22)
	rows := p.multiFooterActionRows(rowWidth, count, scale)

	renderPaste := func(fillRow bool) {
		pasteBtn := ui.ButtonBase(c.Key("multi-merge-paste")).Label(pasteLabel).Tooltip(p.tr(reason)).KeepFocus().Disabled(!canPaste).Height(28).Radius(7).PaddingX(8).Row().Gap(6).AlignItems(ui.Center).Justify(ui.Center).Background(a.primary).TextColor(a.white)
		if fillRow {
			pasteBtn.FillWidth()
		} else {
			pasteBtn.Grow(1)
		}
		if !canPaste {
			pasteBtn.Opacity(.45)
		}
		pasteBtn.Children(func() {
			ui.Text(c, pasteLabel).FontSize(12 * scale).FontWeight(500).TextColor(a.white).SingleLine()
			ui.Row(c).MinWidth(18).Height(18).PaddingX(5).Radius(4).Background(a.white.Alpha(.22)).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
				ui.Text(c, "⏎").Font("monospace").FontSize(10.5).TextColor(a.white).SingleLine()
			})
		})
		pasteBtn.OnClick(func() { p.mergeAndApply(true, false) })
	}

	renderCopy := func(fillRow bool) {
		copyBtn := ui.ButtonBase(c.Key("multi-merge-copy")).Label(p.tr("合并复制")).Tooltip(p.tr(reason)).KeepFocus().Disabled(!canMerge).Height(28).Radius(7).PaddingX(8).Row().Gap(6).AlignItems(ui.Center).Justify(ui.Center).Background(a.background).Border(1, a.border).TextColor(a.foreground)
		if fillRow {
			copyBtn.FillWidth()
		} else {
			copyBtn.Grow(1)
		}
		if !canMerge {
			copyBtn.Opacity(.45)
		}
		copyBtn.Children(func() {
			ui.Text(c, p.tr("合并复制")).FontSize(12 * scale).FontWeight(500).TextColor(a.foreground).SingleLine()
			qpKeycap(c, p.commandLabel()+"C", a)
		})
		copyBtn.OnClick(func() { p.mergeAndApply(false, false) })
	}

	renderStack := func(fillRow bool) {
		stackBtn := ui.ButtonBase(c.Key("multi-start-stack")).Label(p.tr("悬浮")).KeepFocus().Disabled(p.mergeBusy).Height(28).Radius(7).PaddingX(8).Row().Gap(4).AlignItems(ui.Center).Justify(ui.Center).Background(a.background).Border(1, a.border).TextColor(a.foreground)
		if fillRow {
			stackBtn.FillWidth()
		} else {
			stackBtn.Shrink(0)
		}
		if p.mergeBusy {
			stackBtn.Opacity(.45)
		} else if stackBtn.Hovered() {
			stackBtn.Background(a.muted)
		}
		stackBtn.Children(func() {
			ui.Text(c, p.tr("悬浮")).FontSize(12 * scale).FontWeight(500).TextColor(a.foreground).SingleLine()
			qpKeycap(c, "⇧⏎", a)
		})
		stackBtn.OnClick(p.startFloatingStack)
	}

	switch rows {
	case 3:
		ui.Column(c.Key("multi-footer-actions-stack")).FillWidth().Gap(6).Children(func() {
			renderPaste(true)
			renderCopy(true)
			renderStack(true)
		})
	case 2:
		ui.Column(c.Key("multi-footer-actions-stack")).FillWidth().Gap(6).Children(func() {
			renderPaste(true)
			ui.Row(c.Key("multi-footer-actions-secondary")).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				renderCopy(false)
				renderStack(false)
			})
		})
	default:
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			renderPaste(false)
			renderCopy(false)
			renderStack(false)
		})
	}
}

func (p *quickPanelState) renderMultiSatellite(c *ui.Context, k desktopkit.Kit, a qpPalette) {
	items := p.multiSelectedEntries()
	scale := zoomScale(p.textZoom)
	ui.Row(c.Key("multi-sat-hdr")).FillWidth().Padding(10, 14, 8, 14).BorderWidth(0, 0, 1, 0).BorderColor(a.border).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
		ui.Text(c, p.tr("队列顺序与内置合并预览")).FontSize(12 * scale).FontWeight(600).TextColor(a.foreground).Grow(1)
		if len(items) >= 2 {
			revBtn := ui.ButtonBase(c.Key("multi-reverse")).Label(p.tr("反转顺序")).KeepFocus().Padding(2, 7).Radius(5).Border(1, a.border).Background(a.background)
			if revBtn.Hovered() {
				revBtn.Background(a.muted)
			}
			revBtn.Children(func() {
				ui.Text(c, p.tr("反转顺序")).FontSize(11 * scale).TextColor(a.quiet)
			})
			revBtn.OnClick(func() { p.reverseMultiSelect(); p.input.Focus() })
		}
		ui.Text(c, fmt.Sprintf(p.tr("共 %d 项"), len(items))).FontSize(11 * scale).TextColor(a.quiet).Shrink(0)
	})
	if len(items) == 0 {
		ui.Column(c).FillWidth().Grow(1).MinHeight(150).Padding(10, 14, 12, 14).Gap(6).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
			ui.Text(c, p.tr("在左侧按顺序勾选记录")).FontSize(13.5 * scale).FontWeight(600).TextColor(a.foreground)
			ui.Text(c, p.tr("勾选顺序即合并顺序（① → ② → ③）")).FontSize(12 * scale).TextColor(a.quiet)
			ui.Text(c, fmt.Sprintf(p.tr("点击行、%s点击、Shift+↑↓ 或 Space"), p.commandLabel())).FontSize(11.5 * scale).TextColor(a.quiet)
		})
		p.renderMultiFooter(c, a)
		return
	}
	scroll := k.Scroll(c.Key("satellite-multi-scroll")).TrackScroll(&p.satelliteScroll).Grow(1).MinHeight(0)
	scroll.Children(func() {
		ui.Column(c.Key("multi-queue")).FillWidth().Padding(10, 14, 10, 14).Gap(4).Children(func() {
			for idx, it := range items {
				p.renderMultiQueueRow(c, a, idx, it, scale)
			}
		})
	})
	p.renderMultiMergeBox(c, a, scale)
	p.renderMultiFooter(c, a)
}

func (p *quickPanelState) renderMultiQueueRow(c *ui.Context, a qpPalette, idx int, entry qpEntry, scale float32) {
	row := ui.Row(c.Key("q-"+entry.id)).FillWidth().Padding(5, 7).Radius(7).Background(a.muted.Alpha(.55)).Border(1, a.border).AlignItems(ui.Center).Gap(7).Drag(qpMultiDragItem{id: entry.id})
	if row.Dragging() {
		row.Cursor(ui.CursorGrabbing).Opacity(.45)
	} else {
		row.Cursor(ui.CursorGrab)
	}
	if dragged, over := ui.DragOver[qpMultiDragItem](row); over && dragged.id != entry.id {
		row.BorderColor(a.primary).Background(a.primary.Alpha(.14))
	}
	if dropped, ok := ui.Drop[qpMultiDragItem](row); ok && dropped.id != entry.id {
		p.reorderMultiSelect(dropped.id, idx)
		p.input.Focus()
	}
	row.Children(func() {
		ui.Text(c, "⋮⋮").FontSize(11 * scale).TextColor(a.quiet.Alpha(.7)).Shrink(0)
		ui.Row(c).Size(18, 18).Radius(9).Background(a.primary).AlignItems(ui.Center).Justify(ui.Center).Shrink(0).Children(func() {
			ui.Text(c, strconv.Itoa(idx+1)).FontSize(10.5 * scale).Bold().TextColor(a.white)
		})
		title := ui.Text(c, strings.NewReplacer("\n", " ", "\r", " ").Replace(entry.title)).FontSize(12 * scale).Grow(1).MinWidth(0).MaxLines(1)
		if entry.kind == "代码" {
			title.Font("monospace").FontSize(11.5 * scale)
		}
		p.renderMultiQueueOp(c, a, "rm-"+entry.id, "移除", "×", false, scale, func() { p.removeMultiSelect(entry.id) })
	})
}

func (p *quickPanelState) renderMultiQueueOp(c *ui.Context, a qpPalette, key, label, glyph string, disabled bool, scale float32, onClick func()) {
	btn := ui.ButtonBase(c.Key(key)).Label(p.tr(label)).KeepFocus().Disabled(disabled).Size(20, 20).Radius(4).AlignItems(ui.Center).Justify(ui.Center)
	if disabled {
		btn.Opacity(.35)
	} else if btn.Hovered() {
		btn.Background(a.muted)
	}
	btn.Children(func() { ui.Text(c, glyph).FontSize(11.5 * scale).TextColor(a.quiet) })
	btn.OnClick(func() {
		onClick()
		p.input.Focus()
	})
}

func (p *quickPanelState) renderMultiMergeBox(c *ui.Context, a qpPalette, scale float32) {
	ui.Column(c.Key("multi-merge-box")).FillWidth().Shrink(0).Padding(10, 14, 12, 14).Background(a.background).BorderWidth(1, 0, 0, 0).BorderColor(a.border).Gap(7).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, p.tr("合并分隔符")).FontSize(11.5 * scale).FontWeight(600).TextColor(a.quiet)
			qpKeycap(c, "⌥S", a)
		})
		activeSep := p.mergeSeparator().id
		ui.Row(c.Key("sep-chips")).FillWidth().Gap(4).Wrap().Children(func() {
			for _, sep := range qpMergeSeparators {
				s := sep
				on := s.id == activeSep
				chip := ui.ButtonBase(c.Key("sep-"+s.id)).Label(p.tr(s.label)).KeepFocus().Padding(2, 7).Radius(5).Border(1, a.border).Background(a.background)
				ink := a.foreground
				if on {
					chip.Background(a.primary.Alpha(.14)).BorderColor(a.primary)
					ink = a.primary
				} else if chip.Hovered() {
					chip.Background(a.muted)
				}
				chip.Children(func() {
					t := ui.Text(c, p.tr(s.label)).FontSize(11 * scale).TextColor(ink)
					if on {
						t.FontWeight(600)
					}
				})
				chip.OnClick(func() { p.setMergeSeparator(s.id); p.input.Focus() })
			}
		})
		canMerge, reason := p.mergeEligibility()
		if canMerge {
			ui.Column(c.Key("merge-preview")).FillWidth().Padding(8, 10).Radius(8).Background(a.muted.Alpha(.55)).Border(1, a.border).Children(func() {
				ui.Text(c, p.mergedPreviewText()).FontSize(12 * scale).TextColor(a.foreground).FillWidth().MaxLines(4).Selectable()
			})
		} else {
			warnBg := p.colors.Color(c.Theme().Dark, "status-yellow-background")
			warnFg := p.colors.Color(c.Theme().Dark, "status-yellow-text")
			ui.Column(c.Key("merge-warn")).FillWidth().Padding(8, 10).Radius(8).Background(warnBg).Children(func() {
				ui.Text(c, p.tr(reason)).FontSize(12 * scale).TextColor(warnFg).FillWidth()
			})
		}
	})
}
