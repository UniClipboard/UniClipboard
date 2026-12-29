package panel

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"

	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

type qpMultiDragItem struct {
	id string
}

type qpMergeSeparator struct {
	id    string
	label string
}

var qpMergeSeparators = []qpMergeSeparator{
	{id: "nl", label: "换行"},
	{id: "blank", label: "空行"},
	{id: "space", label: "空格"},
	{id: "comma", label: "逗号"},
	{id: "tab", label: "制表符"},
	{id: "none", label: "无分隔"},
}

func (p *View) inMultiSelect() bool {
	return p.multiMode || len(p.queue.IDs()) > 0
}

// canSpaceToggleMulti reports whether bare Space should toggle multi-select on
// the active row instead of inserting a space into the search box.
func (p *View) canSpaceToggleMulti() bool {
	if p.menu != "" || len(p.Suggestions()) > 0 {
		return false
	}
	return p.search().Buffer == "" || p.listBrowsing
}

func (p *View) multiOrder(id string) int { return p.queue.Order(id) }

func (p *View) entryByID(id string) (qpEntry, bool) {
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

func (p *View) multiSelectedEntries() []qpEntry {
	if len(p.queue.IDs()) == 0 {
		return nil
	}
	out := make([]qpEntry, 0, len(p.queue.IDs()))
	for _, id := range p.queue.IDs() {
		if e, ok := p.entryByID(id); ok {
			out = append(out, e)
		}
	}
	return out
}

func (p *View) refreshMultiEntriesCache() {
	if len(p.queue.IDs()) == 0 || p.multiEntries == nil {
		return
	}
	for _, e := range p.entries {
		if _, ok := p.multiEntries[e.id]; ok {
			p.multiEntries[e.id] = e
			p.queue.Refresh(e.id, p.queueItem(e))
		}
	}
}

func (p *View) queueItem(e qpEntry) panelmodel.Item {
	return panelmodel.QueueItem(e.kind, e.lost, p.live.binding.Browse.Items[e.id])
}
func (p *View) cancelHandoff() {
	if p.live.system != nil && p.live.system.IsBusy() {
		p.live.system.Cancel()
	}
}

func (p *View) invalidateMerge() {
	p.queue.Invalidate()
	p.cancelHandoff()
}

func (p *View) showMergeBusy() bool {
	if p.queue.Busy() && !p.queue.Started().IsZero() && !p.panelNow().Before(p.queue.Started().Add(desktopkit.LazyLoadDelay)) {
		return true
	}
	return p.live.binding.ShowBusy()
}

func (p *View) clampGridTopForSelection() {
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

func (p *View) enterMultiSelect() {
	p.multiMode = true
	if p.modal() {
		p.setMode(desktopkeys.Visual)
	}
	p.listBrowsing = true
	p.closeMenu()
	p.invalidateSend()
	p.clampGridTopForSelection()
	p.update()
}

func (p *View) cacheSelection(e qpEntry, selected bool) {
	p.multiMode = true
	if p.modal() {
		p.setMode(desktopkeys.Visual)
	}
	p.listBrowsing = true
	p.closeMenu()
	if selected {
		if p.multiEntries == nil {
			p.multiEntries = make(map[string]qpEntry)
		}
		p.multiEntries[e.id] = e
	} else {
		delete(p.multiEntries, e.id)
	}
	p.clampGridTopForSelection()
}

func (p *View) toggleMultiSelect(e qpEntry) {
	selected := p.queue.Toggle(e.id, p.queueItem(e))
	p.cancelHandoff()
	p.invalidateSend()
	p.cacheSelection(e, selected)
	p.update()
}

func (p *View) addMultiEntry(e qpEntry) {
	if p.queue.Add(e.id, p.queueItem(e)) {
		p.cancelHandoff()
	}
	p.cacheSelection(e, true)
}

func (p *View) extendMultiSelect(delta int) {
	if len(p.rows) == 0 || p.menu != "" || len(p.Suggestions()) > 0 {
		return
	}
	if cur := p.selected; cur >= 0 && cur < len(p.rows) {
		p.addMultiEntry(p.rows[cur])
	}
	next := max(0, min(len(p.rows)-1, p.selected+delta))
	p.SelectRow(next)
	if next >= 0 && next < len(p.rows) {
		p.addMultiEntry(p.rows[next])
	}
	p.update()
}

func (p *View) moveMultiSelect(idx, delta int) {
	if p.queue.Move(idx, delta) {
		p.cancelHandoff()
		p.update()
	}
}

func (p *View) reorderMultiSelect(fromID string, toIdx int) {
	if p.queue.Reorder(fromID, toIdx) {
		p.cancelHandoff()
		p.update()
	}
}

func (p *View) removeMultiSelect(id string) {
	p.queue.Remove(id)
	p.cancelHandoff()
	delete(p.multiEntries, id)
	p.update()
}

func (p *View) reverseMultiSelect() {
	if p.queue.Reverse() {
		p.cancelHandoff()
		p.update()
	}
}

func (p *View) clearMultiSelection() {
	p.queue.Clear()
	p.cancelHandoff()
	p.multiEntries = nil
	p.update()
}

func (p *View) exitMultiSelect() {
	p.resetMultiSelect()
	p.schedulePreview()
	p.update()
}

func (p *View) resetMultiSelect() {
	p.queue.Clear()
	p.cancelHandoff()
	p.multiMode = false
	if p.modal() {
		p.setMode(desktopkeys.Normal)
	}
	p.listBrowsing = false
	p.multiEntries = nil
}

func (p *View) mergeSeparator() qpMergeSeparator {
	for _, s := range qpMergeSeparators {
		if s.id == p.queue.Separator() {
			return s
		}
	}
	return qpMergeSeparators[0]
}

func (p *View) setMergeSeparator(id string) {
	if p.queue.SetSeparator(id) {
		p.cancelHandoff()
		p.update()
	}
}

func (p *View) cycleMergeSeparator() {
	for i, s := range qpMergeSeparators {
		if s.id == p.queue.Separator() {
			p.setMergeSeparator(qpMergeSeparators[(i+1)%len(qpMergeSeparators)].id)
			return
		}
	}
}

func (p *View) mergeEligibility() (bool, string) {
	switch p.queue.Blocker() {
	case panelmodel.Allowed:
		return true, ""
	case panelmodel.Missing:
		return false, "所选条目包含不可用内容，无法合并。"
	case panelmodel.NonText:
		return false, "所选条目包含图片或文件，不支持文本合并。"
	case panelmodel.NoPlainText:
		return false, "所选条目缺少纯文本表示，无法合并。"
	default:
		return false, "至少选择 2 条文本条目即可按序合并"
	}
}

func (p *View) entryPreviewText(e qpEntry) string {
	if detail, ok := p.live.binding.Browse.Details.Cached(e.id); ok && detail.Text != "" {
		return detail.Text
	}

	if e.text != "" {
		return e.text
	}
	return e.title
}

func (p *View) mergedPreviewText() string {
	items := p.multiSelectedEntries()
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, len(items))
	for i, e := range items {
		parts[i] = p.entryPreviewText(e)
	}
	separator, _ := panelmodel.Separator(p.queue.Separator())
	return strings.Join(parts, separator)
}

func (p *View) mergeAndApply(paste, keep bool) {
	if p.queue.Busy() || !p.queryDue.IsZero() {
		return
	}
	ok, _ := p.mergeEligibility()
	if !ok {
		p.update()
		return
	}

	p.liveMergeAndApply(paste, keep)
}

func (p *View) currentStackDisplayMode() string {
	return p.live.binding.Settings.StackDisplayMode()
}

func (p *View) toggleStackDisplayMode() {
	p.live.binding.Settings.ToggleStackMode()
	p.saveStackMode()
	p.update()
}

func (p *View) saveStackMode() {
	if edit, ready := p.live.binding.Settings.TakeStackEdit(); ready {
		p.live.editSettings(edit, p.saveStackMode)
	}
}

func (p *View) startFloatingStack() {
	if p.queue.Busy() || !p.queryDue.IsZero() || p.onStartStack == nil {
		return
	}
	p.onStartStack(slices.Clone(p.queue.IDs()))
	p.closeMenu()
	p.resetMultiSelect()
	if p.live.system != nil {
		p.live.system.Dismiss(true)
	}
	p.visible = false
	p.update()
}

func (p *View) renderMultiFooter(a qpPalette, count func() int) {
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
			canPaste := p.live.system != nil && p.live.system.PasteAvailable()
			return actionState{count(), p.textZoom, p.windowZoom, canMerge, canPaste, p.showMergeBusy(), reason}
		}, func(state actionState) {
			p.withPanelTextMeasure(c, func() {
				p.renderMultiFooterActions(a, state.count, desktopkit.ZoomScale(state.textZoom))
			})
		})
	})
}

func (p *View) renderMultiFooterTop(a qpPalette, count func() int) {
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
			if len(p.queue.IDs()) > 0 {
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

func (p *View) multiFooterActionWidth(label, hint string, gap, textScale float32) float32 {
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

func (p *View) multiFooterActionRows(rowWidth float32, count int, textScale float32) int {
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

func (p *View) renderMultiFooterActions(a qpPalette, count int, scale float32) {
	canMerge, reason := p.mergeEligibility()
	canPaste := canMerge && (p.live.system != nil && p.live.system.PasteAvailable())
	pasteLabel := p.tr("合并粘贴")
	if count > 0 {
		pasteLabel = fmt.Sprintf(p.tr("合并粘贴 (%d)"), count)
	}
	rowWidth := max(float32(1), float32(qpSatellitePreviewWidth)*desktopkit.ZoomScale(p.windowZoom)-2*qpSatelliteBorder-22)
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
		stackBtn := ui.ButtonBase().Key("multi-start-stack").Label(p.tr("悬浮")).KeepFocus().Disabled(p.queue.Busy()).Style(style.Height(28), style.Radius(7), style.Padding(0, 8, 0, 8), style.Direction(style.Horizontal), style.Gap(4), style.Align(style.Center), style.Justify(style.Center), style.Background(a.background), style.BorderWidth(1), style.BorderColor(a.border), style.TextColor(a.foreground))
		if fillRow {
			stackBtn.Style(style.Width(style.Fill))
		} else {
			stackBtn.Style(style.Shrink(0))
		}
		if p.queue.Busy() {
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

func (p *View) renderMultiSatellite(k desktopkit.Kit, a qpPalette) {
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

func (p *View) renderMultiQueueRow(k desktopkit.Kit, a qpPalette, idx int, entry qpEntry) {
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
		if entry.kind == panelmodel.Code {
			title.Style(style.Font("monospace"), style.FontSize(p.scaledPanelText(11.5)))
		}
		p.renderMultiQueueOp(a, "rm-"+entry.id, "移除", "×", false, func() { p.removeMultiSelect(entry.id) })
	})
}

func (p *View) renderMultiQueueOp(a qpPalette, key, label, glyph string, disabled bool, onClick func()) {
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

func (p *View) renderMultiMergeBox(a qpPalette) {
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
				return mergePreviewHeight(desktopkit.ZoomScale(p.textZoom))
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
