package desktopkit

import (
	"runtime"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type SearchFieldToken struct {
	ID, Field, Value string
	Kind             SearchTokenKind
	RemoveLabel      string
}

type TokenSearchFieldProps struct {
	Toolbar, Unified, Compact, Collapsed, NarrowTakeover bool
	ActiveTooltip, Label, Placeholder, ShortcutHint      string
	ReadActiveTooltip                                    func() string
	ReturnFocus, ExternalShortcut                        bool
	Value                                                *ui.Signal[string]
	Feedback                                             string
	Tokens                                               []SearchFieldToken
	Suggestions                                          []SearchSuggestion
	ReadFeedback                                         func() string
	ReadTokens                                           func() []SearchFieldToken
	ReadSuggestions                                      func() []SearchSuggestion
	// Open optionally controls suggestion visibility while the field holds focus.
	Open        *ui.Signal[bool]
	Highlighted *ui.Signal[int]
	OnKey       func(SearchFieldKey) bool
	// OnSelectionChange receives the editor selection in rune offsets.
	OnSelectionChange                             func(start, end int)
	OnChange, OnSubmit, OnExpand, OnExit, OnClear func()
	OnSelect                                      func(int)
	OnRemoveToken                                 func(string)
	OnFocus                                       func(bool)
	ClearLabel, SuggestionsFooter, FilterLabel    string
	FilterOpen                                    *ui.Signal[bool]
	FilterCount                                   int
	ReadFilterCount                               func() int
	FilterPanel                                   func(hidden []SearchFieldToken)
	Loading, Disabled                             bool
	ReadLoading                                   func() bool
}

type TokenSearchResult struct {
	Element, Input ui.Element
	Editor         *ui.TextInputElement
}

func (k Kit) TokenSearchField(p TokenSearchFieldProps) TokenSearchResult {
	if p.Value == nil {
		p.Value = ui.NewSignal("")
	}
	if p.Highlighted == nil {
		p.Highlighted = ui.NewSignal(-1)
	}
	if p.Unified && p.FilterPanel != nil && p.FilterOpen == nil {
		p.FilterOpen = ui.NewSignal(false)
	}
	readTokens := p.ReadTokens
	if readTokens == nil {
		readTokens = func() []SearchFieldToken { return p.Tokens }
	}
	readCount := p.ReadFilterCount
	if readCount == nil {
		readCount = func() int { return p.FilterCount }
	}
	loading := p.ReadLoading
	if loading == nil {
		loading = func() bool { return p.Loading }
	}
	active := func() bool { return p.Value.Get() != "" || len(readTokens()) > 0 }
	if p.Unified && p.Collapsed {
		return TokenSearchResult{Element: k.collapsedSearch(p, active, readCount, loading)}
	}
	ctx := ui.Current()
	pal := k.fldPal()
	if p.Toolbar {
		m := boardui.Geometry("input", "small")
		pal.h, pal.radius, pal.padX = m.Height, m.Radius, m.PaddingX
	}
	disclosure := p.Toolbar && !p.Unified
	disclosed := ui.NewSignal(!disclosure || ui.Untrack(active))
	filterOpen := func() bool { return p.FilterOpen != nil && p.FilterOpen.Get() }
	if disclosure {
		ui.Watch(active, func(on, _ bool) {
			if on {
				disclosed.Set(true)
			}
		})
	}
	row := ui.Row().Role(ui.RoleSearch).Style(s.Align(s.Center), s.Gap(6), s.PaddingX(pal.padX), s.MinWidth(220))
	pad, gap := float32(10), float32(6)
	if p.Compact {
		pad, gap = 8, 5
	}
	revealWidth := styleSearchFieldRow(row, p, disclosure, disclosed, pad, gap)
	visibleTokens := readTokens
	hiddenTokens := func() []SearchFieldToken { return nil }
	if p.Unified && p.FilterPanel != nil {
		visibleTokens, hiddenTokens = k.searchTokenOverflow(ctx, row.Size().Get, readTokens, readCount, pad, gap)
	}
	var input, trigger ui.Element
	var editor *ui.TextInputElement
	focusInput := func() {
		disclosed.Set(true)
		input.Focus()
	}
	bindSearchFieldShortcut(p, disclosure, focusInput)
	body := func() {
		input, editor = k.searchFieldContents(p, pal, visibleTokens, readTokens, readCount, active, disclosed, &trigger, focusInput)
	}
	row.Children(func() {
		glyph := func() { k.searchGlyph(loading, pal.fg2, 14) }
		if !disclosure {
			glyph()
			body()
			return
		}
		trigger = ui.ButtonBase().Key("search-icon").Label(p.Label).KeepFocus().Disabled(p.Disabled).
			Style(s.Width(32), s.Height(32), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center), s.TextColor(pal.fg2)).
			Children(glyph).OnClick(focusInput)
		ui.Row().Key("reveal").AccessHidden(func() bool { return !disclosed.Get() }).
			Style(s.Width(revealWidth), s.Height(32), s.MinWidth(0), s.Shrink(1), s.Overflow(s.Clip)).Children(func() {
			ui.Row().Key("input-body").Style(s.Width(428), s.MinWidth(0), s.Shrink(1), s.Gap(6), s.PaddingEnd(10), s.Align(s.Center)).Children(body)
		})
	})
	if p.Unified {
		k.unifiedSearchSurface(row, input, filterOpen)
	} else {
		k.fldStyle(row, pal, false, false, p.Disabled)
		row.Style(s.FocusWithin(s.Shadow(s.BoxShadow{Spread: 2, Color: pal.focus, Inset: true})))
	}
	input.OnFocus(func(focused bool) { handleSearchFieldFocus(p, disclosure, active, disclosed, focused) })
	k.searchPopup(row, input, p, pal, filterOpen, hiddenTokens)
	return TokenSearchResult{Element: row, Input: input, Editor: editor}
}

func styleSearchFieldRow(row ui.Element, p TokenSearchFieldProps, disclosure bool, disclosed *ui.Signal[bool], pad, gap float32) func() float32 {
	switch {
	case p.Unified:
		row.Style(s.Grow(1), s.Height(workspaceSearchHeight), s.MinWidth(0), s.MaxWidth(456), s.Shrink(1), s.Padding(0, 4, 0, pad), s.Gap(gap), s.Overflow(s.Clip))
	case disclosure:
		width := ui.AnimateTo(func() float32 {
			if disclosed.Get() {
				return 460
			}
			return 32
		}, ui.Animation{Duration: 280 * time.Millisecond, Ease: easeSearchWidth})
		row.Style(s.Padding(0), s.Gap(0), s.Height(32), s.Width(width.Get), s.MinWidth(32), s.MaxWidth(width.Get), s.Shrink(1), s.Overflow(s.Clip))
		return func() float32 { return max(0, width.Get()-32) }
	case p.Toolbar:
		row.Style(s.Grow(1), s.MinWidth(80))
	}
	return nil
}

func (k Kit) searchTokenOverflow(ctx *ui.Context, rowSize func() ui.Size, readTokens func() []SearchFieldToken, readCount func() int, pad, gap float32) (visible, hidden func() []SearchFieldToken) {
	fitted := ui.NewMemoFunc(func() []SearchFieldToken {
		countWidth := float32(0)
		if count := readCount(); count > 0 {
			width := ctx.ShapeText(strconv.Itoa(count), s.Of(s.FontSize(9.5), s.FontWeight(700)), 0).Width
			countWidth = 4 + max(15, width+8)
		}
		chrome := pad + 4 + 14 + 20 + 1 + 25 + countWidth + 4*gap + 4
		return k.fitSearchTokens(ctx, readTokens(), rowSize().Width-chrome-120, gap)
	}, slices.Equal[[]SearchFieldToken])
	return fitted.Get, func() []SearchFieldToken {
		if len(fitted.Get()) == 0 {
			return readTokens()
		}
		return nil
	}
}

func bindSearchFieldShortcut(p TokenSearchFieldProps, disclosure bool, focusInput func()) {
	if !p.Unified && !disclosure || p.Disabled || p.ExternalShortcut {
		return
	}
	shortcut := ui.Ctrl
	if runtime.GOOS == "darwin" {
		shortcut = ui.Cmd
	}
	ui.Shortcut(shortcut, ui.KeyF, func() {
		if p.FilterOpen != nil {
			p.FilterOpen.Set(false)
		}
		focusInput()
	})
}

func (k Kit) searchFieldContents(p TokenSearchFieldProps, pal fldPal, visibleTokens, readTokens func() []SearchFieldToken, readCount func() int, active func() bool, disclosed *ui.Signal[bool], trigger *ui.Element, focusInput func()) (ui.Element, *ui.TextInputElement) {
	ui.For(visibleTokens, func(token SearchFieldToken) SearchFieldToken { return token }, func(token SearchFieldToken) {
		k.SearchToken(SearchTokenProps{Field: token.Field, Value: token.Value, Kind: token.Kind, RemoveLabel: token.RemoveLabel,
			OnRemove: func() {
				if p.OnRemoveToken != nil {
					p.OnRemoveToken(token.ID)
				}
			},
		})
	})
	editor := ui.TextInputBase(p.Value).Placeholder(func() string {
		if len(readTokens()) > 0 {
			return ""
		}
		return p.Placeholder
	}).OnSubmit(p.OnSubmit)
	input := fldBareInput(editor.Element.Key("input").Role(ui.RoleComboBox).Label(p.Label).Disabled(func() bool {
		return p.Disabled || !disclosed.Get()
	}), pal, p.Placeholder)
	minWidth := float32(64)
	if p.Unified {
		minWidth = 44
		if p.Compact {
			minWidth = 28
		}
	}
	input.Style(s.MinWidth(minWidth))
	k.searchEditor(ui.Current(), editor, p, disclosed, trigger)
	if p.ShortcutHint != "" && (!p.Unified || !p.Compact) {
		ui.Show(func() bool { return !active() }, func() { k.searchShortcutHint(p, pal) })
	}
	if p.ClearLabel != "" {
		ui.Show(active, func() {
			clearButton := ui.ButtonBase().Key("clear").Label(p.ClearLabel).KeepFocus().
				Style(s.Width(20), s.Height(20), s.Radius(10), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
					s.Background(pal.fill), s.TextColor(pal.fg))
			clearButton.Children(func() { k.Icon(IconDismiss, 10) })
			clearButton.OnClick(p.OnClear)
		})
	}
	if p.Unified && p.FilterPanel != nil {
		k.searchFilterButton(p, readCount, focusInput)
	}
	return input, editor
}

func handleSearchFieldFocus(p TokenSearchFieldProps, disclosure bool, active func() bool, disclosed *ui.Signal[bool], focused bool) {
	if p.Open != nil {
		if !focused || !p.Unified {
			p.Open.Set(focused)
		}
	}
	if focused && p.Unified && p.FilterOpen != nil {
		p.FilterOpen.Set(false)
	}
	if disclosure && !focused && !ui.Untrack(active) {
		disclosed.Set(false)
	}
	if p.OnFocus != nil {
		p.OnFocus(focused)
	}
}

func (k Kit) searchEditor(ctx *ui.Context, editor *ui.TextInputElement, p TokenSearchFieldProps, disclosed *ui.Signal[bool], trigger *ui.Element) {
	var cancelSelection func()
	selection := func() {
		if p.OnSelectionChange == nil || cancelSelection != nil {
			return
		}
		cancelSelection = ctx.After(0, func() {
			cancelSelection = nil
			if editor.Focused() {
				start, end := editor.TextSelection()
				p.OnSelectionChange(start, end)
			}
		})
	}
	ui.OnCleanup(func() {
		if cancelSelection != nil {
			cancelSelection()
		}
	})
	editor.OnPointer(func(event ui.PointerEvent) {
		if event.Kind == ui.PointerRelease {
			selection()
		}
	})
	editor.OnChange(func() {
		if p.Open != nil && !p.Unified && p.OnKey == nil {
			p.Open.Set(true)
		}
		if p.OnChange != nil {
			p.OnChange()
		}
		selection()
	})
	editor.OnTextKey(func(key ui.TextKey) bool { return handleSearchEditorKey(selection, p, editor, trigger, disclosed, key) })
}

func handleSearchEditorKey(selection func(), p TokenSearchFieldProps, editor *ui.TextInputElement, trigger *ui.Element, disclosed *ui.Signal[bool], key ui.TextKey) bool {
	selection()
	escape := key.Key == ui.KeyEscape && key.Mods == 0
	if escape && p.Unified && p.FilterOpen != nil && p.FilterOpen.Peek() {
		p.FilterOpen.Set(false)
		return true
	}
	if p.OnKey != nil {
		start, end := editor.TextSelection()
		if p.OnKey(SearchFieldKey{Key: key.Key, Mods: key.Mods, Text: key.Text(), Start: start, End: end}) {
			return true
		}
	}
	if !escape {
		return false
	}
	if p.Unified {
		if p.Open != nil && p.Open.Peek() && p.OnClear != nil {
			p.OnClear()
			return true
		}
		if p.OnExit != nil {
			p.OnExit()
			return true
		}
	}
	if trigger.Valid() {
		disclosed.Set(false)
		trigger.Focus()
		return true
	}
	return false
}

func (k Kit) searchPopup(row, input ui.Element, p TokenSearchFieldProps, pal fldPal, filterOpen func() bool, hidden func() []SearchFieldToken) {
	suggestions := p.ReadSuggestions
	if suggestions == nil {
		suggestions = func() []SearchSuggestion { return p.Suggestions }
	}
	feedback := p.ReadFeedback
	if feedback == nil {
		feedback = func() string { return p.Feedback }
	}
	useSuggestions := func() bool {
		return input.Focused() && (p.Open == nil || p.Open.Get()) && (len(suggestions()) > 0 || feedback() != "")
	}
	desired := func() bool { return useSuggestions() || filterOpen() }
	open := ui.NewSignal(false)
	ui.Watch(desired, func(on, _ bool) { open.Set(on) })
	ui.Watch(open.Get, func(on, wasOpen bool) {
		if on || !wasOpen || !desired() {
			return
		}
		if p.Open != nil {
			p.Open.Set(false)
		}
		if p.FilterOpen != nil {
			p.FilterOpen.Set(false)
		}
	})
	ctx := ui.Current()
	ui.PopoverBase(row, open, func(panel ui.Element) {
		k.fldPopup(panel, pal, 0)
		panel.Style(s.MinWidth(func() float32 {
			width := float32(280)
			if filterOpen() && !useSuggestions() {
				width = 356
			}
			return min(width, max(240, ctx.Size().Get().Width-24))
		}), s.MaxWidth(func() float32 { return max(240, ctx.Size().Get().Width-24) }))
		ui.Show(useSuggestions, func() {
			k.Scroll().Key("suggestion-scroll").Style(s.MaxHeight(360), s.MinHeight(0)).Children(func() {
				k.fldSuggestions(suggestions, suggestCfg{label: p.Label, footer: p.SuggestionsFooter,
					feedback: feedback, hi: p.Highlighted, onSelect: p.OnSelect})
			})
		}, func() {
			if p.FilterPanel != nil {
				ui.Dynamic(func() { p.FilterPanel(hidden()) })
			}
		})
	}, ui.Placement{MatchWidth: true})
}

func (k Kit) searchFilterButton(p TokenSearchFieldProps, count func() int, focusInput func()) {
	ui.Box().Key("filter-separator").Style(s.Width(1), s.Height(14), s.Background(k.Color("separator-border")), s.NoShrink(true)).AccessHidden(true)
	label := p.FilterLabel
	if label == "" {
		label = "Filters"
	}
	active := func() bool { return count() > 0 || p.FilterOpen.Get() }
	ink := k.Color("accent-500")
	button := ui.ButtonBase().Key("filter-button").Label(label).Tooltip(label).KeepFocus().Expanded(p.FilterOpen).
		Style(s.Height(24), s.MinWidth(24), s.PaddingX(6), s.Radius(6), s.Gap(4), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			s.TextColor(k.Color("text-secondary")), s.Hover(s.Background(k.Color("background-tertiary-default")), s.TextColor(k.Color("text-primary"))),
			s.Dynamic(func() s.Attr {
				if active() {
					return s.Of(s.Background(ink.Alpha(.12)), s.TextColor(ink))
				}
				return s.Attr{}
			}))
	button.Children(func() {
		k.Icon(IconFilter, 13)
		k.searchCount(count, ink)
	})
	button.OnClick(func() {
		on := !p.FilterOpen.Peek()
		p.FilterOpen.Set(on)
		if on && p.Open != nil {
			p.Open.Set(false)
		} else if !on && p.NarrowTakeover {
			focusInput()
		}
	})
}

func (k Kit) unifiedSearchSurface(row, input ui.Element, filterOpen func() bool) {
	bg := k.Color("background-secondary-default")
	hover := k.Color("background-tertiary-default")
	focus := k.Color("background-primary-default")
	if k.Dark {
		bg, focus = focus, bg
		hover = bg.MixOklab(k.Color("background-quaternary-default"), .25)
	}
	row.Style(s.Radius(9), s.Background(bg), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")),
		s.Hover(s.Background(hover), s.BorderColor(k.Color("border-button-hover"))),
		s.Dynamic(func() s.Attr {
			if input.Focused() || filterOpen() {
				return s.Of(s.Background(focus), s.BorderWidth(1.25), s.BorderColor(k.Color("accent-500")))
			}
			return s.Attr{}
		}))
}

func (k Kit) searchShortcutHint(p TokenSearchFieldProps, pal fldPal) {
	if keycap.Mac {
		ui.Text(keycap.Compact(p.ShortcutHint)).Key("hint").Style(s.FontSize(11.5), s.TextColor(pal.hint), s.SingleLine(true), s.NoShrink(true))
		return
	}
	if !p.Unified {
		ui.Text(p.ShortcutHint).Key("hint").Style(s.FontSize(pal.size-2), s.TextColor(pal.hint))
		return
	}
	ui.Box().Key("hint").AccessHidden(true).Style(s.Padding(1.5, 5), s.Radius(5), s.Background(k.surfaceSolid()),
		s.BorderWidth(1), s.BorderColor(k.Color("separator-border")), s.NoShrink(true)).Children(func() {
		ui.Text(p.ShortcutHint).Style(s.FontSize(10), s.FontWeight(500), s.TextColor(k.ControlInk()), s.NoWrap(true))
	})
}

func (k Kit) searchGlyph(loading func() bool, ink s.Color, size float32) {
	ui.Show(loading, func() {
		ui.Spinner().Key("glyph-spin").AccessHidden(true).Style(s.Width(size), s.Height(size), s.TextColor(k.Color("accent-500")), s.NoShrink(true))
	}, func() {
		k.Icon(IconSearch, size).Key("glyph").AccessHidden(true).Style(s.TextColor(ink), s.NoShrink(true))
	})
}

func (k Kit) searchCount(count func() int, ink s.Color) {
	ui.Show(func() bool { return count() > 0 }, func() {
		ui.Box().Key("count").AccessHidden(true).Style(s.MinWidth(15), s.Height(15), s.PaddingX(4), s.Radius(7.5),
			s.Align(s.Center), s.Justify(s.Center), s.Background(ink)).Children(func() {
			ui.Text(func() string { return strconv.Itoa(count()) }).Style(s.FontSize(9.5), s.FontWeight(700),
				s.TextColor(k.Color("text-on-accent")), s.NoWrap(true))
		})
	})
}

func (k Kit) collapsedSearch(p TokenSearchFieldProps, active func() bool, filterCount func() int, loading func() bool) ui.Element {
	row := ui.Row().Role(ui.RoleSearch).Style(s.Align(s.Center), s.NoShrink(true))
	row.Children(func() {
		count := func() int {
			n := filterCount()
			if p.Value.Get() != "" {
				n++
			}
			return n
		}
		hasActive := func() bool { return active() || count() > 0 }
		ink := k.Color("accent-500")
		hoverBg, pressBg := s.RGB(243, 243, 246), s.RGB(236, 236, 240)
		if k.Dark {
			hoverBg, pressBg = s.RGBA(255, 255, 255, .06), s.RGBA(255, 255, 255, .10)
		}
		button := ui.ButtonBase().Key("search-trigger").Label(p.Label).Disabled(p.Disabled).DimDisabled(false).
			FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2).
			Style(s.Align(s.Center), s.Justify(s.Center), s.Radius(7), s.NoShrink(true), s.Height(28),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: time.Duration(boardui.Number("return-ms")) * time.Millisecond, Ease: ui.EaseOut}, Pose: true}),
				s.Pressed(s.Scale(boardui.Number("press-scale")), ui.Animate(&ui.Transition{
					Animation: ui.Animation{Duration: time.Duration(boardui.Number("press-ms")) * time.Millisecond, Ease: ui.EaseOut}, Pose: true})),
				s.Dynamic(func() s.Attr {
					if hasActive() {
						return s.Of(s.Padding(0, 7), s.Gap(5), s.Background(ink.Alpha(.12)), s.BorderWidth(1), s.BorderColor(ink.Alpha(.32)),
							s.TextColor(ink), s.Hover(s.Background(ink.Alpha(.18))), s.Pressed(s.Background(ink.Alpha(.22))))
					}
					fg := k.Color("foreground-icon-primary")
					return s.Of(s.Width(28), s.TextColor(k.Color("foreground-icon-secondary")),
						s.Hover(s.Background(hoverBg), s.TextColor(fg)), s.Pressed(s.Background(pressBg), s.TextColor(fg)))
				}))
		tipText := func() string {
			if hasActive() {
				tip := p.ActiveTooltip
				if p.ReadActiveTooltip != nil {
					tip = p.ReadActiveTooltip()
				}
				if tip != "" {
					return tip
				}
			}
			if p.ShortcutHint != "" && p.Label != "" {
				return p.Label + " (" + p.ShortcutHint + ")"
			}
			return p.Label
		}
		if keycap.Mac && p.ShortcutHint != "" {
			ui.TooltipBase(button, tipText, func(tip ui.Element) {
				k.tooltipSurface(tip)
				tip.Children(func() { ui.DynamicOn(tipText, func(text string) { k.tooltipLabel(text, p.ShortcutHint) }) })
			})
		} else {
			button.Tooltip(tipText)
		}
		button.OnClick(p.OnExpand)
		if p.Disabled {
			button.Style(s.Opacity(.35))
		}
		button.Children(func() {
			ui.Show(hasActive, func() {
				k.searchGlyph(loading, ink, 14)
				k.searchCount(count, ink)
			}, func() { k.searchGlyph(loading, k.Color("foreground-icon-secondary"), 15) })
		})
		if p.ReturnFocus {
			button.AutoFocus()
		}
	})
	return row
}

// fitSearchTokens preserves the complete filter set when the available field is narrow.
func (k Kit) fitSearchTokens(c *ui.Context, tokens []SearchFieldToken, budget, gap float32) []SearchFieldToken {
	if len(tokens) == 0 || budget <= 0 {
		return nil
	}
	_, _, size := k.fldChipMetrics()
	valueStyle := s.Of(s.FontSize(size), s.FontWeight(600))
	fieldStyle := s.FontSize(size)
	fits := func(list []SearchFieldToken) bool {
		width := float32(0)
		for _, token := range list {
			width += c.ShapeText(token.Value, valueStyle, 0).Width + gap + 2
			if token.Field != "" {
				width += c.ShapeText(token.Field, fieldStyle, 0).Width + 4
			}
			if token.RemoveLabel != "" {
				width += 9 + 3 + 4 + 18
			} else {
				width += 18
			}
		}
		return width <= budget
	}
	if fits(tokens) {
		return tokens
	}
	short := slices.Clone(tokens)
	for i := range short {
		short[i].Field = ""
		if short[i].Kind == SearchKindSource {
			short[i].Value = "@" + short[i].Value
		}
	}
	if fits(short) {
		return short
	}
	return nil
}
