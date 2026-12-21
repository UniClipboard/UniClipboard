package desktopui

import (
	"context"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/appicons"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
	api "github.com/uniclipboard/unic/internal/localapi"
)

var emptyBrandLogoSVG = sync.OnceValue(func() *ui.SVG {
	return ui.MustParseSVG(appicons.LogoSVG)
})

type emptyPalette struct {
	workspace       style.Color
	card            style.Color
	cardSubtle      style.Color
	cardSubtleHover style.Color
	sep             style.Color
	cardBorder      style.Color
	btnBorder       style.Color
	btnBorderHover  style.Color
	tertiaryBg      style.Color
	ghostBg         style.Color
	ghostBorder     style.Color
	frontBg         style.Color
	frontBorder     style.Color
	frontShadow     style.Color
	guideIconBg     style.Color
	guideIconBorder style.Color
	textPrimary     style.Color
	textSecondary   style.Color
	textTertiary    style.Color
	okDot           style.Color
	warnBg          style.Color
	warnBorder      style.Color
	warnFg          style.Color
	warnDot         style.Color
	accentBg        style.Color
	accentBorder    style.Color
	accentFg        style.Color
}

func emptyPaletteFor(k desktopkit.Kit) emptyPalette {
	if k.Dark {
		return emptyPalette{
			workspace:       k.WorkspaceSurface(),
			card:            style.RGB(36, 36, 40),
			cardSubtle:      style.RGB(35, 35, 39),
			cardSubtleHover: style.RGB(43, 43, 49),
			sep:             style.RGBA(255, 255, 255, .08),
			cardBorder:      style.RGBA(255, 255, 255, .095),
			btnBorder:       style.RGBA(255, 255, 255, .14),
			btnBorderHover:  style.RGBA(255, 255, 255, .24),
			tertiaryBg:      style.RGB(44, 44, 50),
			ghostBg:         style.RGB(37, 37, 43),
			ghostBorder:     style.RGBA(255, 255, 255, .11),
			frontBg:         style.RGB(43, 43, 50),
			frontBorder:     style.RGBA(255, 255, 255, .14),
			frontShadow:     style.RGBA(0, 0, 0, .38),
			guideIconBg:     style.RGB(44, 44, 51),
			guideIconBorder: style.RGBA(255, 255, 255, .09),
			textPrimary:     style.RGB(244, 244, 246),
			textSecondary:   style.RGB(156, 156, 166),
			textTertiary:    style.RGB(110, 110, 120),
			okDot:           style.RGB(132, 204, 22),
			warnBg:          style.RGBA(217, 119, 6, .14),
			warnBorder:      style.RGBA(245, 158, 11, .28),
			warnFg:          style.RGB(251, 191, 36),
			warnDot:         style.RGB(245, 158, 11),
			accentBg:        style.RGBA(43, 127, 255, .14),
			accentBorder:    style.RGBA(43, 127, 255, .24),
			accentFg:        style.RGB(77, 160, 255),
		}
	}
	return emptyPalette{
		workspace:       k.WorkspaceSurface(),
		card:            style.RGB(255, 255, 255),
		cardSubtle:      style.RGB(247, 247, 249),
		cardSubtleHover: style.RGB(240, 240, 244),
		sep:             style.RGB(232, 232, 236),
		cardBorder:      style.RGB(228, 228, 232),
		btnBorder:       style.RGB(220, 220, 226),
		btnBorderHover:  style.RGB(197, 197, 206),
		tertiaryBg:      style.RGB(236, 236, 240),
		ghostBg:         style.RGB(247, 247, 249),
		ghostBorder:     style.RGB(228, 228, 232),
		frontBg:         style.RGB(255, 255, 255),
		frontBorder:     style.RGB(228, 228, 232),
		frontShadow:     style.RGBA(17, 17, 20, .06),
		guideIconBg:     style.RGB(255, 255, 255),
		guideIconBorder: style.RGB(232, 232, 236),
		textPrimary:     style.RGB(17, 17, 20),
		textSecondary:   style.RGB(104, 104, 112),
		textTertiary:    style.RGB(150, 150, 159),
		okDot:           style.RGB(94, 165, 0),
		warnBg:          style.RGB(255, 251, 235),
		warnBorder:      style.RGB(253, 230, 138),
		warnFg:          style.RGB(146, 64, 14),
		warnDot:         style.RGB(217, 119, 6),
		accentBg:        style.RGB(240, 246, 255),
		accentBorder:    style.RGB(219, 234, 254),
		accentFg:        style.RGB(21, 93, 252),
	}
}

func allHistoryQuery() engineapi.HistorySearchQuery {
	return engineapi.HistorySearchQuery{TagMatch: "all"}
}

func (d *viewState) historyHeadingTitle() string {
	switch {
	case d.nav.Value == "pinned":
		return d.tr("已收藏")
	case strings.HasPrefix(d.nav.Value, "tag:"):
		return d.tagLabel(strings.TrimPrefix(d.nav.Value, "tag:"))
	case strings.HasPrefix(d.nav.Value, "device:"):
		return d.sourceName(strings.TrimPrefix(d.nav.Value, "device:"))
	default:
		return d.tr("全部")
	}
}

func (d *viewState) hasExtraTagFilter() bool {
	tags := d.search.tags
	if len(tags) == 0 {
		return false
	}
	if strings.HasPrefix(d.nav.Value, "tag:") && len(tags) == 1 && tags[0] == strings.TrimPrefix(d.nav.Value, "tag:") {
		return false
	}
	return true
}

func (d *viewState) hasExtraSourceFilter() bool {
	if d.search.sourceID() == "" || d.search.sourceID() == "all" {
		return false
	}
	if strings.HasPrefix(d.nav.Value, "device:") && d.search.sourceID() == strings.TrimPrefix(d.nav.Value, "device:") {
		return false
	}
	return true
}

func (d *viewState) hasExtraFavoriteFilter() bool {
	return d.search.favorite && d.nav.Value != "pinned"
}

func (d *viewState) hasActiveSearchOrFilter() bool {
	return strings.TrimSpace(d.search.query) != "" ||
		len(d.search.types) > 0 ||
		(d.search.timeRange != "" && d.search.timeRange != "all") ||
		d.search.extension != "" ||
		d.hasExtraFavoriteFilter() ||
		d.hasExtraTagFilter() ||
		d.hasExtraSourceFilter()
}

func (d *viewState) isSearchUnavailableState() bool {
	if d.unsupportedSearch() {
		return true
	}
	return d.live.readError != "" && d.hasActiveSearchOrFilter()
}

func (d *viewState) totalHistoryCount() (int, bool) {
	if count, ok := d.live.countFor(allHistoryQuery()); ok {
		return int(count), true
	}
	if d.nav.Value == "all" && !d.hasActiveSearchOrFilter() && d.live.loaded {
		return len(d.entries), true
	}
	return 0, false
}

func (d *viewState) clearAllHistoryFilters() {
	d.search.clear(d)
	d.nav.Value = "all"
	d.filterOpen = false

	d.live.readError = ""
}

type historyRelaxation struct {
	id    string
	label string
	query engineapi.HistorySearchQuery
	count int
	apply func()
}

func (d *viewState) buildRelaxationCandidates() []historyRelaxation {
	var out []historyRelaxation

	if d.nav.Value != "all" {
		scopeName := d.tr("已收藏")
		if strings.HasPrefix(d.nav.Value, "tag:") {
			scopeName = fmt.Sprintf(d.tr("标签「%s」"), d.tagLabel(strings.TrimPrefix(d.nav.Value, "tag:")))
		} else if strings.HasPrefix(d.nav.Value, "device:") {
			scopeName = fmt.Sprintf(d.tr("设备「%s」"), d.sourceName(strings.TrimPrefix(d.nav.Value, "device:")))
		}
		trial := *d
		if strings.HasPrefix(trial.nav.Value, "tag:") {
			navTag := strings.TrimPrefix(trial.nav.Value, "tag:")
			var kept []string
			for _, t := range trial.search.tags {
				if t != navTag {
					kept = append(kept, t)
				}
			}
			trial.search.tags = kept
		} else if strings.HasPrefix(trial.nav.Value, "device:") && trial.search.sourceID() == strings.TrimPrefix(trial.nav.Value, "device:") {
			trial.search.sources = nil
		}
		trial.nav.Value = "all"
		out = append(out, historyRelaxation{
			id:    "scope",
			label: fmt.Sprintf(d.tr("在「全部项目」中查找（退出%s）"), scopeName),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				if strings.HasPrefix(d.nav.Value, "tag:") {
					navTag := strings.TrimPrefix(d.nav.Value, "tag:")
					var kept []string
					for _, t := range d.search.tags {
						if t != navTag {
							kept = append(kept, t)
						}
					}
					d.search.tags = kept
				} else if strings.HasPrefix(d.nav.Value, "device:") && d.search.sourceID() == strings.TrimPrefix(d.nav.Value, "device:") {
					d.search.sources = nil
				}
				d.nav.Value = "all"
				d.search.refresh(d)
			},
		})
	}

	if d.search.timeRange != "" && d.search.timeRange != "all" {
		timeLabel := d.timeRangeLabel(d.search.timeRange)
		trial := *d
		trial.search.timeRange = ""
		out = append(out, historyRelaxation{
			id:    "time",
			label: fmt.Sprintf(d.tr("移除时间限制「%s」"), timeLabel),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.timeRange = ""
				d.search.refresh(d)
			},
		})
	}

	if len(d.search.types) > 0 {
		kindLabel := d.tr(d.search.kindLabel())
		trial := *d
		trial.search.types = nil
		out = append(out, historyRelaxation{
			id:    "type",
			label: fmt.Sprintf(d.tr("不限内容类型（移除「%s」）"), kindLabel),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.types = nil
				d.search.refresh(d)
			},
		})
	}

	if d.hasExtraSourceFilter() {
		srcLabel := d.sourceName(d.search.sourceID())
		trial := *d
		trial.search.sources = nil
		out = append(out, historyRelaxation{
			id:    "source",
			label: fmt.Sprintf(d.tr("不限来源设备（移除「%s」）"), srcLabel),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.sources = nil
				d.search.refresh(d)
			},
		})
	}

	if d.hasExtraTagFilter() {
		tags := d.search.tags
		navTag := ""
		if strings.HasPrefix(d.nav.Value, "tag:") {
			navTag = strings.TrimPrefix(d.nav.Value, "tag:")
		}
		var names []string
		for _, id := range tags {
			if id != navTag {
				names = append(names, d.tagLabel(id))
			}
		}
		tagLabel := strings.Join(names, ", ")
		trial := *d
		trial.search.tags = singleSearchValue(navTag)
		out = append(out, historyRelaxation{
			id:    "tag",
			label: fmt.Sprintf(d.tr("移除标签「%s」"), tagLabel),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.tags = singleSearchValue(navTag)
				d.search.refresh(d)
			},
		})
	}

	if d.search.extension != "" {
		ext := "." + d.search.extension
		trial := *d
		trial.search.extension = ""
		out = append(out, historyRelaxation{
			id:    "extension",
			label: fmt.Sprintf(d.tr("移除扩展名「%s」"), ext),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.extension = ""
				d.search.refresh(d)
			},
		})
	}

	if d.hasExtraFavoriteFilter() {
		trial := *d
		trial.search.favorite = false
		out = append(out, historyRelaxation{
			id:    "favorite",
			label: d.tr("移除「仅看已收藏」限制"),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.favorite = false
				d.search.refresh(d)
			},
		})
	}

	qTrim := strings.TrimSpace(d.search.query)
	if qTrim != "" && (d.search.kindLabel() != "" || d.search.timeRange != "" || d.search.extension != "" || d.hasExtraFavoriteFilter() || d.hasExtraSourceFilter() || d.hasExtraTagFilter()) {
		trial := *d
		trial.search.query = ""
		trial.search.buffer = ""
		out = append(out, historyRelaxation{
			id:    "query",
			label: fmt.Sprintf(d.tr("清除关键词 “%s”，仅保留筛选条件"), truncRunes(qTrim, 16)),
			query: trial.historySearchQuery(),
			count: d.candidateMatchCount(trial),
			apply: func() {
				d.search.query = ""
				d.search.buffer = ""
				d.search.last = ""
				d.search.start, d.search.end = 0, 0
				d.search.refresh(d)
			},
		})
	}

	return out
}

func (d *viewState) candidateMatchCount(trial viewState) int {
	if n, ok := d.live.counts[searchQueryKey(trial.historySearchQuery())]; ok {
		return int(n)
	}
	return 0
}

func (d *viewState) searchRelaxationQueries() []engineapi.HistorySearchQuery {
	if !d.hasActiveSearchOrFilter() || d.unsupportedSearch() {
		return nil
	}
	cands := d.buildRelaxationCandidates()
	queries := make([]engineapi.HistorySearchQuery, 0, len(cands))
	for _, r := range cands {
		queries = append(queries, r.query)
	}
	return queries
}

func (d *viewState) activeRelaxations() []historyRelaxation {
	cands := d.buildRelaxationCandidates()
	var out []historyRelaxation
	for _, r := range cands {
		if r.count > 0 {
			out = append(out, r)
			if len(out) >= 4 {
				break
			}
		}
	}
	return out
}

func (d *viewState) timeRangeLabel(v string) string {
	for _, c := range d.liveSearchValues() {
		if c.dimension == "time" && c.value == v {
			return d.tr(c.label)
		}
	}
	return v
}

func truncRunes(s string, maxLen int) string {
	r := []rune(s)
	if len(r) <= maxLen {
		return s
	}
	return string(r[:maxLen-1]) + "…"
}

func shortcutText(mac, other string) string {
	if runtime.GOOS == "darwin" {
		return mac
	}
	return other
}

func (d *viewState) trySampleCopy() {
	sampleText := d.tr("让每一次复制更有用 — Unic 示例文本")

	l := d.live
	if l.busy {
		return
	}
	l.startBusy("")
	request := newRequestID()
	snap := clip.Snapshot{Parts: []clip.Part{{Format: clip.Text, Data: []byte(sampleText)}}}
	go func() {
		ctx, cancel := context.WithTimeout(l.ctx, 5*time.Second)
		defer cancel()
		out, err := l.client.Submit(ctx, api.SubmitInput{RequestID: request, Snapshot: snap})
		select {
		case l.results <- func() {
			l.stopBusy()
			if err != nil {
				l.message = "无法创建示例内容，请稍后重试。"
				d.toastError(d.tr(l.message), desktopkit.ToastOptions{ID: toastIDLiveMessage})
				return
			}
			d.clearAllHistoryFilters()
			if out.HistoryID != "" {
				l.pendingSelectID = string(out.HistoryID)
			}
			l.historyInvalid = true
			l.nextRefresh = time.Time{}
			d.notice = "已捕获新剪贴板内容"
		}:
			l.wake()
		case <-l.ctx.Done():
		}
	}()
}

// historyEmptyState renders the unified full-canvas empty state for both Empty
// History (fresh, cleared, favorites, tag, device) and Search/Filter No-Results.
func (d *viewState) historyEmptyState(k desktopkit.Kit) {
	p := emptyPaletteFor(k)
	scroll := k.Scroll().Key("empty-scroll").Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0))
	scroll.Children(func() {
		canvas := ui.Column().Key("empty-canvas").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(420), style.Align(style.Center), style.Justify(style.Center)).Style(style.Padding(24, 28, 40))
		canvas.Children(func() {
			shell := ui.Column().Key("empty-shell").Style(style.Width(style.Fill), style.MaxWidth(448), style.Align(style.Center), style.Margin(0, 0, 12, 0))
			shell.Children(func() {
				ui.Dynamic(func() {
					d.viewRevision().Get()
					switch {
					case d.isSearchUnavailableState():
						d.renderEmptySearchUnavailable(k, p)
					case d.hasActiveSearchOrFilter():
						d.renderEmptySearchNoResults(k, p)
					case d.nav.Value == "pinned":
						d.renderEmptyPinned(k, p)
					case strings.HasPrefix(d.nav.Value, "tag:"):
						d.renderEmptyTag(k, p, strings.TrimPrefix(d.nav.Value, "tag:"))
					case strings.HasPrefix(d.nav.Value, "device:"):
						d.renderEmptyDevice(k, p, strings.TrimPrefix(d.nav.Value, "device:"))
					default:
						d.renderEmptyFreshHistory(k, p)
					}
				})
			})
		})
	})
}

func (d *viewState) renderEmptySearchUnavailable(k desktopkit.Kit, p emptyPalette) {
	emptySquircleBadge(k, p, desktopkit.IconInfo, p.warnBg, p.warnBorder, p.warnFg, nil)
	title := d.tr("搜索索引暂不可用")
	desc := d.tr("本地搜索索引正在修复或遇到预算限制。为避免漏检，当前暂停关键词检索；你仍可按侧栏或时间浏览完整历史。")
	if d.unsupportedSearch() {
		title = d.tr("此搜索条件暂不可用")
		desc = d.tr("请选择类型、设备、标签或时间筛选。")
	} else if d.live.readError != "" && !strings.Contains(d.live.readError, "索引") {
		desc = d.tr(d.live.readError)
	}
	emptyTitleText(title, p)
	emptyDescText(desc, p)
	ui.Row().Key("actions").Style(style.Margin(18, 0, 0)).Style(style.Gap(8), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		emptyActionButton(k, p, d.tr("浏览全部历史"), "", "", true, false).OnClick(func() {
			defer d.publishView()
			d.clearAllHistoryFilters()
		})
		if !d.unsupportedSearch() {
			emptyActionButton(k, p, d.tr("重试搜索"), "", "", false, false).OnClick(func() {
				defer d.publishView()
				d.live.readError = ""
				d.live.historyInvalid = true
				d.live.nextRefresh = time.Time{}
			})
		}
	})
}

func (d *viewState) renderEmptyFreshHistory(k desktopkit.Kit, p emptyPalette) {
	// Layered canvas emblem matching prototype .canvas-emblem (112×74).
	emblem := ui.Box().Key("canvas-emblem").Style(style.Width(112), style.Height(74), style.Margin(0, 0, 18, 0), style.NoShrink(true)).AccessHidden(true)
	emblem.Children(func() {
		ui.Box().Key("ghost-l").Style(style.Position(style.Absolute), style.Left(4), style.Top(14), style.Width(68), style.Height(46), style.Radius(10), style.Background(p.ghostBg), style.BorderWidth(1), style.BorderColor(p.ghostBorder), style.Opacity(.78), style.Rotate(-7))
		ui.Box().Key("ghost-r").Style(style.Position(style.Absolute), style.Right(4), style.Top(16), style.Width(68), style.Height(46), style.Radius(10), style.Background(p.ghostBg), style.BorderWidth(1), style.BorderColor(p.ghostBorder), style.Opacity(.78), style.Rotate(7))
		front := ui.Column().Key("front").Style(style.Position(style.Absolute), style.Left(17), style.Top(4), style.Width(78), style.Height(58), style.Radius(12), style.Background(p.frontBg), style.BorderWidth(1), style.BorderColor(p.frontBorder), style.Shadow(style.BoxShadow{X: 0, Y: 6, Blur: 18, Spread: 0, Color: p.frontShadow}), style.Align(style.Center), style.Justify(style.Center), style.Gap(6))
		front.Children(func() {
			ui.Box().Key("cat").Style(style.Width(24), style.Height(24), style.Radius(6), style.Overflow(style.Clip), style.NoShrink(true), style.Background(style.RGB(17, 17, 20))).Children(func() {
				ui.Image(emptyBrandLogoSVG()).Fit(ui.Contain).Style(style.Width(24), style.Height(24)).AccessHidden(true)
			})
			lineCol := p.tertiaryBg
			if k.Dark {
				lineCol = style.RGBA(255, 255, 255, .14)
			}
			ui.Column().Key("lines").Style(style.Width(42), style.Gap(3.5), style.Align(style.Center)).Children(func() {
				ui.Box().Key("l1").Style(style.Width(42), style.Height(3), style.Radius(1.5), style.Background(lineCol))
				ui.Box().Key("l2").Style(style.Width(27), style.Height(3), style.Radius(1.5), style.Background(lineCol))
			})
		})
	})

	// Live listening status pill (.listen-pill).
	connected := d.live.connected
	pillDot := p.okDot
	pillText := d.tr("正在监听本机剪贴板")
	if !connected {
		pillDot = p.textTertiary
		pillText = d.tr("正在连接本地服务…")
	}
	ui.Row().Key("listen-pill").Style(style.Height(24), style.Padding(0, 10), style.Radius(12), style.Gap(6), style.Margin(0, 0, 12, 0), style.Align(style.Center), style.Background(p.cardSubtle), style.BorderWidth(1), style.BorderColor(p.cardBorder)).Children(func() {
		ui.Box().Key("dot-halo").Style(style.Width(11), style.Height(11), style.Radius(5.5), style.Background(pillDot.Alpha(.20)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
			ui.Box().Key("dot").Style(style.Width(7), style.Height(7), style.Radius(3.5), style.Background(pillDot))
		})
		ui.Text(pillText).Key("lbl").Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(p.textSecondary), style.SingleLine(true))
	})

	emptyTitleText(d.tr("还没有剪贴板历史"), p)
	emptyDescText(d.tr("现在复制任意文字、代码、图片或文件，这里就会自动记录。"), p)

	// 3-Row BoardUI Inset Capability Card (.inset-card).
	remoteCount, onlineCount := 0, 0
	for _, dev := range d.devices {
		if dev.id == "local" {
			continue
		}
		remoteCount++
		if dev.online {
			onlineCount++
		}
	}
	hasDevices := remoteCount > 0

	ui.Column().Key("guide-card").Style(style.Width(style.Fill), style.MaxWidth(424), style.Radius(12), style.Overflow(style.Clip), style.Background(p.cardSubtle), style.BorderWidth(1), style.BorderColor(p.cardBorder), style.Align(style.Stretch)).Style(style.Margin(20, 0, 0)).
		Children(func() {
			emptyGuideStaticRow(k, p, desktopkit.IconCopy,
				d.tr("复制即刻整理"), d.tr("自动归类文本、图片与文件夹，仅保存在本机"),
				shortcutText("⌘C", "Ctrl+C"))
			ui.Box().Key("sep-1").Style(style.Width(style.Fill), style.Height(1), style.Background(p.sep), style.NoShrink(true))
			emptyGuideStaticRow(k, p, desktopkit.IconSearch,
				d.tr("随时唤起快捷面板"), d.tr("无需切出当前应用，搜索后直接粘贴"),
				shortcutText("⇧⌘V", "Ctrl+Shift+V"))
			ui.Box().Key("sep-2").Style(style.Width(style.Fill), style.Height(1), style.Background(p.sep), style.NoShrink(true))

			devTitle := d.tr("关联其他设备")
			devSub := d.tr("与另一台电脑或手机配对，端到端加密同步剪贴板")
			devTrailing := d.tr("去关联")
			if hasDevices {
				devTitle = d.tr("跨设备同步已就绪")
				devSub = fmt.Sprintf(d.tr("已关联 %d 台设备（%d 台在线），复制后自动同步"), remoteCount, onlineCount)
				devTrailing = d.tr("管理")
			}
			btn := ui.ButtonBase().Key("row-devices").Style(style.Width(style.Fill), style.Padding(11, 14), style.Gap(12), style.Align(style.Center)).Label(devTitle).Role(ui.RoleButton).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-2)
			btn.Style(style.Hover(style.Background(p.cardSubtleHover)))
			btn.Children(func() {
				tileBg, tileBorder, iconCol := p.guideIconBg, p.guideIconBorder, p.textSecondary
				if !hasDevices {
					tileBg, tileBorder, iconCol = p.accentBg, p.accentBorder, p.accentFg
				}
				ui.Box().Key("ic").Style(style.Width(32), style.Height(32), style.Radius(8), style.Background(tileBg), style.BorderWidth(1), style.BorderColor(tileBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
					k.Icon(desktopkit.IconDevices, 15).Style(style.TextColor(iconCol))
				})
				ui.Column().Key("body").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
					ui.Text(devTitle).Key("t").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.textPrimary), style.SingleLine(true))
					ui.Text(devSub).Key("s").Style(style.FontSize(11.5), style.TextColor(p.textSecondary))
				})
				ui.Row().Key("end").Style(style.Gap(4), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Text(devTrailing).Key("act").Style(style.FontSize(11.5), style.TextColor(p.textTertiary), style.SingleLine(true))
					k.Icon(desktopkit.IconChevronRight, 14).Key("chev").Style(style.TextColor(p.textTertiary)).AccessHidden(true)
				})
			})
			btn.OnClick(func() {
				defer d.publishView()
				d.setWorkspace("devices")
			})
		})

	// Bottom actions (.empty-actions).
	ui.Row().Key("actions").Style(style.Margin(18, 0, 0)).Style(style.Gap(8), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		emptyActionButton(k, p, d.tr("复制示例试试"), desktopkit.IconCopy, "", false, false).OnClick(func() {
			defer d.publishView()
			d.trySampleCopy()
		})
		if !hasDevices {
			emptyActionButton(k, p, d.tr("从旧版导入…"), "", "", false, true).OnClick(func() {
				defer d.publishView()
				if d.live.openMigration != nil {
					d.live.openMigration()
				} else {
					d.setWorkspace("settings")
					d.settings.SetValue("storage")
				}
			})
		}
	})
}

func (d *viewState) renderEmptyPinned(k desktopkit.Kit, p emptyPalette) {
	emptySquircleBadge(k, p, desktopkit.IconPin, p.warnBg, p.warnBorder, p.warnDot, nil)
	emptyTitleText(d.tr("还没有收藏的内容"), p)
	emptyDescText(fmt.Sprintf(d.tr("选中任意历史条目后点击工具栏星标，或按下 %s，即可把常用片段固定在这里。"), shortcutText("⌘P", "Ctrl+P")), p)
	total, known := d.totalHistoryCount()
	ui.Row().Key("actions").Style(style.Margin(18, 0, 0)).Style(style.Gap(8), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		if !known || total > 0 {
			lbl := d.tr("返回全部项目")
			if known && total > 0 {
				lbl = fmt.Sprintf(d.tr("返回全部项目 (%d)"), total)
			}
			emptyActionButton(k, p, lbl, desktopkit.IconBack, "", false, false).OnClick(func() {
				defer d.publishView()
				d.nav.Value = "all"
				d.search.tags, d.search.sources = nil, nil
			})
		} else {
			emptyActionButton(k, p, d.tr("复制示例试试"), desktopkit.IconCopy, "", false, false).OnClick(func() {
				defer d.publishView()
				d.trySampleCopy()
			})
		}
	})
}

func (d *viewState) renderEmptyTag(k desktopkit.Kit, p emptyPalette, tagID string) {
	label := d.tagLabel(tagID)
	var col desktopkit.TagColor
	if t := d.tagByID(tagID); t != nil {
		col = t.color
	}
	bg, fg := k.TagTint(col)
	swatch := k.SwatchColor(col)
	emptySquircleBadge(k, p, desktopkit.IconTag, bg, swatch.Alpha(.28), fg, &swatch)
	emptyTitleText(fmt.Sprintf(d.tr("“%s” 标签下还没有内容"), label), p)
	emptyDescText(fmt.Sprintf(d.tr("选中任意历史条目后按 T 添加「%s」标签，相关内容会自动归集在这里。"), label), p)
	total, known := d.totalHistoryCount()
	ui.Row().Key("actions").Style(style.Margin(18, 0, 0)).Style(style.Gap(8), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		if !known || total > 0 {
			lbl := d.tr("返回全部项目")
			if known && total > 0 {
				lbl = fmt.Sprintf(d.tr("返回全部项目 (%d)"), total)
			}
			emptyActionButton(k, p, lbl, desktopkit.IconBack, "", false, false).OnClick(func() {
				defer d.publishView()
				d.nav.Value = "all"
				d.search.tags, d.search.sources = nil, nil
			})
		}
		emptyActionButton(k, p, d.tr("管理标签…"), "", "", false, true).OnClick(func() {
			defer d.publishView()
			d.tagsOpen = true
		})
	})
}

func (d *viewState) renderEmptyDevice(k desktopkit.Kit, p emptyPalette, devID string) {
	name := d.sourceName(devID)
	online := false
	for _, dev := range d.devices {
		if dev.id == devID {
			online = dev.online
			break
		}
	}
	dot := p.textTertiary
	if online {
		dot = p.okDot
	}
	emptySquircleBadge(k, p, desktopkit.IconDesktop, p.cardSubtle, p.cardBorder, p.textSecondary, &dot)
	emptyTitleText(fmt.Sprintf(d.tr("还没有来自 %s 的历史"), name), p)
	desc := fmt.Sprintf(d.tr("%s 当前离线。设备重新连线后，新复制的内容会自动同步到这里。"), name)
	if online {
		desc = fmt.Sprintf(d.tr("在 %s 上复制内容后，会自动同步到这台设备。"), name)
	}
	emptyDescText(desc, p)
	total, known := d.totalHistoryCount()
	ui.Row().Key("actions").Style(style.Margin(18, 0, 0)).Style(style.Gap(8), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		if !known || total > 0 {
			lbl := d.tr("返回全部项目")
			if known && total > 0 {
				lbl = fmt.Sprintf(d.tr("返回全部项目 (%d)"), total)
			}
			emptyActionButton(k, p, lbl, desktopkit.IconBack, "", false, false).OnClick(func() {
				defer d.publishView()
				d.nav.Value = "all"
				d.search.tags, d.search.sources = nil, nil
			})
		}
		emptyActionButton(k, p, d.tr("查看设备状态…"), "", "", false, true).OnClick(func() {
			defer d.publishView()
			d.setWorkspace("devices")
		})
	})
}

type emptyConstraintChip struct {
	id, field, value string
	kind             desktopkit.SearchTokenKind
	remove           func()
}

func (d *viewState) activeConstraintChips() []emptyConstraintChip {
	var chips []emptyConstraintChip
	switch {
	case d.nav.Value == "pinned":
		chips = append(chips, emptyConstraintChip{
			id: "scope", field: d.tr("范围"), value: d.tr("已收藏"), kind: desktopkit.SearchKindOther,
			remove: func() { d.nav.Value = "all" },
		})
	case strings.HasPrefix(d.nav.Value, "tag:"):
		tid := strings.TrimPrefix(d.nav.Value, "tag:")
		chips = append(chips, emptyConstraintChip{
			id: "scope", field: d.tr("范围"), value: d.tagLabel(tid), kind: desktopkit.SearchKindTag,
			remove: func() {
				var kept []string
				for _, t := range d.search.tags {
					if t != tid {
						kept = append(kept, t)
					}
				}
				d.search.tags = kept
				d.nav.Value = "all"
			},
		})
	case strings.HasPrefix(d.nav.Value, "device:"):
		did := strings.TrimPrefix(d.nav.Value, "device:")
		chips = append(chips, emptyConstraintChip{
			id: "scope", field: d.tr("范围"), value: d.sourceName(did), kind: desktopkit.SearchKindSource,
			remove: func() {
				if d.search.sourceID() == did {
					d.search.sources = nil
				}
				d.nav.Value = "all"
			},
		})
	}
	if len(d.search.types) > 0 {
		chips = append(chips, emptyConstraintChip{
			id: "kind", field: d.tr("类型"), value: d.tr(d.search.kindLabel()), kind: desktopkit.SearchKindType,
			remove: func() { d.search.types = nil; d.search.refresh(d) },
		})
	}
	if d.hasExtraTagFilter() {
		navTag := ""
		if strings.HasPrefix(d.nav.Value, "tag:") {
			navTag = strings.TrimPrefix(d.nav.Value, "tag:")
		}
		var names []string
		for _, id := range d.search.tags {
			if id != navTag {
				names = append(names, d.tagLabel(id))
			}
		}
		chips = append(chips, emptyConstraintChip{
			id: "tag", field: d.tr("标签"), value: strings.Join(names, ", "), kind: desktopkit.SearchKindTag,
			remove: func() { d.search.tags = singleSearchValue(navTag); d.search.refresh(d) },
		})
	}
	if d.hasExtraSourceFilter() {
		chips = append(chips, emptyConstraintChip{
			id: "source", field: d.tr("设备"), value: d.sourceName(d.search.sourceID()), kind: desktopkit.SearchKindSource,
			remove: func() { d.search.sources = nil; d.search.refresh(d) },
		})
	}
	if d.search.timeRange != "" && d.search.timeRange != "all" {
		chips = append(chips, emptyConstraintChip{
			id: "time", field: d.tr("时间"), value: d.timeRangeLabel(d.search.timeRange), kind: desktopkit.SearchKindTime,
			remove: func() { d.search.timeRange = ""; d.search.refresh(d) },
		})
	}
	if d.search.extension != "" {
		chips = append(chips, emptyConstraintChip{
			id: "ext", field: d.tr("扩展名"), value: "." + d.search.extension, kind: desktopkit.SearchKindOther,
			remove: func() { d.search.extension = ""; d.search.refresh(d) },
		})
	}
	if d.hasExtraFavoriteFilter() {
		chips = append(chips, emptyConstraintChip{
			id: "favorite", field: d.tr("范围"), value: "★ " + d.tr("已收藏"), kind: desktopkit.SearchKindOther,
			remove: func() { d.search.favorite = false; d.search.refresh(d) },
		})
	}
	return chips
}

func (d *viewState) renderEmptySearchNoResults(k desktopkit.Kit, p emptyPalette) {
	qText := strings.TrimSpace(d.search.query)
	chips := d.activeConstraintChips()
	relaxations := d.activeRelaxations()
	isFilterOnly := qText == "" && len(chips) > 0

	badgeIcon := desktopkit.IconSearch
	if isFilterOnly {
		badgeIcon = desktopkit.IconFilter
	}
	emptySquircleBadge(k, p, badgeIcon, p.cardSubtle, p.cardBorder, p.textSecondary, nil)

	d.renderEmptySearchTitle(p, qText, len(chips), isFilterOnly)
	// Active filter echo chips (.active-echo).
	if len(chips) > 0 {
		ui.Row().Key("echo").Style(style.Margin(14, 0, 0)).Style(style.Gap(6), style.Wrap(true), style.Justify(style.Center), style.MaxWidth(424)).Children(func() {
			for _, ch := range chips {
				chip := ch
				k.SearchToken(desktopkit.SearchTokenProps{
					Field: chip.field + ":", Value: chip.value, Kind: chip.kind,
					RemoveLabel: fmt.Sprintf(d.tr("清除%s筛选"), chip.field),
					OnRemove: func() {
						chip.remove()
						d.nav.SetValue(d.nav.Value)
						d.publishView()
					},
				}).Key("echo-" + chip.id)
			}
		})
	}

	// Smart Relaxation Card (.relax-card).
	var scopeRelax *historyRelaxation
	for i := range relaxations {
		if relaxations[i].id == "scope" {
			scopeRelax = &relaxations[i]
			break
		}
	}
	d.renderSearchRelaxations(k, p, relaxations)
	// Action buttons (.empty-actions).
	ui.Row().Key("actions").Style(style.Margin(18, 0, 0)).Style(style.Gap(8), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		if scopeRelax != nil {
			sr := *scopeRelax
			emptyActionButton(k, p, fmt.Sprintf(d.tr("在全部项目中搜索 (%d)"), sr.count), "", "", true, false).OnClick(func() {
				defer d.publishView()
				sr.apply()
			})
			emptyActionButton(k, p, d.tr("清除全部筛选"), "", "Esc", false, false).OnClick(func() {
				defer d.publishView()
				d.clearAllHistoryFilters()
			})
		} else {
			lbl := d.tr("清除全部筛选")
			if qText != "" && len(chips) == 0 {
				lbl = d.tr("清除搜索词")
			}
			emptyActionButton(k, p, lbl, "", "Esc", false, false).OnClick(func() {
				defer d.publishView()
				d.clearAllHistoryFilters()
			})
		}
	})

	// Syntax hint strip on keyword-only miss (.syntax-strip).
	if !isFilterOnly && len(chips) == 0 {
		ui.Row().Key("syntax").Style(style.Margin(20, 0, 0)).Style(style.Gap(6), style.Wrap(true), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Text(d.tr("按条件筛选：")).Key("lbl").Style(style.FontSize(11.5), style.TextColor(p.textSecondary))
			syntaxPill := func(key, text string, onClick func()) {
				b := ui.ButtonBase().Key(key).Style(style.Height(24), style.Padding(0, 8), style.Radius(6), style.Background(p.cardSubtle), style.BorderWidth(1), style.BorderColor(p.cardBorder), style.Align(style.Center), style.Justify(style.Center)).
					Label(text).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
				b.Style(style.Hover(style.Background(p.card), style.BorderColor(p.btnBorderHover)))
				b.Children(func() {
					ui.Text(text).Style(style.FontSize(11.5), style.TextColor(p.textPrimary), style.SingleLine(true))
				})
				b.OnClick(func() {
					defer d.publishView()
					onClick()
				})
			}
			syntaxPill("syn-img", "/"+d.tr("图片"), func() {
				d.search.clear(d)
				d.setSearchCondition("type", "image")
			})
			syntaxPill("syn-folder", "/"+d.tr("文件夹"), func() {
				d.search.clear(d)
				d.setSearchCondition("type", "folder")
			})
			syntaxPill("syn-today", "on:"+d.tr("今天"), func() {
				d.search.clear(d)
				d.setSearchCondition("time", "today")
			})
			for _, dev := range d.devices {
				if dev.id == "local" {
					continue
				}
				did, dname := dev.id, dev.name
				syntaxPill("syn-dev", "@"+truncRunes(dname, 12), func() {
					d.search.clear(d)
					d.setSearchCondition("source", did)
				})
				break
			}
		})
	}
}

func (d *viewState) renderEmptySearchTitle(p emptyPalette, qText string, chipCount int, filterOnly bool) {
	// Title + Description.
	if filterOnly {
		emptyTitleText(d.tr("当前筛选条件下没有内容"), p)
		emptyDescText(d.tr("同时满足以下条件的历史条目为空，可以移除部分条件或扩大时间范围。"), p)
		return
	}
	shown := truncRunes(qText, 28)
	tmpl := d.tr("没有找到匹配 %s 的内容")
	fullTitle := fmt.Sprintf(tmpl, shown)
	pre, suf, hasSplit := strings.Cut(tmpl, "%s")
	pre, suf = strings.TrimSpace(pre), strings.TrimSpace(suf)
	ui.Row().Key("title-row").Style(style.Wrap(true), style.Justify(style.Center), style.Align(style.Center), style.Gap(5), style.MaxWidth(420)).
		Role(ui.RoleHeading).Label(fullTitle).Children(func() {
		if hasSplit {
			if pre != "" {
				ui.Text(pre).Key("pre").Style(style.FontSize(17), style.FontWeight(600), style.TextColor(p.textPrimary))
			}
			ui.Box().Key("q-pill").Style(style.Padding(1, 7), style.Radius(6), style.Background(p.cardSubtle), style.BorderWidth(1), style.BorderColor(p.sep)).Children(func() {
				ui.Text(shown).Key("q").Style(style.FontSize(16), style.FontWeight(600), style.TextColor(p.textPrimary), style.SingleLine(true))
			})
			if suf != "" {
				ui.Text(suf).Key("suf").Style(style.FontSize(17), style.FontWeight(600), style.TextColor(p.textPrimary))
			}
		} else {
			ui.Text(fullTitle).Key("full").Style(style.FontSize(17), style.FontWeight(600), style.TextColor(p.textPrimary), style.TextAlign(style.Center))
		}
	})
	if chipCount > 0 {
		emptyDescText(fmt.Sprintf(d.tr("当前同时生效了 %d 项范围或筛选条件，放宽任意一项即可扩大查找范围。"), chipCount), p)
	} else {
		emptyDescText(d.tr("请检查拼写或换用更短的关键词。搜索匹配纯文本、网页正文与文件名，不检索图片文字或文件内部内容。"), p)
	}
}

func (d *viewState) renderSearchRelaxations(k desktopkit.Kit, p emptyPalette, relaxations []historyRelaxation) {
	if len(relaxations) > 0 {
		ui.Column().Key("relax-card").Style(style.Width(style.Fill), style.MaxWidth(424), style.Radius(12), style.Overflow(style.Clip), style.Background(p.cardSubtle), style.BorderWidth(1), style.BorderColor(p.cardBorder), style.Align(style.Stretch)).Style(style.Margin(18, 0, 0)).
			Children(func() {
				ui.Row().Key("hd").Style(style.Padding(8, 14, 6)).Style(style.Align(style.Center)).Children(func() {
					ui.Text(d.tr("试试放宽条件")).Key("l").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(p.textTertiary), style.Grow(1))
					ui.Text(d.tr("点击立即切换")).Key("r").Style(style.FontSize(11), style.TextColor(p.textTertiary), style.SingleLine(true))
				})
				for _, rel := range relaxations {
					r := rel
					ui.Box().Key("sep-"+r.id).Style(style.Width(style.Fill), style.Height(1), style.Background(p.sep), style.NoShrink(true))
					row := ui.ButtonBase().Key("rel-"+r.id).Style(style.Width(style.Fill), style.Padding(9, 14), style.Gap(10), style.Align(style.Center)).Label(r.label).Role(ui.RoleButton).
						FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(-2)
					row.Group().Style(style.Hover(style.Background(p.cardSubtleHover)))
					row.Children(func() {
						ui.Box().Key("ic").Style(style.Width(24), style.Height(24), style.Radius(6), style.Background(p.card), style.BorderWidth(1), style.BorderColor(p.sep), style.GroupHover(style.BorderColor(p.accentBorder)), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
							k.Icon(desktopkit.IconRetry, 13).Style(style.TextColor(p.textSecondary), style.GroupHover(style.TextColor(p.accentFg)))
						})
						ui.Text(r.label).Key("lbl").Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(p.textPrimary), style.Grow(1), style.MinWidth(0))
						ui.Box().Key("cnt").Style(style.Padding(2, 8), style.Radius(999), style.Background(p.accentBg), style.NoShrink(true)).Children(func() {
							ui.Textf(d.tr("%d 条"), r.count).Style(style.FontSize(11.5), style.FontWeight(600), style.TextColor(p.accentFg), style.SingleLine(true))
						})
						k.Icon(desktopkit.IconChevronRight, 14).Key("chev").Style(style.TextColor(p.textTertiary)).AccessHidden(true)
					})
					row.OnClick(func() {
						defer d.publishView()
						r.apply()
					})
				}
			})
	}
}

func emptySquircleBadge(k desktopkit.Kit, p emptyPalette, icon desktopkit.IconName, bg, border, fg style.Color, pipColor *style.Color) {
	wrap := ui.Box().Style(style.Width(52), style.Height(52), style.Margin(0, 0, 16, 0), style.NoShrink(true)).AccessHidden(true)
	wrap.Children(func() {
		ui.Box().Key("tile").Style(style.Width(style.Fill), style.Height(style.Fill), style.Radius(15), style.Background(bg), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			k.Icon(icon, 24).Style(style.TextColor(fg))
		})
		if pipColor != nil {
			ui.Box().Key("pip").Style(style.Position(style.Absolute), style.Right(-3), style.Bottom(-3), style.Width(16), style.Height(16), style.Radius(8), style.Background(p.workspace), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Box().Key("dot").Style(style.Width(9), style.Height(9), style.Radius(4.5), style.Background(*pipColor))
			})
		}
	})
}

func emptyTitleText(text string, p emptyPalette) {
	ui.Box().Style(style.MaxWidth(420)).Children(func() {
		ui.Text(text).Role(ui.RoleHeading).Style(style.FontSize(17), style.FontWeight(600), style.TextColor(p.textPrimary), style.TextAlign(style.Center))
	})
}

func emptyDescText(text string, p emptyPalette) {
	ui.Box().Style(style.MaxWidth(444)).Style(style.Margin(7, 0, 0)).Children(func() {
		ui.Text(text).Style(style.FontSize(13), style.TextColor(p.textSecondary), style.TextAlign(style.Center))
	})
}

func emptyGuideStaticRow(k desktopkit.Kit, p emptyPalette, icon desktopkit.IconName, title, sub, kbd string) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(11, 14), style.Gap(12), style.Align(style.Center)).Children(func() {
		ui.Box().Key("ic").Style(style.Width(32), style.Height(32), style.Radius(8), style.Background(p.guideIconBg), style.BorderWidth(1), style.BorderColor(p.guideIconBorder), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).AccessHidden(true).Children(func() {
			k.Icon(icon, 15).Style(style.TextColor(p.textSecondary))
		})
		ui.Column().Key("body").Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Key("t").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(p.textPrimary), style.SingleLine(true))
			ui.Text(sub).Key("s").Style(style.FontSize(11.5), style.TextColor(p.textSecondary))
		})
		if kbd != "" {
			emptyKeycap(p, kbd)
		}
	})
}

func emptyKeycap(p emptyPalette, text string) {
	ui.Box().Style(style.Padding(3, 6), style.Radius(5), style.Background(p.card), style.BorderWidth(1), style.BorderColor(p.btnBorder), style.Shadow(style.BoxShadow{X: 0, Y: 1, Blur: 0, Spread: 0, Color: p.sep}), style.NoShrink(true)).AccessHidden(true).Children(func() {
		ui.Text(text).Style(style.FontSize(11), style.FontWeight(500), style.TextColor(p.textPrimary), style.SingleLine(true))
	})
}

func emptyActionButton(k desktopkit.Kit, p emptyPalette, label string, icon desktopkit.IconName, kbd string, primary, subtle bool) ui.Element {
	b := ui.ButtonBase().Style(style.Height(32), style.Padding(0, 14), style.Radius(8), style.Gap(6), style.Align(style.Center), style.Justify(style.Center)).Label(label).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	fg := p.textPrimary
	switch {
	case primary:
		bg, hover := k.Color("accent-500"), k.Color("accent-600")
		b.Style(style.Background(bg), style.BorderWidth(1), style.BorderColor(bg),
			style.Hover(style.Background(hover), style.BorderColor(hover)))
		fg = k.Color("text-white")
	case subtle:
		fg = p.textSecondary
		b.Style(style.Hover(style.Background(p.cardSubtleHover), style.TextColor(p.textPrimary)))
	default:
		b.Style(style.Background(p.card), style.BorderWidth(1), style.BorderColor(p.btnBorder),
			style.Hover(style.Background(p.cardSubtle), style.BorderColor(p.btnBorderHover)))
		if !k.Dark {
			b.Style(style.Shadow(style.BoxShadow{Y: 1, Blur: 2, Color: style.RGBA(0, 0, 0, .04)}))
		}
	}
	b.Style(style.TextColor(fg))
	b.Children(func() {
		if icon != "" {
			k.Icon(icon, 14).Key("ic").AccessHidden(true)
		}
		ui.Text(label).Key("lbl").Style(style.FontSize(12.5), style.FontWeight(500), style.SingleLine(true))
		if kbd != "" {
			kbdBg := p.tertiaryBg
			kbdFg := p.textSecondary
			if primary {
				kbdBg = style.RGBA(255, 255, 255, .20)
				kbdFg = k.Color("text-white")
			}
			ui.Box().Key("kbd").Style(style.Padding(1, 5), style.Radius(4), style.Background(kbdBg)).AccessHidden(true).Children(func() {
				ui.Text(kbd).Style(style.FontSize(10.5), style.FontWeight(500), style.TextColor(kbdFg), style.SingleLine(true))
			})
		}
	})
	return b
}
