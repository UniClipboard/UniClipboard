package history

import (
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/plugin"
)

const maxMultiPreviewItems = 10

type multiSelectionItem struct {
	id     string
	title  string
	size   string
	kind   desktopkit.ContentKind
	isLink bool
	pinned bool
	image  ui.ImageSource
}

type multiSelectionSummary struct {
	items        []multiSelectionItem
	totalCount   int
	favCount     int
	kindLabel    string
	kindTooltip  string
	sizeLabel    string
	missingCount int
}

func (d *Page) buildMultiSelectionSummary(ids []string) multiSelectionSummary {
	selectedSet := make(map[string]bool, len(ids))
	for _, id := range ids {
		selectedSet[id] = true
	}
	entryByID := make(map[string]*browse.Entry, min(len(ids), len(d.browser.Rows)))
	for i := range d.browser.Rows {
		if selectedSet[d.browser.Rows[i].ID] {
			entryByID[d.browser.Rows[i].ID] = &d.browser.Rows[i]
		}
	}

	kindCounts := map[desktopkit.ContentKind]int{}
	var totalBytes int64
	hasBytes := false
	partialBytes := false

	summary := multiSelectionSummary{
		items:      make([]multiSelectionItem, 0, min(len(ids), maxMultiPreviewItems)),
		totalCount: len(ids),
	}

	for _, id := range ids {
		v := entryByID[id]
		liveItem, hasLive := d.browser.Items[id]

		pinned := false
		if hasLive {
			pinned = history.IsFavorite(liveItem.Tags)
		} else if v != nil {
			pinned = v.Pinned
		}
		if pinned {
			summary.favCount++
		}

		switch {
		case hasLive && liveItem.TotalBytes > 0:
			totalBytes += liveItem.TotalBytes
			hasBytes = true
		case v != nil && v.Text != "":
			totalBytes += int64(len(v.Text))
			hasBytes = true
		default:
			partialBytes = true
		}

		if v == nil && !hasLive {
			summary.missingCount++
			continue
		}

		var kind desktopkit.ContentKind
		var isLink bool
		var title, size string
		var img ui.ImageSource

		if v != nil {
			kind = v.Kind
			isLink = v.LinkPreview != nil || slices.Contains(v.Tags, plugin.TagLink)
			title = desktopkit.SingleLineText(d.browser.EntryTitle(*v))
			size = v.Size
			img = v.Image
		} else {
			kind = kindFromAPI(liveItem.Kind)
			isLink = slices.Contains(liveItem.Tags, plugin.TagLink)
			title = d.tr(kindName(kind))
			if liveItem.TotalBytes > 0 {
				size = desktopkit.FormatBytes(liveItem.TotalBytes)
			}
		}

		kindCounts[kind]++
		if len(summary.items) < maxMultiPreviewItems {
			summary.items = append(summary.items, multiSelectionItem{
				id:     id,
				title:  title,
				size:   size,
				kind:   kind,
				isLink: isLink,
				pinned: pinned,
				image:  img,
			})
		}
	}

	summary.kindLabel, summary.kindTooltip = d.formatMultiKindSummary(kindCounts)
	switch {
	case !hasBytes:
		summary.sizeLabel = "—"
	case partialBytes:
		summary.sizeLabel = desktopkit.FormatBytes(totalBytes) + "+"
	default:
		summary.sizeLabel = desktopkit.FormatBytes(totalBytes)
	}
	return summary
}

func kindFromAPI(kind string) desktopkit.ContentKind {
	switch kind {
	case "image":
		return desktopkit.KindImage
	case "files":
		return desktopkit.KindFile
	case "directory", "directory_reference":
		return desktopkit.KindFolder
	default:
		return desktopkit.KindText
	}
}

func (d *Page) formatMultiKindSummary(counts map[desktopkit.ContentKind]int) (label, tooltip string) {
	if len(counts) == 0 {
		return "—", ""
	}
	order := []desktopkit.ContentKind{
		desktopkit.KindText,
		desktopkit.KindCode,
		desktopkit.KindImage,
		desktopkit.KindFile,
		desktopkit.KindFolder,
	}
	type pair struct {
		kind  desktopkit.ContentKind
		count int
	}
	var pairs []pair
	for _, k := range order {
		if n := counts[k]; n > 0 {
			pairs = append(pairs, pair{kind: k, count: n})
		}
	}
	slices.SortStableFunc(pairs, func(a, b pair) int {
		return b.count - a.count
	})
	parts := make([]string, len(pairs))
	for i, p := range pairs {
		parts[i] = fmt.Sprintf("%s %d", d.tr(kindName(p.kind)), p.count)
	}
	tooltip = strings.Join(parts, " · ")
	switch len(pairs) {
	case 1:
		return d.tr(kindName(pairs[0].kind)), ""
	case 2:
		return d.tr(kindName(pairs[0].kind)) + " · " + d.tr(kindName(pairs[1].kind)), tooltip
	default:
		return fmt.Sprintf(d.tr("%d 种类型"), len(pairs)), tooltip
	}
}

func (d *Page) multiSelectionFavCount(ids []string) int {
	n := 0
	for _, id := range ids {
		if liveItem, ok := d.browser.Items[id]; ok {
			if history.IsFavorite(liveItem.Tags) {
				n++
			}
			continue
		}
		for i := range d.browser.Rows {
			if d.browser.Rows[i].ID == id {
				if d.browser.Rows[i].Pinned {
					n++
				}
				break
			}
		}
	}
	return n
}

func (d *Page) clearHistoryMultiSelection() {
	d.Select("")
	d.host.Publish()
}

func (d *Page) deselectHistoryEntry(id string) {
	ids := d.list.Selection()
	remaining := make([]string, 0, len(ids))
	for _, cur := range ids {
		if cur != id {
			remaining = append(remaining, cur)
		}
	}
	if len(remaining) == len(ids) {
		return
	}
	switch len(remaining) {
	case 0:
		d.Select("")
	case 1:
		d.Select(remaining[0])
		d.OpenDetails()
		d.browser.LoadDetail()
	default:
		d.SelectGroup(remaining)
	}
	d.host.Publish()
}

func (d *Page) renderMultiSelectionDetail(k desktopkit.Kit, ids []string) {
	summary := d.buildMultiSelectionSummary(ids)
	bg := k.SubtleCardSurface()
	border := k.Color("separator-border")

	stage := ui.Column().Key("detail-multi-stage").Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip))
	desktopkit.ApplyStaleDimming(stage, func() bool { d.revision.Signal().Get(); return d.browser.ShowForegroundLoading() })
	stage.Children(func() {
		scroll := k.Scroll().Key("multi-selection-scroll").Style(style.Grow(1), style.MinHeight(0))
		scroll.Children(func() {
			ui.Column().Style(style.Padding(4, desktopkit.WorkspaceInset, 88), style.Gap(16)).Children(func() {
				d.renderMultiSelectionHeader(k, summary.totalCount)
				d.renderMultiSelectionFacts(k, summary, bg, border)
				d.renderMultiSelectionItems(k, summary, bg, border)
			})
		})
	})
}

func (d *Page) renderMultiSelectionHeader(k desktopkit.Kit, count int) {
	ui.Row().Key("multi-header").Style(style.Gap(10), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		ui.Box().Key("badge").Style(
			style.Width(28), style.Height(28), style.Radius(8),
			style.Background(k.Color("status-blue-background")),
			style.Align(style.Center), style.Justify(style.Center),
			style.NoShrink(true),
		).AccessHidden(true).Children(func() {
			k.Icon(desktopkit.IconCopy, 15).Style(style.TextColor(k.Color("status-blue-text")))
		})

		k.Text(fmt.Sprintf(d.tr("已选择 %d 项"), count), desktopkit.TextProps{
			Role:       desktopkit.RoleTitle,
			Emphasized: true,
			Truncate:   true,
		}).Level(2).Style(style.Grow(1), style.MinWidth(0))

		k.Button(d.tr("取消选择"), desktopkit.ButtonProps{
			Variant: desktopkit.Subtle,
			Size:    desktopkit.SizeSmall,
		}).Key("clear-selection").Style(style.NoShrink(true)).OnClick(func() {
			d.clearHistoryMultiSelection()
		})
	})
}

func (d *Page) renderMultiSelectionFacts(k desktopkit.Kit, summary multiSelectionSummary, bg, border style.Color) {
	ui.Row().Key("multi-facts").Style(style.Gap(8), style.Align(style.Stretch)).Children(func() {
		factCard := func(key, label, value, tip string) {
			card := ui.Column().Key(key).Style(
				style.Grow(1), style.Basis(0), style.MinWidth(0),
				style.Padding(8, 10), style.Radius(9), style.Gap(2),
				style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
			)
			if tip != "" {
				card.Tooltip(tip)
			}
			card.Children(func() {
				ui.Text(label).Key("k").Style(style.FontSize(10.5), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
				ui.Text(value).Key("v").Style(style.FontSize(12), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.SingleLine(true))
			})
		}
		factCard("kinds", d.tr("内容类型"), summary.kindLabel, summary.kindTooltip)
		factCard("size", d.tr("大小"), summary.sizeLabel, "")
		factCard("fav", d.tr("已收藏"), fmt.Sprintf("%d / %d", summary.favCount, summary.totalCount), "")
	})
}

func (d *Page) renderMultiSelectionItems(k desktopkit.Kit, summary multiSelectionSummary, bg, border style.Color) {
	if len(summary.items) == 0 {
		return
	}
	hiddenCount := summary.totalCount - len(summary.items)
	ui.Column().Key("multi-items-section").Style(style.Gap(8)).Children(func() {
		ui.Row().Key("multi-items-header").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
			k.Text(d.tr("已选项目"), desktopkit.TextProps{
				Role:       desktopkit.RoleCaption,
				Tone:       desktopkit.ToneSecondary,
				Emphasized: true,
			}).Style(style.Grow(1), style.MinWidth(0))
			if hiddenCount > 0 {
				k.Text(fmt.Sprintf("%d / %d", len(summary.items), summary.totalCount), desktopkit.TextProps{
					Role: desktopkit.RoleCaption,
					Tone: desktopkit.ToneTertiary,
				}).Style(style.NoShrink(true))
			}
		})

		removeInk := k.Color("text-secondary")
		if k.Dark {
			removeInk = removeInk.MixOklab(k.Color("text-primary"), .28)
		}

		ui.Column().Key("multi-items-card").Role(ui.RoleGroup).Label(d.tr("已选项目")).Style(
			style.Radius(12), style.Overflow(style.Clip),
			style.Background(bg), style.BorderWidth(1), style.BorderColor(border),
		).Children(func() {
			for i, item := range summary.items {
				d.renderMultiSelectionItemRow(k, item, i == 0, border, removeInk)
			}
			if hiddenCount > 0 {
				footer := ui.Row().Key("more-items").Style(
					style.Align(style.Center), style.Padding(0, 12), style.MinHeight(36),
				)
				footer.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
					pt.Fill(ui.Rect{X: rc.X + 12, Y: rc.Y, W: rc.W - 24, H: 1}, border, 0)
				})
				footer.Children(func() {
					k.Text(fmt.Sprintf(d.tr("还有 %d 项已选中"), hiddenCount), desktopkit.TextProps{
						Role: desktopkit.RoleCaption,
						Tone: desktopkit.ToneSecondary,
					})
				})
			}
		})
	})
}

func multiItemIcon(item multiSelectionItem) desktopkit.IconName {
	if item.isLink && item.kind == desktopkit.KindText {
		return desktopkit.IconLink
	}
	switch item.kind {
	case desktopkit.KindCode:
		return desktopkit.IconCode
	case desktopkit.KindImage:
		return desktopkit.IconImage
	case desktopkit.KindFile:
		return desktopkit.IconFile
	case desktopkit.KindFolder:
		return desktopkit.IconFolder
	default:
		return desktopkit.IconText
	}
}

func multiItemTileColors(k desktopkit.Kit, item multiSelectionItem) (bg, ink style.Color) {
	switch {
	case item.isLink && item.kind == desktopkit.KindText:
		return k.TagTint("blue")
	case item.kind == desktopkit.KindCode:
		return k.TagTint("purple")
	case item.kind == desktopkit.KindFolder:
		return k.TagTint("purple")
	case item.kind == desktopkit.KindFile, item.kind == desktopkit.KindImage:
		return k.TagTint("orange")
	default:
		if k.Dark {
			return k.Color("text-primary").Alpha(.07), k.Color("text-secondary").MixOklab(k.Color("text-primary"), .22)
		}
		return k.Color("background-tertiary-default"), k.Color("text-secondary")
	}
}

func (d *Page) renderMultiSelectionItemRow(k desktopkit.Kit, item multiSelectionItem, first bool, border, removeInk style.Color) {
	row := ui.Row().Key(item.id).Style(
		style.Align(style.Center), style.Gap(10),
		style.Padding(6, 8, 6, 12), style.MinHeight(42),
	)
	if !first {
		row.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
			pt.Fill(ui.Rect{X: rc.X + 46, Y: rc.Y, W: rc.W - 46, H: 1}, border, 0)
		})
	}
	row.Children(func() {
		if item.image != nil {
			img := item.image
			ui.Image(func() ui.ImageSource { return img }).Fit(ui.Cover).Key("thumb").Style(
				style.Width(24), style.Height(24), style.Radius(5),
				style.Overflow(style.Clip), style.NoShrink(true),
			).AccessHidden(true)
		} else {
			tileBg, tileInk := multiItemTileColors(k, item)
			ui.Box().Key("icon").Style(
				style.Width(24), style.Height(24), style.Radius(6),
				style.Background(tileBg),
				style.Align(style.Center), style.Justify(style.Center),
				style.NoShrink(true),
			).AccessHidden(true).Children(func() {
				k.Icon(multiItemIcon(item), 13).Style(style.TextColor(tileInk))
			})
		}

		ui.Text(item.title).Key("title").Style(
			style.FontSize(13), style.TextColor(k.Color("text-primary")),
			style.SingleLine(true), style.Grow(1), style.MinWidth(0),
		)

		if item.pinned {
			k.Icon(desktopkit.IconPin, 12).Key("pin").Style(
				style.TextColor(k.Color("status-orange-text")), style.NoShrink(true),
			)
		}

		if item.size != "" {
			ui.Text(item.size).Key("size").Style(
				style.FontSize(11.5), style.TextColor(k.Color("text-tertiary")),
				style.SingleLine(true), style.NoShrink(true),
			)
		}

		removeHover := k.Color("background-tertiary-default")
		removePress := k.Color("background-tertiary-hover")
		if k.Dark {
			removeHover = k.Color("text-primary").Alpha(.09)
			removePress = k.Color("text-primary").Alpha(.14)
		}
		itemID := item.id
		removeBtn := ui.ButtonBase().Key("remove").
			Label(fmt.Sprintf(d.tr("移出选择：%s"), item.title)).
			Tooltip(d.tr("移出选择")).
			Style(
				style.Width(24), style.Height(24), style.Radius(6),
				style.Align(style.Center), style.Justify(style.Center),
				style.NoShrink(true),
				style.Hover(style.Background(removeHover)),
				style.Pressed(style.Background(removePress)),
			).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
		removeBtn.Children(func() {
			k.Icon(desktopkit.IconDismiss, 12).Style(style.TextColor(removeInk))
		})
		removeBtn.OnClick(func() {
			d.deselectHistoryEntry(itemID)
		})
	})
}

func (d *Page) renderMultiSelectActionDock(k desktopkit.Kit, allPinned, busy bool) {
	pinLabel := d.tr("收藏")
	pinIconInk := k.Color("text-primary")
	if allPinned {
		pinLabel = d.tr("取消收藏")
		pinIconInk = k.Color("status-orange-text")
	}

	delInk := k.Color("text-destructive")
	delBg := k.Color("background-tertiary-error")
	delHover := k.Color("text-error-primary").Alpha(.20)
	delPress := k.Color("text-error-primary").Alpha(.28)
	if k.Dark {
		delInk = k.Color("text-error-primary")
		delHover = k.Color("text-error-primary").Alpha(.22)
		delPress = k.Color("text-error-primary").Alpha(.30)
	}

	wrap := ui.Column().Key("multi-dock-wrap").Style(
		style.Position(style.Absolute),
		style.Left(0), style.Right(0), style.Bottom(16),
		style.Padding(0, 8),
		style.Align(style.Center),
		style.ZIndex(2),
	).PassThrough(true)

	wrap.Children(func() {
		pill := ui.Row().Key("multi-dock").Role(ui.RoleToolbar).Label(d.tr("批量操作")).Style(
			style.Height(44), style.Padding(5, 5), style.Gap(4),
			style.Radius(22), style.Align(style.Center),
			style.MaxWidth(style.Percent(100)), style.MinWidth(0),
			style.NoShrink(true), style.Overflow(style.Clip),
			style.Background(k.Color("dock-background")),
			style.BorderWidth(1), style.BorderColor(k.Color("dock-border")),
		)
		pill.Children(func() {
			pinBtn := ui.ButtonBase().Key("multi-pin").Label(pinLabel).Disabled(busy).Style(
				style.Height(32), style.Padding(0, 12), style.Radius(16), style.Gap(6),
				style.Justify(style.Center), style.Align(style.Center),
				style.Shrink(1), style.MinWidth(0),
				style.Hover(style.Background(k.Color("background-secondary-hover"))),
				style.Pressed(style.Background(k.Color("background-tertiary-default"))),
			).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
			pinBtn.Children(func() {
				k.Icon(desktopkit.IconPin, 15).Style(style.TextColor(pinIconInk), style.NoShrink(true))
				ui.Text(pinLabel).Style(
					style.FontSize(13), style.FontWeight(500),
					style.TextColor(k.Color("text-primary")),
					style.SingleLine(true), style.Shrink(1), style.MinWidth(0),
				)
			})
			pinBtn.OnClick(func() {
				if d.browser.Busy() {
					return
				}
				d.host.Writer.ToggleFavorites(d.list.Selection())
			})

			k.ActionDockSeparator()

			delLabel := d.tr("删除")
			delBtn := ui.ButtonBase().Key("delete-selection").Label(delLabel).Disabled(busy).Style(
				style.Height(32), style.Padding(0, 14), style.Radius(16), style.Gap(6),
				style.Justify(style.Center), style.Align(style.Center),
				style.NoShrink(true),
				style.Background(delBg),
				style.BorderWidth(1), style.BorderColor(k.Color("border-error-default").Alpha(.22)),
				style.Hover(style.Background(delHover)),
				style.Pressed(style.Background(delPress)),
			).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
			delBtn.Children(func() {
				k.Icon(desktopkit.IconDelete, 15).Style(style.TextColor(delInk), style.NoShrink(true))
				ui.Text(delLabel).Style(
					style.FontSize(13), style.FontWeight(500),
					style.TextColor(delInk), style.SingleLine(true),
				)
			})
			delBtn.OnClick(func() {
				if d.browser.Busy() {
					return
				}
				d.requestDelete(d.list.Selection())
			})
		})
	})
}

// SelectGroup keeps the caller's order. The first item owns the detail pane.
func (d *Page) SelectGroup(ids []string) {
	if len(ids) == 0 {
		d.Select("")
		return
	}
	d.list.Select(ids...)
	d.setActiveEntry(ids[0])
	d.host.Notice("")
}
