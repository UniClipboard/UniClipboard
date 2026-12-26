package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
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
	return p.search().buffer == "" || p.listBrowsing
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
	if p.live.system != nil && p.live.system.Busy {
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
	if p.mergeBusy && !p.mergeSince.IsZero() && !p.panelNow().Before(p.mergeSince.Add(foregroundLoadingIndicatorDelay)) {
		return true
	}
	return p.live.d.live.showBusy()
}

func (p *quickPanelState) clampGridTopForSelection() {
	if !p.showsImageGrid() || len(p.rows) == 0 {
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
	p.closeMenu()
	p.invalidateSend()
	p.clampGridTopForSelection()
	p.update()
}

func (p *quickPanelState) toggleMultiSelect(e qpEntry) {
	p.invalidateMerge()
	p.invalidateSend()
	p.multiMode = true
	p.listBrowsing = true
	p.closeMenu()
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
	p.closeMenu()
	if p.multiEntries == nil {
		p.multiEntries = map[string]qpEntry{}
	}
	if !slices.Contains(p.multiIDs, e.id) {
		p.invalidateMerge()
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
	p.update()
}

func (p *quickPanelState) reverseMultiSelect() {
	if len(p.multiIDs) < 2 {
		return
	}
	p.invalidateMerge()
	slices.Reverse(p.multiIDs)
	p.update()
}

func (p *quickPanelState) clearMultiSelection() {
	p.invalidateMerge()
	p.multiIDs = nil
	p.multiEntries = nil
	p.update()
}

func (p *quickPanelState) exitMultiSelect() {
	p.invalidateMerge()
	p.multiMode = false
	p.listBrowsing = false
	p.multiIDs = nil
	p.multiEntries = nil
	p.schedulePreview()
	p.update()
}

func (p *quickPanelState) resetMultiSelect() {
	p.invalidateMerge()
	p.multiMode = false
	p.listBrowsing = false
	p.multiIDs = nil
	p.multiEntries = nil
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

		if it, ok := p.live.d.live.items[e.id]; ok && len(it.Parts) > 0 {
			if _, okPlain := qpFindPlainTextPart(it); !okPlain {
				return false, "所选条目缺少纯文本表示，无法合并。"
			}
		}
	}
	return true, ""
}

func (p *quickPanelState) entryPreviewText(e qpEntry) string {
	if detail, ok := p.live.d.live.details[e.id]; ok && detail.text != "" {
		return detail.text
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
	ok, _ := p.mergeEligibility()
	if !ok {
		p.update()
		return
	}

	p.liveMergeAndApply(paste, keep)
}

func (p *quickPanelState) currentStackDisplayMode() string {
	return p.live.d.live.config.Config.Desktop.Stack.DisplayModeOrDefault()
}

func (p *quickPanelState) toggleStackDisplayMode() {
	next := config.StackDisplayCue
	if p.currentStackDisplayMode() == config.StackDisplayCue {
		next = config.StackDisplayCursor
	}

	cfg := p.live.d.live.config.Config
	cfg.Desktop.Stack.DisplayMode = next
	p.live.d.live.config.Config.Desktop.Stack.DisplayMode = next
	p.live.d.saveLiveConfig(cfg)

	p.update()
}

func (p *quickPanelState) startFloatingStack() {
	if p.mergeBusy || !p.queryDue.IsZero() || p.onStartStack == nil {
		return
	}
	p.onStartStack(slices.Clone(p.multiIDs))
	p.closeMenu()
	p.resetMultiSelect()
	if p.live.system != nil {
		p.live.system.Dismiss(true)
	}
	p.visible = false
	p.update()
}

func (p *quickPanelState) renderMultiFooter(a qpPalette, count func() int) {
	c := ui.Current()
	ui.Column().Key("multi-footer").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(7, 10, 8, 12), style.Gap(6), style.Background(a.muted.Alpha(.45)), style.BorderColor(a.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		p.renderMultiFooterTop(a, count)
		type actionState struct {
			count, textZoom, windowZoom int
			canMerge, canPaste, busy    bool
			reason                      string
		}
		ui.DynamicOn(func() actionState {
			p.observePanel()
			canMerge, reason := p.mergeEligibility()
			canPaste := p.live.system != nil && p.live.system.CanPaste
			return actionState{count(), p.textZoom, p.windowZoom, canMerge, canPaste, p.showMergeBusy(), reason}
		}, func(state actionState) {
			p.withPanelTextMeasure(c, func() {
				p.renderMultiFooterActions(a, state.count, zoomScale(state.textZoom))
			})
		})
	})
}

func (p *quickPanelState) renderMultiFooterTop(a qpPalette, count func() int) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
		ui.Text(func() string { return fmt.Sprintf(p.tr("已选 %d 项（按勾选顺序）"), count()) }).Style(style.FontSize(p.scaledPanelText(11.5)), style.FontWeight(600), style.TextColor(a.foreground))
		ui.Spacer()
		clearLabel := func() string {
			if count() > 0 {
				return p.tr("清空")
			}
			return p.tr("退出多选")
		}
		clearBtn := ui.ButtonBase().Key("multi-clear").Label(clearLabel).KeepFocus().Style(style.Direction(style.Horizontal), style.Gap(4), style.Align(style.Center), style.Padding(2, 5), style.Radius(5))
		if keycap.Mac {
			clearBtn.Style(style.Padding(4, 5))
		}
		clearBtn.Style(style.Hover(style.Background(a.muted)))
		clearBtn.Children(func() {
			ui.Text(clearLabel).Style(style.FontSize(p.scaledPanelText(11.5)), style.TextColor(a.quiet))
			qpKeycap(p.hint(desktopkeys.PanelEscape), a)
		})
		clearBtn.OnClick(func() {
			if len(p.multiIDs) > 0 {
				p.clearMultiSelection()
			} else {
				p.exitMultiSelect()
			}
			p.input.Focus()
		})
		actBtn := ui.ButtonBase().Key("actions").Label(p.tr("操作")).KeepFocus().Style(style.Direction(style.Horizontal), style.Gap(4), style.Align(style.Center), style.Padding(2, 5), style.Radius(5))
		if keycap.Mac {
			actBtn.Style(style.Padding(4, 5))
		}
		actBtn.Style(p.panelToggleStyle(a, func() bool { return p.menu != "" }))
		actBtn.Children(func() {
			ui.Text(p.tr("操作")).Style(style.FontSize(p.scaledPanelText(11.5)), style.TextColor(a.quiet))
			hint := p.hint(desktopkeys.PanelActions)

			if hint != "" {
				qpKeycap(hint, a)
			}
		})
		actBtn.OnClick(p.openActions)
	})
}

// The inline hint has the same horizontal clearance as a keycap, without
// a nested surface inside the button.
func multiActionHint(hint string, a qpPalette) {
	if !keycap.Mac || hint == "" {
		qpKeycap(hint, a)
		return
	}
	ui.Row().Style(style.MinWidth(18), style.Padding(0, 5), style.NoShrink(true), style.Justify(style.Center)).Children(func() { qpKeycap(hint, a) })
}

func (p *quickPanelState) multiFooterActionWidth(label, hint string, gap, textScale float32) float32 {
	labelW := p.measureSingleLineWidth(label, 12*textScale) * 1.06
	if p.measureText != nil {
		if w, _ := p.measureText(10000, ui.Span{Text: label, Style: style.Of(style.FontSize(12*textScale), style.FontWeight(500))}); w > 0 {
			labelW = w
		}
	}
	if hint == "" {
		return labelW + 20
	}
	if keycap.Mac {
		return labelW + gap + max(float32(18), p.measureSingleLineWidth(keycap.Compact(hint), 11.5)+10) + 20
	}
	keycapW := max(float32(18), p.measureSingleLineWidth(hint, 10.5)+10)
	if p.measureText != nil {
		if w, _ := p.measureText(10000, ui.Span{Text: hint, Style: style.Of(style.Font("monospace"), style.FontSize(10.5))}); w > 0 {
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
	pasteW := p.multiFooterActionWidth(pasteLabel, p.hint(desktopkeys.PanelPaste), 6, textScale)
	copyW := p.multiFooterActionWidth(p.tr("合并复制"), p.hint(desktopkeys.PanelCopy), 6, textScale)
	stackW := p.multiFooterActionWidth(p.tr("悬浮"), p.hint(desktopkeys.PanelPlain), 4, textScale)
	if pasteW+copyW+stackW+12 <= rowWidth {
		return 1
	}
	if copyW+stackW+6 <= rowWidth {
		return 2
	}
	return 3
}

func (p *quickPanelState) renderMultiFooterActions(a qpPalette, count int, scale float32) {
	canMerge, reason := p.mergeEligibility()
	canPaste := canMerge && (p.live.system != nil && p.live.system.CanPaste)
	pasteLabel := p.tr("合并粘贴")
	if count > 0 {
		pasteLabel = fmt.Sprintf(p.tr("合并粘贴 (%d)"), count)
	}
	rowWidth := max(float32(1), float32(qpSatellitePreviewWidth)*zoomScale(p.windowZoom)-2*qpSatelliteBorder-22)
	rows := p.multiFooterActionRows(rowWidth, count, scale)

	renderPaste := func(fillRow bool) {
		pasteBtn := ui.ButtonBase().Key("multi-merge-paste").Label(pasteLabel).Tooltip(p.tr(reason)).KeepFocus().Disabled(!canPaste).Style(style.Height(28), style.Radius(7), style.Padding(0, 8, 0, 8), style.Direction(style.Horizontal), style.Gap(6), style.Align(style.Center), style.Justify(style.Center), style.Background(a.primary), style.TextColor(a.white))
		if fillRow {
			pasteBtn.Style(style.Width(style.Fill))
		} else {
			pasteBtn.Style(style.Grow(1))
		}
		if !canPaste {
			pasteBtn.Style(style.Opacity(.45))
		}
		pasteBtn.Children(func() {
			ui.Text(pasteLabel).Style(style.FontSize(12*scale), style.FontWeight(500), style.TextColor(a.white), style.SingleLine(true))
			colors := a
			colors.muted, colors.quiet = a.white.Alpha(.22), a.white
			multiActionHint(p.hint(desktopkeys.PanelPaste), colors)
		})
		pasteBtn.OnClick(func() { p.mergeAndApply(true, false) })
	}

	renderCopy := func(fillRow bool) {
		copyBtn := ui.ButtonBase().Key("multi-merge-copy").Label(p.tr("合并复制")).Tooltip(p.tr(reason)).KeepFocus().Disabled(!canMerge).Style(style.Height(28), style.Radius(7), style.Padding(0, 8, 0, 8), style.Direction(style.Horizontal), style.Gap(6), style.Align(style.Center), style.Justify(style.Center), style.Background(a.background), style.BorderWidth(1), style.BorderColor(a.border), style.TextColor(a.foreground))
		if fillRow {
			copyBtn.Style(style.Width(style.Fill))
		} else {
			copyBtn.Style(style.Grow(1))
		}
		if !canMerge {
			copyBtn.Style(style.Opacity(.45))
		}
		copyBtn.Children(func() {
			ui.Text(p.tr("合并复制")).Style(style.FontSize(12*scale), style.FontWeight(500), style.TextColor(a.foreground), style.SingleLine(true))
			multiActionHint(p.hint(desktopkeys.PanelCopy), a)
		})
		copyBtn.OnClick(func() { p.mergeAndApply(false, false) })
	}

	renderStack := func(fillRow bool) {
		stackBtn := ui.ButtonBase().Key("multi-start-stack").Label(p.tr("悬浮")).KeepFocus().Disabled(p.mergeBusy).Style(style.Height(28), style.Radius(7), style.Padding(0, 8, 0, 8), style.Direction(style.Horizontal), style.Gap(4), style.Align(style.Center), style.Justify(style.Center), style.Background(a.background), style.BorderWidth(1), style.BorderColor(a.border), style.TextColor(a.foreground))
		if fillRow {
			stackBtn.Style(style.Width(style.Fill))
		} else {
			stackBtn.Style(style.Shrink(0))
		}
		if p.mergeBusy {
			stackBtn.Style(style.Opacity(.45))
		} else {
			stackBtn.Style(style.Hover(style.Background(a.muted)))
		}
		stackBtn.Children(func() {
			ui.Text(p.tr("悬浮")).Style(style.FontSize(12*scale), style.FontWeight(500), style.TextColor(a.foreground), style.SingleLine(true))
			multiActionHint(p.hint(desktopkeys.PanelPlain), a)
		})
		stackBtn.OnClick(p.startFloatingStack)
	}

	switch rows {
	case 3:
		ui.Column().Key("multi-footer-actions-stack").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			renderPaste(true)
			renderCopy(true)
			renderStack(true)
		})
	case 2:
		ui.Column().Key("multi-footer-actions-stack").Style(style.Width(style.Fill), style.Gap(6)).Children(func() {
			renderPaste(true)
			ui.Row().Key("multi-footer-actions-secondary").Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
				renderCopy(false)
				renderStack(false)
			})
		})
	default:
		ui.Row().Style(style.Width(style.Fill), style.Gap(6), style.Align(style.Center)).Children(func() {
			renderPaste(false)
			renderCopy(false)
			renderStack(false)
		})
	}
}

func (p *quickPanelState) renderMultiSatellite(k desktopkit.Kit, a qpPalette) {
	items := func() []qpEntry {
		p.observePanel()
		return p.multiSelectedEntries()
	}
	count := ui.NewMemo(func() int { return len(items()) })
	ui.Row().Key("multi-sat-hdr").Style(style.Width(style.Fill), style.Padding(10, 14, 8, 14), style.BorderColor(a.border), style.Align(style.Center), style.Gap(8), style.NoShrink(true), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Text(p.tr("队列顺序与内置合并预览")).Style(style.FontSize(p.scaledPanelText(12)), style.FontWeight(600), style.TextColor(a.foreground), style.Grow(1))
		ui.Show(func() bool { return count.Get() >= 2 }, func() {
			revBtn := ui.ButtonBase().Key("multi-reverse").Label(p.tr("反转顺序")).KeepFocus().
				Style(style.Padding(2, 7), style.Radius(5), style.BorderWidth(1), style.BorderColor(a.border), style.Background(a.background), style.Hover(style.Background(a.muted)))
			revBtn.Children(func() {
				ui.Text(p.tr("反转顺序")).Style(style.FontSize(p.scaledPanelText(11)), style.TextColor(a.quiet))
			})
			revBtn.OnClick(func() { p.reverseMultiSelect(); p.input.Focus() })
		})
		ui.Text(func() string { return fmt.Sprintf(p.tr("共 %d 项"), count.Get()) }).Style(style.FontSize(p.scaledPanelText(11)), style.TextColor(a.quiet), style.NoShrink(true))
	})
	ui.Show(func() bool { return count.Get() > 0 }, func() {
		scroll := k.Scroll().Key("satellite-multi-scroll").TrackScroll(p.satelliteScrollState()).Style(style.Grow(1), style.MinHeight(0))
		scroll.Children(func() {
			ui.Column().Key("multi-queue").Style(style.Width(style.Fill), style.Padding(10, 14, 10, 14), style.Gap(4)).Children(func() {
				ui.For(func() []qpIndexedEntry {
					values := items()
					rows := make([]qpIndexedEntry, len(values))
					for i, it := range values {
						rows[i] = qpIndexedEntry{index: i, entry: it}
					}
					return rows
				}, func(item qpIndexedEntry) string { return item.entry.id }, func(item qpIndexedEntry) {
					p.renderMultiQueueRow(k, a, item.index, item.entry)
				})
			})
		})
		p.renderMultiMergeBox(a)
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(150), style.Padding(10, 14, 12, 14), style.Gap(6), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Text(p.tr("在左侧按顺序勾选记录")).Style(style.FontSize(p.scaledPanelText(13.5)), style.FontWeight(600), style.TextColor(a.foreground))
			ui.Text(p.tr("勾选顺序即合并顺序（① → ② → ③）")).Style(style.FontSize(p.scaledPanelText(12)), style.TextColor(a.quiet))
			ui.Textf(p.tr("点击行或按住修饰键点击（%s）"), p.commandLabel()).Style(style.FontSize(p.scaledPanelText(11.5)), style.TextColor(a.quiet))
		})
	})
	p.renderMultiFooter(a, count.Get)
}

func (p *quickPanelState) renderMultiQueueRow(k desktopkit.Kit, a qpPalette, idx int, entry qpEntry) {
	dragging, target := ui.NewSignal(false), ui.NewSignal(false)
	row := ui.Row().Key("q-"+entry.id).Style(style.Width(style.Fill), style.Padding(5, 7), style.Radius(7), style.Background(a.muted.Alpha(.55)), style.BorderWidth(1), style.BorderColor(a.border), style.Align(style.Center), style.Gap(7),
		style.Dynamic(func() style.Attr {
			if dragging.Get() {
				return style.Of(style.Cursor(style.CursorGrabbing), style.Opacity(.45))
			}
			if target.Get() {
				return style.Of(style.Cursor(style.CursorGrab), style.BorderColor(a.primary), style.Background(a.primary.Alpha(.14)))
			}
			return style.Cursor(style.CursorGrab)
		})).Drag(qpMultiDragItem{id: entry.id})
	row.OnDragging(dragging.Set)
	row.OnDragOver(func(value qpMultiDragItem, over bool) {
		target.Set(over && value.id != entry.id)
	})
	row.OnDrop(func(value qpMultiDragItem, _ ui.Point) {
		if value.id != entry.id {
			p.reorderMultiSelect(value.id, idx)
			p.input.Focus()
		}
	})
	row.Children(func() {
		ui.Text("⋮⋮").Style(style.FontSize(p.scaledPanelText(11)), style.TextColor(a.quiet.Alpha(.7)), style.NoShrink(true))
		ui.Row().Style(style.Width(18), style.Height(18), style.Radius(9), style.Background(a.primary), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).Children(func() {
			ui.Text(strconv.Itoa(idx+1)).Style(style.FontSize(p.scaledPanelText(10.5)), style.FontWeight(style.Bold), style.TextColor(a.white))
		})
		if entry.sourceAppIcon != nil {
			ui.Image(func() ui.ImageSource { return entry.sourceAppIcon }).Fit(ui.Contain).Key("app-ico").Style(style.Width(15), style.Height(15), style.Radius(3.5), style.NoShrink(true)).AccessHidden(true)
		} else if entry.sourceAppName != "" {
			ui.Box().Key("app-fallback").Style(style.Width(15), style.Height(15), style.Radius(3.5), style.Background(a.background), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
				k.Icon(desktopkit.IconPackage, 10).Style(style.TextColor(a.quiet))
			})
		}
		title := ui.Text(strings.NewReplacer("\n", " ", "\r", " ").Replace(entry.title)).Style(style.FontSize(p.scaledPanelText(12)), style.Grow(1), style.MinWidth(0), style.MaxLines(1))
		if entry.kind == "代码" {
			title.Style(style.Font("monospace"), style.FontSize(p.scaledPanelText(11.5)))
		}
		p.renderMultiQueueOp(a, "rm-"+entry.id, "移除", "×", false, func() { p.removeMultiSelect(entry.id) })
	})
}

func (p *quickPanelState) renderMultiQueueOp(a qpPalette, key, label, glyph string, disabled bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).Label(p.tr(label)).KeepFocus().Disabled(disabled).Style(style.Width(20), style.Height(20), style.Radius(4), style.Align(style.Center), style.Justify(style.Center))
	if disabled {
		btn.Style(style.Opacity(.35))
	} else {
		btn.Style(style.Hover(style.Background(a.muted)))
	}
	btn.Children(func() {
		ui.Text(glyph).Style(style.FontSize(p.scaledPanelText(11.5)), style.TextColor(a.quiet))
	})
	btn.OnClick(func() {
		onClick()
		p.input.Focus()
	})
}

const mergePreviewLines = 4

// Reserve the full preview plus padding and borders even for single-line joins.
func mergePreviewHeight(textScale float32) float32 {
	return mergePreviewLines*max(float32(17), 12*textScale*1.45) + 2*(8+1)
}

func (p *quickPanelState) renderMultiMergeBox(a qpPalette) {
	warnBg := p.colors.Color(ui.Current().Theme().Dark, "status-yellow-background")
	warnFg := p.colors.Color(ui.Current().Theme().Dark, "status-yellow-text")
	ui.Column().Key("multi-merge-box").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(10, 14, 12, 14), style.Background(a.background), style.BorderColor(a.border), style.Gap(7), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(p.tr("合并分隔符")).Style(style.FontSize(p.scaledPanelText(11.5)), style.FontWeight(600), style.TextColor(a.quiet))
			qpKeycap(p.hint(desktopkeys.PanelSeparator), a)
		})
		active := ui.NewMemo(func() string { p.observePanel(); return p.mergeSeparator().id })
		ui.Row().Key("sep-chips").Style(style.Width(style.Fill), style.Gap(4), style.Wrap(true)).Children(func() {
			for _, sep := range qpMergeSeparators {
				on := func() bool { return sep.id == active.Get() }
				chip := ui.ButtonBase().Key("sep-"+sep.id).Label(p.tr(sep.label)).KeepFocus().
					Style(style.Padding(2, 7), style.Radius(5), style.BorderWidth(1), style.BorderColor(a.border), style.Background(a.background), style.Dynamic(func() style.Attr {
						if on() {
							return style.Of(style.Background(a.primary.Alpha(.14)), style.BorderColor(a.primary))
						}
						return style.Hover(style.Background(a.muted))
					}))
				chip.Children(func() {
					ui.Text(p.tr(sep.label)).Style(style.FontSize(p.scaledPanelText(11)), style.Dynamic(func() style.Attr {
						if on() {
							return style.TextColor(a.primary)
						}
						return style.TextColor(a.foreground)
					}))
				})
				chip.OnClick(func() { p.setMergeSeparator(sep.id); p.input.Focus() })
			}
		})
		type eligibility struct {
			allowed bool
			reason  string
		}
		state := ui.NewMemo(func() eligibility {
			p.observePanel()
			allowed, reason := p.mergeEligibility()
			return eligibility{allowed, reason}
		})
		ui.Show(func() bool { return state.Get().allowed }, func() {
			ui.Column().Key("merge-preview").Style(style.Width(style.Fill), style.Height(func() float32 {
				p.observePanel()
				return mergePreviewHeight(zoomScale(p.textZoom))
			}), style.Padding(8, 10), style.Radius(8), style.Background(a.muted.Alpha(.55)), style.BorderWidth(1), style.BorderColor(a.border)).Children(func() {
				ui.Text(func() string { p.observePanel(); return p.mergedPreviewText() }).
					Style(style.FontSize(p.scaledPanelText(12)), style.TextColor(a.foreground), style.Width(style.Fill), style.MaxLines(mergePreviewLines)).Selectable()
			})
		}, func() {
			ui.Column().Key("merge-warn").Style(style.Width(style.Fill), style.Padding(8, 10), style.Radius(8), style.Background(warnBg)).Children(func() {
				ui.Text(func() string { return p.tr(state.Get().reason) }).Style(style.FontSize(p.scaledPanelText(12)), style.TextColor(warnFg), style.Width(style.Fill))
			})
		})
	})
}
