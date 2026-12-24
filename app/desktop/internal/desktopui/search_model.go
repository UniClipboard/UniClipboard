package desktopui

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	"github.com/uniclipboard/unic/app/desktop/internal/shortcutkey"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	"github.com/uniclipboard/unic/plugin"
)

type historySearchPresentation struct {
	suggestions []desktopkit.SearchSuggestion
	feedback    string
}

func (d *viewState) historySearchPresentation() historySearchPresentation {
	s := &d.live.Browse.Search
	var suggestions []desktopkit.SearchSuggestion
	var prospective []engineapi.HistorySearchQuery
	previous := ""
	base := d.live.Browse.Filters()
	// Accepting a suggestion also removes its input word. This includes a
	// pending #favorite, which already filters the live results.
	active, completing := s.Active()
	if completing && len(s.Options) > 0 {
		base.Text = s.WithoutWord(active)
	}
	for _, candidate := range s.Options {
		group := ""
		if candidate.Dimension != previous {
			group = d.tr(browse.Labels[candidate.Dimension])
			previous = candidate.Dimension
		}
		selected := d.live.Browse.Filters().Selected(candidate.Dimension, candidate.Value) || (candidate.Dimension == "favorite" && d.live.Browse.Scope.Value == "pinned")
		var detail string
		muted := false
		if len(prospective) < history.MaxCounts {
			q := base.Edit(candidate.Dimension, candidate.Value).Query()
			prospective = append(prospective, q)
			if count, known := d.live.Browse.History.Count(q); known {
				detail = fmt.Sprintf(d.tr("%d 项"), count)
				muted = count == 0
			}
		}

		suggestions = append(suggestions, desktopkit.SearchSuggestion{ID: candidate.Dimension + ":" + candidate.Value, Label: d.live.Browse.CandidateLabel(candidate), Kind: candidate.Kind, Group: group, Detail: detail, Selected: selected, Muted: muted})
	}

	if d.filterOpen && len(prospective) == 0 {
		prospective = d.filterPopoverProspectiveQueries()
	}
	if len(d.live.Browse.Rows) == 0 && !d.live.Browse.ForegroundLoading && d.live.Browse.Filters().HasActiveSearchOrFilter() && !d.live.Browse.UnsupportedSearch() && d.live.Browse.Problem == "" {
		prospective = append(prospective, d.searchRelaxationQueries()...)
	}
	if len(prospective) > 0 && d.live.Context != nil {
		d.live.Browse.History.RequestCounts(prospective)
	}

	feedback := ""
	if completing {
		if len(s.Options) > 0 {
			feedback = d.tr("按 Enter 或 Tab 选择") + d.tr(browse.Labels[active.Dimension]) + d.tr("条件，保留已有搜索文字。")
		} else {
			feedback = d.tr("没有匹配的") + d.tr(browse.Labels[active.Dimension]) + d.tr("条件，按原文字搜索。")
		}
	}
	return historySearchPresentation{suggestions, feedback}
}

func (d *viewState) historySearch(k desktopkit.Kit, tm desktopkit.ToolbarMetrics) {
	ctx := ui.Current()
	model := &d.live.Browse.Search
	model.Refresh(d.live.Browse)
	revision := d.updates.history.Signal()
	value := ui.NewSignal(model.Buffer)
	open := ui.NewSignal(model.Open)
	highlight := ui.NewSignal(model.Highlight)
	filterOpen := ui.NewSignal(d.filterOpen)
	presentation := ui.NewSignalFunc(historySearchPresentation{}, func(a, b historySearchPresentation) bool {
		return a.feedback == b.feedback && slices.Equal(a.suggestions, b.suggestions)
	})
	var mounted desktopkit.TokenSearchResult
	restore := func() {
		if !model.Restore || mounted.Editor == nil || !mounted.Input.Valid() {
			return
		}
		model.Restore = false
		mounted.Editor.SetTextSelection(model.Start, model.End)
		mounted.Input.Focus()
	}
	refresh := func() {
		model.Refresh(d.live.Browse)
		value.Set(model.Buffer)
		open.Set(model.Open)
		highlight.Set(model.Highlight)
		filterOpen.Set(d.filterOpen)
		presentation.Set(d.historySearchPresentation())
		restore()
	}
	publish := func() {
		d.live.Browse.Scope.SetValue(d.live.Browse.Scope.Value)
		d.publishView()
		d.live.Owner.Post()
	}
	ui.Watch(revision.Get, func(_, _ uint64) { refresh() })
	ui.Watch(highlight.Get, func(index, _ int) { model.Highlight = index })
	ui.Watch(open.Get, func(visible, _ bool) {
		if model.Open != visible {
			model.Dismissed = !visible
			model.Open = visible
			publish()
		}
	})
	ui.Watch(filterOpen.Get, func(visible, _ bool) {
		if d.filterOpen != visible {
			d.filterOpen = visible
			publish()
		}
	})
	ui.DynamicOn(func() bool {
		revision.Get()
		return tm.Narrow && !d.narrowSearchOpen
	}, func(collapsed bool) {
		if collapsed {
			model.WasFocused = false
			model.HadActivity = false
		}
		takeover := tm.Narrow && !collapsed
		returnFocus := collapsed && model.ReturnFocus
		if returnFocus {
			model.ReturnFocus = false
		}
		checkLeave := d.scheduleHistorySearchCollapse(ctx, takeover, &mounted, publish)
		model.WatchHistorySearchFilter(takeover, filterOpen, checkLeave)
		mounted = k.TokenSearchField(desktopkit.TokenSearchFieldProps{
			ExternalShortcut: true, Toolbar: true, Unified: true, Compact: tm.Compact,
			Collapsed: collapsed, NarrowTakeover: takeover, ReturnFocus: returnFocus,
			ReadActiveTooltip: func() string {
				revision.Get()
				return d.historySearchTooltip()
			},
			OnExpand: func() {
				d.narrowSearchOpen = true
				model.Restore = true
				model.HadActivity = false
				publish()
			},
			OnExit: func() {
				d.narrowSearchOpen = false
				model.ReturnFocus = takeover
				model.FocusHistory = !takeover
				publish()
			},
			Label: d.tr("搜索历史"), Value: value, Placeholder: d.tr("搜索或筛选…"),
			ShortcutHint: shortcutkey.Hint(d.live.Settings.View().Config.Desktop.Shortcuts, desktopkeys.Search),
			Open:         open, Highlighted: highlight, FilterOpen: filterOpen,
			ReadTokens: func() []desktopkit.SearchFieldToken {
				revision.Get()
				return model.Tokens(d.live.Browse)
			},
			ReadSuggestions:   func() []desktopkit.SearchSuggestion { return presentation.Get().suggestions },
			ReadFeedback:      func() string { return presentation.Get().feedback },
			ClearLabel:        d.tr("清除搜索"),
			SuggestionsFooter: d.tr("↑↓ 选择 · Enter 或 Tab 转为筛选条件 · 输入框为空时退格删除最后一个条件"),
			ReadFilterCount: func() int {
				revision.Get()
				return d.live.Browse.ActiveFilterCount()
			},
			FilterLabel: d.tr("筛选条件"),
			FilterPanel: func(hidden []desktopkit.SearchFieldToken) {
				revision.Get()
				d.filterPopover(k, hidden)
			},
			ReadLoading: func() bool {
				revision.Get()
				return d.live.Browse.ShowForegroundLoading()
			},
			OnKey: func(key desktopkit.SearchFieldKey) bool {
				handled := model.Key(d.live.Browse, key)
				if handled {
					publish()
				}
				return handled
			},
			OnChange: func() {
				d.live.Browse.UpdateHistorySearchInput(value, mounted.Editor, publish)
			},
			OnFocus: func(focused bool) {
				model.WasFocused = focused
				if takeover && focused {
					model.HadActivity = true
				}
				if !focused {
					checkLeave()
				}
			},
			OnSelectionChange: func(start, end int) {
				d.live.Browse.UpdateHistorySearchSelection(start, end, publish)
			},
			OnSelect:      func(index int) { model.Apply(d.live.Browse, index); publish() },
			OnRemoveToken: func(id string) { model.RemoveBadge(d.live.Browse, id); publish() },
			OnClear: func() {
				model.Clear(d.live.Browse)
				d.filterOpen = false
				publish()
			},
		})
		// The editor is retained while the toolbar's other content changes.
		restore()
	})
}

func (d *viewState) scheduleHistorySearchCollapse(ctx *ui.Context, takeover bool, mounted *desktopkit.TokenSearchResult, publish func()) func() {
	model := &d.live.Browse.Search
	var cancelLeave func()
	checkLeave := func() {
		if !takeover || cancelLeave != nil || !model.HadActivity {
			return
		}
		cancelLeave = ctx.After(0, func() {
			cancelLeave = nil
			if mounted.Input.Valid() && !mounted.Input.Focused() && !d.filterOpen && !model.Restore {
				d.narrowSearchOpen = false
				publish()
			}
		})
	}
	ui.OnCleanup(func() {
		if cancelLeave != nil {
			cancelLeave()
		}
	})
	return checkLeave
}

func (d *viewState) historySearchTooltip() string {
	var parts []string
	if query := strings.TrimSpace(d.live.Browse.Search.Buffer); query != "" {
		parts = append(parts, query)
	}
	if count := d.live.Browse.ActiveFilterCount(); count > 0 {
		parts = append(parts, fmt.Sprintf("%s (%d)", d.tr("筛选条件"), count))
	}
	if len(parts) == 0 {
		return ""
	}
	return d.tr("搜索历史") + " · " + strings.Join(parts, " · ")
}

func (d *viewState) filterPopoverSources() [][2]string {
	out := make([][2]string, 0, len(d.live.Browse.Sources))
	seen := make(map[string]bool, len(d.live.Browse.Sources))
	for _, dev := range d.live.Browse.Sources {
		out = append(out, [2]string{dev.ID, d.live.Browse.SourceName(dev.ID)})
		seen[dev.ID] = true
	}

	for _, cand := range d.live.Browse.Catalogue["source"] {
		if cand.Value == "" || seen[cand.Value] {
			continue
		}
		label := d.live.Browse.OriginLabel(cand.Value, cand.Label)
		if label == "" {
			label = d.live.Browse.SourceName(cand.Value)
		}
		out = append(out, [2]string{cand.Value, label})
		seen[cand.Value] = true
	}

	return out
}

func (d *viewState) filterPopoverTags() []browse.Tag {
	var custom []browse.Tag
	for _, tag := range d.live.Browse.Tags {
		if !tag.Builtin {
			custom = append(custom, tag)
		}
	}
	return custom
}

func filterPopoverTimes() [][2]string {
	return [][2]string{{"today", "今天"}, {"yesterday", "昨天"}, {"last_7d", "最近 7 天"}, {"last_30d", "最近 30 天"}}
}

func (d *viewState) filterPopoverProspectiveQueries() []engineapi.HistorySearchQuery {
	var queries []engineapi.HistorySearchQuery
	base := d.live.Browse.Filters()
	add := func(dim, value string) {
		if len(queries) < history.MaxCounts {
			queries = append(queries, base.Toggle(dim, value).Query())
		}
	}
	add("favorite", plugin.TagFavorite)
	for _, k := range browse.Types {
		add("type", k[0])
	}
	for _, src := range d.filterPopoverSources() {
		add("source", src[0])
	}
	for _, tag := range d.filterPopoverTags() {
		add("tag", tag.ID)
	}
	for _, tm := range filterPopoverTimes() {
		add("time", tm[0])
	}
	return queries
}

// filterPopover renders the U1 integrated chip-based filter popover anchored to the
// unified omnibar's trailing filter button.
func (d *viewState) renderFilterChip(k desktopkit.Kit, dim, value, label string, swatch *desktopkit.TagColor) {
	base := d.live.Browse.Filters()
	active := base.Selected(dim, value) || (dim == "favorite" && base.Scope == "pinned")
	badgeCount, hasCount := d.live.Browse.History.Count(base.Toggle(dim, value).Query())
	key := value
	if dim == "favorite" {
		key = dim
	}
	btn := ui.ButtonBase().Key(key).Style(style.Height(26), style.Padding(0, 9, 0, 9), style.Radius(7), style.Gap(5), style.Align(style.Center)).
		Label(label).KeepFocus()
	fg := k.Color("text-primary")
	cntFg := k.Color("text-tertiary")
	if active {
		bgAlpha := float32(.11)
		borderAlpha := float32(.48)
		if k.Dark {
			bgAlpha = .20
			borderAlpha = .62
		}
		btn.Style(style.Background(k.Color("accent-500").Alpha(bgAlpha))).Style(style.BorderWidth(1), style.BorderColor(k.Color("accent-500").Alpha(borderAlpha)))
		fg = k.Color("accent-500")
		cntFg = k.Color("accent-500").Alpha(.78)
	} else {
		btn.Style(style.Hover(style.Background(k.Color("background-tertiary-default")), style.BorderColor(k.Color("border-button-hover"))))
		btn.Style(style.Background(k.SubtleCardSurface())).Style(style.BorderWidth(1), style.BorderColor(k.Color("separator-border")))
	}
	btn.Children(func() {
		if swatch != nil {
			ui.Box().Key("dot").Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(k.SwatchColor(*swatch)), style.NoShrink(true)).AccessHidden(true)
		}
		w := 500
		if active {
			w = 600
		}
		ui.Text(label).Key("l").Style(style.FontSize(12), style.FontWeight(style.Weight(w)), style.TextColor(fg), style.SingleLine(true))
		if hasCount {
			ui.Text(strconv.FormatUint(badgeCount, 10)).Key("c").Style(style.FontSize(10.5), style.TextColor(cntFg), style.SingleLine(true)).AccessHidden(true)
		}
	})
	btn.OnClick(func() {
		d.live.Browse.ApplyFilters(d.live.Browse.Filters().Toggle(dim, value))
		d.live.Browse.Search.Refresh(d.live.Browse)
		d.publishView()
	})
}

func (d *viewState) filterPopover(k desktopkit.Kit, hidden []desktopkit.SearchFieldToken) {
	section := func(key, title string, body func()) {
		ui.Column().Key(key).Style(style.Gap(6)).Children(func() {
			ui.Text(title).Key("h").Style(style.FontSize(11), style.FontWeight(600), style.TextColor(k.Color("text-tertiary")), style.SingleLine(true))
			ui.Row().Key("chips").Style(style.Gap(6), style.Wrap(true)).Children(body)
		})
	}

	ui.Column().Style(style.Padding(12, 14), style.Gap(12)).Children(func() {
		d.renderFilterPopoverHeader(k, hidden)
		section("scope", d.tr("快捷筛选"), func() {
			d.renderFilterChip(k, "favorite", plugin.TagFavorite, "★ "+d.tr("仅看已收藏"), nil)
		})
		section("type", d.tr("内容类型"), func() {
			for _, kind := range browse.Types {
				d.renderFilterChip(k, "type", kind[0], d.tr(kind[1]), nil)
			}
		})
		if sources := d.filterPopoverSources(); len(sources) > 0 {
			section("source", d.tr("来源设备"), func() {
				for _, src := range sources {
					d.renderFilterChip(k, "source", src[0], src[1], nil)
				}
			})
		}
		if tags := d.filterPopoverTags(); len(tags) > 0 {
			section("tag", d.tr("标签"), func() {
				for _, tag := range tags {
					d.renderFilterChip(k, "tag", tag.ID, d.live.Browse.TagLabel(tag.ID), &tag.Color)
				}
			})
		}
		section("time", d.tr("时间范围"), func() { d.renderHistoryTimeFilters(k) })
	})
}

func (d *viewState) renderHistoryTimeFilters(k desktopkit.Kit) {
	for _, preset := range filterPopoverTimes() {
		d.renderFilterChip(k, "time", preset[0], d.tr(preset[1]), nil)
	}
}

func (d *viewState) renderFilterPopoverHeader(k desktopkit.Kit, hidden []desktopkit.SearchFieldToken) {
	ui.Row().Key("head").Style(style.Align(style.Center), style.Gap(8)).Children(func() {
		ui.Text(d.tr("筛选条件")).Key("t").Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(k.Color("text-primary")), style.Grow(1))
		if d.live.Browse.ActiveFilterCount() > 0 {
			clr := ui.ButtonBase().Key("clear-all").Style(style.Height(22), style.Padding(0, 7, 0, 7), style.Radius(5), style.Align(style.Center), style.Justify(style.Center)).
				Label(d.tr("清除全部")).KeepFocus()
			clr.Style(style.Hover(style.Background(k.Color("background-secondary-hover"))))
			clr.Children(func() {
				ui.Text(d.tr("清除全部")).Style(style.FontSize(11.5), style.FontWeight(500), style.TextColor(k.Color("accent-500")), style.SingleLine(true))
			})
			clr.OnClick(func() {
				d.live.Browse.Search.Clear(d.live.Browse)
				d.filterOpen = false
				d.publishView()
			})
		}
	})

	if len(hidden) > 0 {
		ui.Row().Key("active").Style(style.Gap(6), style.Wrap(true)).Children(func() {
			for _, token := range hidden {
				k.SearchToken(desktopkit.SearchTokenProps{
					Field: token.Field, Value: token.Value, Kind: token.Kind, RemoveLabel: token.RemoveLabel,
					OnRemove: func() {
						d.live.Browse.Search.RemoveBadge(d.live.Browse, token.ID)
						d.live.Browse.Search.Restore = false
						d.publishView()
					},
				}).Key("active:" + token.ID).Style(style.MaxWidth(300))
			}
		})
	}
}
