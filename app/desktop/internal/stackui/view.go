package stackui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/stack"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

const (
	stackShadowPadX   = 16
	stackShadowPadTop = 6
	stackShadowPadBot = 18
	catPerchHeight    = CatGridH * CatPixelDIP // 28 DIP
	catOverlapDIP     = 4                      // front paws overlap card top rim
	cursorCardWidth   = 264
	cursorCardHeight  = 112
	stackDeckOffsetX  = 10 // up to 2 back cards peeking 5 DIP / 10 DIP to bottom-right
	stackDeckOffsetY  = 10
	controlBarWidth   = 540
)

// Callbacks handles clicks on the fallback bottom control bar.
type Callbacks struct {
	OnPrev   func()
	OnNext   func()
	OnPaste  func()
	OnSkip   func()
	OnExit   func()
	OnLayout func(ui.Rect)
}

type stackPalette struct {
	cue        cue.Palette
	cardBg     style.Color
	backCardBg style.Color
	border     style.Color
	dashed     style.Color
	warnBg     style.Color
	warnFg     style.Color
	white      style.Color
}

func paletteFor(dark bool) stackPalette {
	cp := cue.PaletteFor(dark)
	if dark {
		return stackPalette{
			cue:        cp,
			cardBg:     style.RGBA(28, 30, 36, 0.94),
			backCardBg: style.RGBA(38, 41, 49, 0.84),
			border:     style.RGBA(255, 255, 255, 0.13),
			dashed:     style.RGBA(255, 255, 255, 0.28),
			warnBg:     style.RGBA(245, 158, 11, 0.18),
			warnFg:     style.RGB(251, 191, 36),
			white:      style.RGB(255, 255, 255),
		}
	}
	return stackPalette{
		cue:        cp,
		cardBg:     style.RGBA(255, 255, 255, 0.96),
		backCardBg: style.RGBA(243, 244, 248, 0.92),
		border:     style.RGBA(15, 23, 42, 0.12),
		dashed:     style.RGBA(15, 23, 42, 0.26),
		warnBg:     style.RGBA(245, 158, 11, 0.14),
		warnFg:     style.RGB(180, 83, 9),
		white:      style.RGB(255, 255, 255),
	}
}

// WindowSize computes the transparent stage dimensions for the current mode.
func WindowSize(mode stack.DisplayMode, snap stack.Snapshot) (int, int) {
	if mode == stack.DisplayControlBar {
		return controlBarWidth + 2*cue.ShadowPadX, cue.ShadowPadTop + catPerchHeight - catOverlapDIP + cue.PillHeight + cue.ShadowPadBottom
	}
	cardH := 92
	if len(snap.Items) > 0 {
		cardH = cursorCardHeight + stackDeckOffsetY
	}
	return cursorCardWidth + stackDeckOffsetX + 2*stackShadowPadX, stackShadowPadTop + catPerchHeight - catOverlapDIP + cardH + stackShadowPadBot
}

// ViewState binds retained overlay controls to the active frame.
type ViewState struct {
	Mode     *ui.Signal[stack.DisplayMode]
	Snapshot *ui.Signal[stack.Snapshot]
	Cat      *ui.Signal[CatFrame]
}

// NewViewState initializes the overlay on the UI thread.
func NewViewState(mode stack.DisplayMode, snap stack.Snapshot, cat CatFrame) ViewState {
	return ViewState{
		Mode:     ui.NewSignal(mode),
		Snapshot: ui.NewSignalFunc(snap, nil),
		Cat:      ui.NewSignal(cat),
	}
}

// Render builds a fixed snapshot of the cursor deck or the clickable control bar.
func Render(mode stack.DisplayMode, snap stack.Snapshot, catFrame CatFrame, lang string, cb Callbacks) {
	NewViewState(mode, snap, catFrame).Render(lang, cb)
}

// RenderLive binds the cursor deck and control bar to the active overlay state.
func RenderLive(mode *ui.Signal[stack.DisplayMode], snap *ui.Signal[stack.Snapshot], cat *ui.Signal[CatFrame], lang string, cb Callbacks) {
	ViewState{Mode: mode, Snapshot: snap, Cat: cat}.Render(lang, cb)
}

// Render draws the current cursor deck or control bar.
func (state ViewState) Render(lang string, cb Callbacks) {
	c := ui.Current()
	th := *c.Theme()
	th.Background = style.Transparent
	c.SetTheme(&th)
	p := paletteFor(th.Dark)
	tr := func(s string) string { return i18n.Translate(lang, s) }
	ui.DynamicOn(state.Mode.Get, func(mode stack.DisplayMode) {
		if mode == stack.DisplayControlBar {
			renderControlBar(p, state, tr, cb)
		} else {
			renderCursorStack(p, state, tr)
		}
	})
}

func renderCursorStack(p stackPalette, state ViewState, tr func(string) string) {
	dark := ui.Current().Theme().Dark
	ui.Column().Key("stack-cursor-root").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(stackShadowPadTop, stackShadowPadX, stackShadowPadBot, stackShadowPadX), style.Align(style.Center)).
		Children(func() {
			renderPerchedCat(state.Cat, dark)
			ui.Dynamic(func() { renderCursorCards(p, state.Snapshot.Get(), tr) })
		})
}

func renderCursorCards(p stackPalette, snap stack.Snapshot, tr func(string) string) {
	cp := p.cue
	if snap.Completed() {
		card := ui.Column().Key("stack-done-card").Style(style.Width(cursorCardWidth), style.Padding(12, 14), style.Radius(12), style.Background(p.cardBg), style.BorderWidth(1), style.BorderColor(cp.Accent500), style.Gap(4), style.Align(style.Center))
		card.Children(func() {
			ui.Text(tr("顺序粘贴已完成")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(cp.TextPrimary))
		})
		return
	}
	if len(snap.Items) == 0 {
		renderEmptyCursorCard(p, snap, tr)
		return
	}

	// Bottom-right stacked deck showing at most 3 cards (top card + up to 2 back cards).
	top := snap.Items[min(max(0, snap.Index), len(snap.Items)-1)]
	deck := ui.Column().Key("stack-deck").Style(style.Width(cursorCardWidth+stackDeckOffsetX), style.Height(cursorCardHeight+stackDeckOffsetY))
	deck.Children(func() {
		if len(snap.Items) >= 3 {
			ui.Column().Key("stack-back-2").Style(style.Position(style.Absolute), style.Left(stackDeckOffsetX), style.Top(stackDeckOffsetY), style.Width(cursorCardWidth), style.Height(cursorCardHeight), style.Radius(12), style.Background(p.backCardBg), style.BorderWidth(1), style.BorderColor(p.border), style.Opacity(.62))
		}
		if len(snap.Items) >= 2 {
			ui.Column().Key("stack-back-1").Style(style.Position(style.Absolute), style.Left(stackDeckOffsetX/2), style.Top(stackDeckOffsetY/2), style.Width(cursorCardWidth), style.Height(cursorCardHeight), style.Radius(12), style.Background(p.backCardBg), style.BorderWidth(1), style.BorderColor(p.border), style.Opacity(.84))
		}
		card := ui.Column().Key("stack-top-card").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(cursorCardWidth), style.Height(cursorCardHeight), style.Padding(10, 12), style.Radius(12), style.Background(p.cardBg), style.BorderWidth(1), style.BorderColor(p.border), style.Gap(5))
		card.Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
				ui.Row().Style(style.Padding(1, 6), style.Radius(999), style.Background(cp.AccentSoft)).Children(func() {
					ui.Textf("%d / %d", snap.Index+1, len(snap.Items)).Style(style.FontSize(10.5), style.FontWeight(600), style.TextColor(cp.Accent500))
				})
				if top.Kind != "" {
					ui.Text(top.Kind).Style(style.FontSize(10.5), style.TextColor(cp.TextSecondary))
				}
				ui.Spacer()
				if keycap.Mac {
					if hint := macPasteHint(snap); hint != "" {
						ui.Text(hint).Style(style.FontSize(11), style.TextColor(cp.TextSecondary), style.SingleLine(true))
					}
				} else {
					ui.Text(pasteShortcutHint(snap.PasteInterceptActive)).Style(style.FontSize(10.5), style.TextColor(cp.TextSecondary))
				}
			})
			ui.Text(singleLinePreview(top.Title)).Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(cp.TextPrimary), style.Width(style.Fill), style.MaxLines(2))
			if len(snap.Items) > 1 {
				nextItem := snap.Items[(snap.Index+1)%len(snap.Items)]
				ui.Text(tr("下一张：")+singleLinePreview(nextItem.Title)).Style(style.FontSize(11), style.TextColor(cp.TextSecondary), style.Width(style.Fill), style.MaxLines(1))
			}
			if snap.Error != "" {
				ui.Text(snap.Error).Style(style.FontSize(10.5), style.TextColor(cp.ErrFg), style.Background(cp.ErrBg), style.Radius(5), style.Padding(2, 6), style.Width(style.Fill), style.MaxLines(1))
			} else if snap.Full {
				ui.Text(tr("队列已满，新复制将不再入栈")).Style(style.FontSize(10.5), style.TextColor(p.warnFg), style.Background(p.warnBg), style.Radius(5), style.Padding(2, 6), style.Width(style.Fill))
			}
		})
	})
}

func renderEmptyCursorCard(p stackPalette, snap stack.Snapshot, tr func(string) string) {
	cp := p.cue
	card := ui.Column().Key("stack-empty-card").Style(style.Width(cursorCardWidth), style.Padding(12, 14), style.Radius(12), style.Background(p.cardBg), style.Gap(5))
	card.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
		pt.StrokeDashed(rc, p.dashed, 12, 1.2)
	})
	card.Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(6)).Children(func() {
			ui.Text(tr("等待复制…")).Style(style.FontSize(12.5), style.FontWeight(600), style.TextColor(cp.TextPrimary), style.Grow(1))
			ui.Textf("0 / %d", max(1, snap.Capacity)).Style(style.FontSize(11), style.TextColor(cp.TextSecondary))
		})
		ui.Text(tr("复制内容将自动按顺序加入待粘队列")).Style(style.FontSize(11), style.TextColor(cp.TextSecondary), style.MaxLines(2))
		if keycap.Mac {
			if snap.ShortcutsActive && snap.ExitKey != "" {
				ui.Text(keycap.Accelerator(snap.ExitKey)+" "+tr("退出")).Style(style.FontSize(11), style.TextColor(cp.TextSecondary))
			}
		} else {
			ui.Text("Esc "+tr("退出")).Style(style.FontSize(10.5), style.TextColor(cp.TextSecondary))
		}
	})
}

func renderControlBar(p stackPalette, state ViewState, tr func(string) string, cb Callbacks) {
	cp := p.cue
	c := ui.Current()
	completed := ui.NewMemo(func() bool { return state.Snapshot.Get().Completed() })
	root := ui.Column().Key("stack-bar-root").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(cue.ShadowPadTop, cue.ShadowPadX, cue.ShadowPadBottom, cue.ShadowPadX), style.Align(style.Center))
	root.Children(func() {
		renderPerchedCat(state.Cat, c.Theme().Dark)

		bar := ui.Row().Key("stack-bar-pill").
			Role(ui.RoleToolbar).
			Label(tr("悬浮模式")).
			Style(style.Width(controlBarWidth), style.Height(cue.PillHeight), style.Padding(5, 6, 5, 6), style.Gap(6), style.Align(style.Center), style.NoShrink(true),
				style.Radius(cue.PillHeight/2), style.Background(cp.CueBg), style.BorderWidth(1), style.BorderColor(cp.CueBorder),
				style.Shadow(
					style.BoxShadow{Y: 1, Color: cp.CueHighlight, Inset: true},
					style.BoxShadow{Y: cp.ShadowFarY, Blur: cp.ShadowFarBlur, Color: cp.ShadowFar},
					style.BoxShadow{Y: cp.ShadowNearY, Blur: cp.ShadowNearBlur, Color: cp.ShadowNear},
				))
		wash := ui.NewMemo(func() style.Color {
			if completed.Get() {
				return cp.OkWash
			}
			if state.Snapshot.Get().Error != "" {
				return cp.ErrBg
			}
			return style.Transparent
		})
		bar.Draw(func(pt *ui.Painter, r ui.Rect) {
			color := wash.Peek()
			if color.A != 0 {
				pt.Clip(r, cue.PillHeight/2, func() { pt.Fill(r, color, 0) })
			}
		})
		ui.Watch(wash.Get, func(_, _ style.Color) { bar.Repaint() })

		bar.Children(func() {
			ui.Show(completed, func() { renderCueCompletedLayer(p, tr) }, func() {
				ui.Dynamic(func() {
					snap := state.Snapshot.Get()
					renderCueIndexBadge(p, snap)
					renderCueInfoStack(p, snap, tr)
				})

				renderBarDivider("bar-sep-1", cp.BorderStrong)
				ui.Show(func() bool { return len(state.Snapshot.Get().Items) >= 2 }, func() {
					renderCueIconButton(p, "bar-prev", tr("上一张"), chevronLeftIconSVG(), 14, cb.OnPrev)
					renderCueIconButton(p, "bar-next", tr("下一张"), chevronRightIconSVG(), 14, cb.OnNext)
				})

				hasItems := ui.NewMemo(func() bool { return len(state.Snapshot.Get().Items) > 0 })
				renderCuePasteButton(p, hasItems, state.Snapshot, tr, cb.OnPaste)
				renderCueGhostButton(p, "bar-skip", tr("跳过"), func() bool { return !hasItems.Get() }, cb.OnSkip)
				renderBarDivider("bar-sep-2", cp.BorderStrong)
			})
			renderCueIconButton(p, "bar-exit", tr("退出"), closeIconSVG(), 12, cb.OnExit)
		})

		if cb.OnLayout != nil {
			ui.Watch(bar.Size().Get, func(size, _ ui.Size) {
				if size.Width > 0 && size.Height > 0 {
					cb.OnLayout(bar.LayoutBounds())
				}
			})
		}
	})
}

func renderBarDivider(key string, color style.Color) {
	ui.Box().Key(key).
		Style(style.Width(1), style.Height(cue.DividerHeight), style.Margin(0, 2, 0, 2), style.NoShrink(true), style.Background(color))
}

func renderCueCompletedLayer(p stackPalette, tr func(string) string) {
	cp := p.cue
	ui.Row().Key("bar-done-badge").
		Style(style.Width(cue.CircularButtonSize), style.Height(cue.CircularButtonSize), style.Radius(cue.CircularButtonSize/2), style.Background(cp.OkBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Scale(1.04)).
		Children(func() {
			ui.Icon(checkIconSVG()).Key("bar-done-ico").
				Style(style.Width(15), style.Height(15), style.TextColor(cp.OkFg), style.NoShrink(true)).
				AccessHidden(true)
		})
	ui.Text(tr("顺序粘贴已完成")).
		Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(cp.TextPrimary), style.Grow(1), style.SingleLine(true))
}

func renderCueIndexBadge(p stackPalette, snap stack.Snapshot) {
	cp := p.cue
	badgeBg := cp.AccentSoft
	badgeFg := cp.Accent500
	label := fmt.Sprintf("%d/%d", snap.Index+1, len(snap.Items))
	switch {
	case len(snap.Items) == 0:
		label = "0"
		badgeFg = cp.TextSecondary
		badgeBg = cp.SubtleHover
	case snap.Error != "":
		badgeBg = cp.ErrBg
		badgeFg = cp.ErrFg
	case snap.Full:
		badgeBg = p.warnBg
		badgeFg = p.warnFg
	}
	ui.Row().Key("bar-index-badge").
		Style(style.MinWidth(cue.CircularButtonSize), style.Height(cue.CircularButtonSize), style.Padding(0, 6, 0, 6), style.Radius(cue.CircularButtonSize/2), style.Background(badgeBg), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true)).
		Children(func() {
			ui.Text(label).
				Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(600), style.TextColor(badgeFg), style.SingleLine(true))
		})
}

func renderCueInfoStack(p stackPalette, snap stack.Snapshot, tr func(string) string) {
	cp := p.cue
	ui.Column().Key("bar-info").
		Style(style.Grow(1), style.MinWidth(0), style.Height(cue.PrimaryButtonHeight), style.Gap(1), style.Justify(style.Center)).
		Children(func() {
			if len(snap.Items) == 0 {
				ui.Text(tr("等待复制…")).
					Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(cp.TextPrimary), style.Width(style.Fill), style.MaxLines(1))
				ui.Text(tr("复制内容将自动按顺序加入待粘队列")).
					Style(style.FontSize(10.5), style.TextColor(cp.TextSecondary), style.Width(style.Fill), style.MaxLines(1))
				return
			}
			top := snap.Items[min(max(0, snap.Index), len(snap.Items)-1)]
			ui.Text(singleLinePreview(top.Title)).
				Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(cp.TextPrimary), style.Width(style.Fill), style.MaxLines(1))
			sub := tr("最后一张")
			subColor := cp.TextSecondary
			if snap.Error != "" {
				sub = snap.Error
				subColor = cp.ErrFg
			} else if snap.Full {
				sub = tr("队列已满，新复制将不再入栈")
				subColor = p.warnFg
			} else if len(snap.Items) > 1 {
				nextItem := snap.Items[(snap.Index+1)%len(snap.Items)]
				sub = tr("下一张：") + singleLinePreview(nextItem.Title)
			}
			ui.Text(sub).
				Style(style.FontSize(10.5), style.TextColor(subColor), style.Width(style.Fill), style.MaxLines(1))
		})
}

func renderCuePasteButton(p stackPalette, hasItems *ui.Memo[bool], snap *ui.Signal[stack.Snapshot], tr func(string) string, onPaste func()) {
	cp := p.cue
	ui.ButtonBase().Key("bar-paste").
		Label(tr("粘贴")).
		KeepFocus().
		Disabled(func() bool { return !hasItems.Get() }).
		Style(style.Height(cue.PrimaryButtonHeight),
			style.PaddingLeft(12), style.PaddingRight(func() float32 {
				if hasItems.Get() {
					return 11
				}
				return 12
			}),
			style.Radius(cue.PrimaryButtonHeight/2), style.Direction(style.Horizontal), style.Gap(7),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
			style.Background(cp.Accent500), style.Hover(style.Background(cp.Accent600)),
			style.Pressed(style.Scale(0.98)), style.Disabled(style.Opacity(.38))).
		OnClick(func() {
			if onPaste != nil {
				onPaste()
			}
		}).
		Children(func() {
			ui.Icon(pasteIconSVG()).Key("bar-paste-ico").
				Style(style.Width(14), style.Height(14), style.TextColor(p.white), style.NoShrink(true)).
				AccessHidden(true)
			ui.Text(tr("粘贴")).
				Style(style.FontSize(12.5), style.FontWeight(500), style.TextColor(p.white), style.SingleLine(true))
			ui.Show(hasItems, func() {
				if keycap.Mac {
					ui.DynamicOn(func() string { return macPasteHint(snap.Get()) }, func(hint string) {
						if hint != "" {
							ui.Text(hint).Style(style.FontSize(11), style.TextColor(p.white.Alpha(.88)), style.SingleLine(true))
						}
					})
				} else {
					ui.Row().Key("bar-paste-keycap").
						Style(style.Padding(2, 6, 2, 6), style.Radius(999), style.Background(cp.KeycapBg),
							style.BorderWidth(1), style.BorderColor(cp.KeycapBorder), style.Align(style.Center),
							style.Justify(style.Center), style.NoShrink(true)).
						Children(func() {
							ui.Text(func() string { return pasteShortcutHint(snap.Get().PasteInterceptActive) }).
								Style(style.Font("monospace"), style.FontSize(10.5), style.FontWeight(500), style.TextColor(p.white), style.SingleLine(true))
						})
				}
			})
		})
}

func renderCueIconButton(p stackPalette, key, label string, svg *ui.SVG, iconSize int, onClick func()) {
	cp := p.cue
	hovered := ui.NewSignal(false)
	ui.ButtonBase().Key(key).
		Label(label).
		KeepFocus().
		Style(style.Width(cue.CircularButtonSize), style.Height(cue.CircularButtonSize), style.Radius(cue.CircularButtonSize/2),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
			style.Hover(style.Background(cp.SubtleHover)), style.Pressed(style.Scale(0.95))).
		OnHover(hovered.Set).
		OnClick(func() {
			if onClick != nil {
				onClick()
			}
		}).
		Children(func() {
			ui.Icon(svg).Key(key+"-ico").
				Style(style.Width(iconSize), style.Height(iconSize), style.NoShrink(true), style.TextColor(func() style.Color {
					if hovered.Get() {
						return cp.TextPrimary
					}
					return cp.TextSecondary
				})).
				AccessHidden(true)
		})
}

func renderCueGhostButton(p stackPalette, key, label string, disabled func() bool, onClick func()) {
	cp := p.cue
	ui.ButtonBase().Key(key).
		Label(label).
		KeepFocus().
		Disabled(disabled).
		Style(style.Height(cue.PrimaryButtonHeight), style.Padding(0, 10, 0, 10), style.Radius(cue.PrimaryButtonHeight/2),
			style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Cursor(style.CursorPointer),
			style.Hover(style.Background(cp.SubtleHover)), style.Pressed(style.Scale(0.98)), style.Disabled(style.Opacity(.35))).
		OnClick(func() {
			if onClick != nil {
				onClick()
			}
		}).
		Children(func() {
			ui.Text(label).
				Style(style.FontSize(12.5), style.FontWeight(400), style.TextColor(cp.TextPrimary), style.SingleLine(true))
		})
}

func renderPerchedCat(frame *ui.Signal[CatFrame], dark bool) {
	w := float32(CatGridW * CatPixelDIP)
	h := float32(catPerchHeight - catOverlapDIP)
	cat := ui.Row().Key("pixel-cat").Style(style.Width(w), style.Height(h), style.NoShrink(true)).PassThrough(true).AccessHidden(true)
	cat.Draw(func(pt *ui.Painter, rc ui.Rect) {
		DrawPixelCat(pt, ui.Point{X: rc.X, Y: rc.Y}, CatPixelDIP, frame.Peek(), dark)
	})
	ui.Watch(frame.Get, func(_, _ CatFrame) { cat.Repaint() })
}

var (
	stackIconsOnce  sync.Once
	stackIconsCache map[string]*ui.SVG
)

func loadStackIcons() map[string]*ui.SVG {
	stackIconsOnce.Do(func() {
		sources := map[string]string{
			"prev":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><polyline points="15 18 9 12 15 6"/></svg>`,
			"next":  `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.1" stroke-linecap="round" stroke-linejoin="round"><polyline points="9 18 15 12 9 6"/></svg>`,
			"paste": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect width="8" height="4" x="8" y="2" rx="1" ry="1"/><path d="M16 4h2a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2h2"/></svg>`,
			"check": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><polyline points="20 6 9 17 4 12"/></svg>`,
			"close": `<svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"><line x1="18" y1="6" x2="6" y2="18"/><line x1="6" y1="6" x2="18" y2="18"/></svg>`,
		}
		stackIconsCache = make(map[string]*ui.SVG, len(sources))
		for k, src := range sources {
			stackIconsCache[k] = ui.MustParseSVG([]byte(src))
		}
	})
	return stackIconsCache
}

func chevronLeftIconSVG() *ui.SVG  { return loadStackIcons()["prev"] }
func chevronRightIconSVG() *ui.SVG { return loadStackIcons()["next"] }
func pasteIconSVG() *ui.SVG        { return loadStackIcons()["paste"] }
func checkIconSVG() *ui.SVG        { return loadStackIcons()["check"] }
func closeIconSVG() *ui.SVG        { return loadStackIcons()["close"] }

func singleLinePreview(s string) string {
	s = strings.TrimSpace(strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ", "\t", " ").Replace(s))
	if s == "" {
		return "—"
	}
	return s
}

func macPasteHint(snap stack.Snapshot) string {
	if snap.PasteInterceptActive {
		return "⌘V"
	}
	if !snap.ShortcutsActive {
		return ""
	}
	return keycap.Accelerator(snap.PasteKey)
}

func pasteShortcutHint(interceptActive bool) string {
	if interceptActive {
		return "Ctrl+V"
	}
	return "Ctrl+Alt+Shift+V"
}
