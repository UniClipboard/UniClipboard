package stackui

import (
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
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
	onLayout func(ui.Rect)
}

type stackPalette struct {
	cue        cue.Palette
	cardBg     ui.Color
	backCardBg ui.Color
	border     ui.Color
	dashed     ui.Color
	warnBg     ui.Color
	warnFg     ui.Color
	white      ui.Color
}

func paletteFor(dark bool) stackPalette {
	cp := cue.PaletteFor(dark)
	if dark {
		return stackPalette{
			cue:        cp,
			cardBg:     ui.RGBA(28, 30, 36, 0.94),
			backCardBg: ui.RGBA(38, 41, 49, 0.84),
			border:     ui.RGBA(255, 255, 255, 0.13),
			dashed:     ui.RGBA(255, 255, 255, 0.28),
			warnBg:     ui.RGBA(245, 158, 11, 0.18),
			warnFg:     ui.RGB(251, 191, 36),
			white:      ui.RGB(255, 255, 255),
		}
	}
	return stackPalette{
		cue:        cp,
		cardBg:     ui.RGBA(255, 255, 255, 0.96),
		backCardBg: ui.RGBA(243, 244, 248, 0.92),
		border:     ui.RGBA(15, 23, 42, 0.12),
		dashed:     ui.RGBA(15, 23, 42, 0.26),
		warnBg:     ui.RGBA(245, 158, 11, 0.14),
		warnFg:     ui.RGB(180, 83, 9),
		white:      ui.RGB(255, 255, 255),
	}
}

// WindowSize computes the transparent stage dimensions for the current mode.
func WindowSize(mode DisplayMode, snap stackhelper.Snapshot) (int, int) {
	if mode == DisplayControlBar {
		return controlBarWidth + 2*cue.ShadowPadX, cue.ShadowPadTop + catPerchHeight - catOverlapDIP + cue.PillHeight + cue.ShadowPadBottom
	}
	cardH := 92
	if len(snap.Items) > 0 {
		cardH = cursorCardHeight + stackDeckOffsetY
	}
	return cursorCardWidth + stackDeckOffsetX + 2*stackShadowPadX, stackShadowPadTop + catPerchHeight - catOverlapDIP + cardH + stackShadowPadBot
}

// Render builds either the cursor-following click-through stacked card or the
// clickable bottom control bar fallback.
func Render(c *ui.Context, mode DisplayMode, snap stackhelper.Snapshot, catFrame CatFrame, lang string, cb Callbacks) {
	// Keep the window root genuinely transparent so only the card, shadow, and
	// perched pixel cat paint over the OS desktop without a white outer box.
	th := *c.Theme()
	th.Background = ui.Transparent
	c.SetTheme(&th)

	p := paletteFor(th.Dark)
	tr := func(s string) string { return i18n.Translate(lang, s) }
	if mode == DisplayControlBar {
		renderControlBar(c, p, snap, catFrame, tr, cb)
		return
	}
	renderCursorStack(c, p, snap, catFrame, tr)
}

func renderCursorStack(c *ui.Context, p stackPalette, snap stackhelper.Snapshot, catFrame CatFrame, tr func(string) string) {
	cp := p.cue
	root := ui.Column(c.Key("stack-cursor-root")).Fill().Padding(stackShadowPadTop, stackShadowPadX, stackShadowPadBot, stackShadowPadX).AlignItems(ui.Center)
	root.Children(func() {
		renderPerchedCat(c, catFrame, c.Theme().Dark)
		if snap.LastEvent == stackhelper.EventCompleted && !snap.Active {
			card := ui.Column(c.Key("stack-done-card")).Width(cursorCardWidth).Padding(12, 14).Radius(12).Background(p.cardBg).Border(1, cp.Accent500).Gap(4).AlignItems(ui.Center)
			card.Children(func() {
				ui.Text(c, tr("顺序粘贴已完成")).FontSize(12.5).FontWeight(600).TextColor(cp.TextPrimary)
			})
			return
		}
		if len(snap.Items) == 0 {
			card := ui.Column(c.Key("stack-empty-card")).Width(cursorCardWidth).Padding(12, 14).Radius(12).Background(p.cardBg).Gap(5)
			card.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
				pt.StrokeDashed(rc, p.dashed, 12, 1.2)
			})
			card.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, tr("等待复制…")).FontSize(12.5).FontWeight(600).TextColor(cp.TextPrimary).Grow(1)
					ui.Text(c, fmt.Sprintf("0 / %d", max(1, snap.Capacity))).FontSize(11).TextColor(cp.TextSecondary)
				})
				ui.Text(c, tr("复制内容将自动按顺序加入待粘队列")).FontSize(11).TextColor(cp.TextSecondary).MaxLines(2)
				ui.Text(c, exitShortcutHint()).FontSize(10.5).TextColor(cp.TextSecondary)
			})
			return
		}

		// Bottom-right stacked deck showing at most 3 cards (top card + up to 2 back cards).
		top := snap.Items[min(max(0, snap.Index), len(snap.Items)-1)]
		deck := ui.Column(c.Key("stack-deck")).Size(cursorCardWidth+stackDeckOffsetX, cursorCardHeight+stackDeckOffsetY)
		deck.Children(func() {
			if len(snap.Items) >= 3 {
				ui.Column(c.Key("stack-back-2")).Absolute().Left(stackDeckOffsetX).Top(stackDeckOffsetY).Size(cursorCardWidth, cursorCardHeight).Radius(12).Background(p.backCardBg).Border(1, p.border).Opacity(.62)
			}
			if len(snap.Items) >= 2 {
				ui.Column(c.Key("stack-back-1")).Absolute().Left(stackDeckOffsetX/2).Top(stackDeckOffsetY/2).Size(cursorCardWidth, cursorCardHeight).Radius(12).Background(p.backCardBg).Border(1, p.border).Opacity(.84)
			}
			card := ui.Column(c.Key("stack-top-card")).Absolute().Left(0).Top(0).Size(cursorCardWidth, cursorCardHeight).Padding(10, 12).Radius(12).Background(p.cardBg).Border(1, p.border).Gap(5)
			card.Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Row(c).Padding(1, 6).Radius(999).Background(cp.AccentSoft).Children(func() {
						ui.Text(c, fmt.Sprintf("%d / %d", snap.Index+1, len(snap.Items))).FontSize(10.5).FontWeight(600).TextColor(cp.Accent500)
					})
					if top.Kind != "" {
						ui.Text(c, top.Kind).FontSize(10.5).TextColor(cp.TextSecondary)
					}
					ui.Spacer(c)
					ui.Text(c, pasteShortcutHint(snap.PasteInterceptActive)).FontSize(10.5).TextColor(cp.TextSecondary)
				})
				ui.Text(c, singleLinePreview(top.Title)).FontSize(12.5).FontWeight(500).TextColor(cp.TextPrimary).FillWidth().MaxLines(2)
				if len(snap.Items) > 1 {
					nextItem := snap.Items[(snap.Index+1)%len(snap.Items)]
					ui.Text(c, tr("下一张：")+singleLinePreview(nextItem.Title)).FontSize(11).TextColor(cp.TextSecondary).FillWidth().MaxLines(1)
				}
				if snap.Error != "" {
					ui.Text(c, snap.Error).FontSize(10.5).TextColor(cp.ErrFg).Background(cp.ErrBg).Radius(5).Padding(2, 6).FillWidth().MaxLines(1)
				} else if snap.Full {
					ui.Text(c, tr("队列已满，新复制将不再入栈")).FontSize(10.5).TextColor(p.warnFg).Background(p.warnBg).Radius(5).Padding(2, 6).FillWidth()
				}
			})
		})
	})
}

func renderControlBar(c *ui.Context, p stackPalette, snap stackhelper.Snapshot, catFrame CatFrame, tr func(string) string, cb Callbacks) {
	cp := p.cue
	root := ui.Column(c.Key("stack-bar-root")).
		Fill().
		Padding(cue.ShadowPadTop, cue.ShadowPadX, cue.ShadowPadBottom, cue.ShadowPadX).
		AlignItems(ui.Center)
	root.Children(func() {
		renderPerchedCat(c, catFrame, c.Theme().Dark)

		completed := snap.LastEvent == stackhelper.EventCompleted && !snap.Active
		hasItems := len(snap.Items) > 0
		hasError := !completed && snap.Error != ""

		bar := ui.Row(c.Key("stack-bar-pill")).
			Role(ui.RoleToolbar).
			Label(tr("悬浮模式")).
			Width(controlBarWidth).
			Height(cue.PillHeight).
			Padding(5, 6, 5, 6).
			Gap(6).
			AlignItems(ui.Center).
			Shrink(0).
			Radius(cue.PillHeight/2).
			Background(cp.CueBg).
			Border(1, cp.CueBorder).
			InsetShadow(0, 1, 0, 0, cp.CueHighlight).
			Shadow(0, cp.ShadowFarY, cp.ShadowFarBlur, 0, cp.ShadowFar).
			Shadow(0, cp.ShadowNearY, cp.ShadowNearBlur, 0, cp.ShadowNear)

		if completed || hasError {
			wash := cp.OkWash
			if hasError {
				wash = cp.ErrBg
			}
			bar.Draw(func(pt *ui.Painter, r ui.Rect) {
				pt.Clip(r, cue.PillHeight/2, func() {
					pt.Fill(r, wash, 0)
				})
			})
		}

		bar.Children(func() {
			if completed {
				renderCueCompletedLayer(c, p, tr)
				renderCueDismissButton(c, p, tr("退出"), cb.OnExit)
				return
			}

			// 1. Left 30x30 circular status / index badge (mirrors Action Cue receive badge).
			renderCueIndexBadge(c, p, snap)

			// 2. Compact 2-line preview stack (mirrors Action Cue 2-line info stack).
			renderCueInfoStack(c, p, snap, tr)

			// 3. Hairline vertical divider (.sep: 1x16, margin 0 2px).
			ui.Box(c.Key("bar-sep-1")).Size(1, cue.DividerHeight).Margin(0, 2, 0, 2).Shrink(0).Background(cp.BorderStrong)

			// 4. Borderless 30x30 circular ghost prev/next chevrons (when >= 2 items).
			if len(snap.Items) >= 2 {
				renderCueIconButton(c, p, "bar-prev", tr("上一张"), chevronLeftIconSVG(), false, cb.OnPrev)
				renderCueIconButton(c, p, "bar-next", tr("下一张"), chevronRightIconSVG(), false, cb.OnNext)
			}

			// 5. Primary 32px full-pill Accent Paste button with Action Cue frosted keycap badge.
			renderCuePasteButton(c, p, snap, hasItems, tr, cb.OnPaste)

			// 6. Borderless 32px full-pill ghost Skip button.
			renderCueGhostButton(c, p, "bar-skip", tr("跳过"), !hasItems, cb.OnSkip)

			// 7. Hairline divider + persistent 30x30 circular dismiss button.
			ui.Box(c.Key("bar-sep-2")).Size(1, cue.DividerHeight).Margin(0, 2, 0, 2).Shrink(0).Background(cp.BorderStrong)
			renderCueDismissButton(c, p, tr("退出"), cb.OnExit)
		})
		if cb.onLayout != nil {
			bounds := bar.LayoutBounds()
			if bounds.W > 0 && bounds.H > 0 {
				cb.onLayout(bounds)
			} else {
				// LayoutBounds reports the previous frame.
				c.After(time.Millisecond)
			}
		}
	})
}

func renderCueCompletedLayer(c *ui.Context, p stackPalette, tr func(string) string) {
	cp := p.cue
	ui.Row(c.Key("bar-done-badge")).
		Size(cue.CircularButtonSize, cue.CircularButtonSize).
		Radius(cue.CircularButtonSize/2).
		Background(cp.OkBg).
		Scale(1.04, 1.04).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Icon(c.Key("bar-done-ico"), checkIconSVG()).
				Size(15, 15).
				TextColor(cp.OkFg).
				Shrink(0).
				AccessHidden(true)
		})
	ui.Text(c, tr("顺序粘贴已完成")).
		FontSize(12.5).
		FontWeight(500).
		TextColor(cp.TextPrimary).
		Grow(1).
		SingleLine()
}

func renderCueIndexBadge(c *ui.Context, p stackPalette, snap stackhelper.Snapshot) {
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
	ui.Row(c.Key("bar-index-badge")).
		MinWidth(cue.CircularButtonSize).
		Height(cue.CircularButtonSize).
		Padding(0, 6, 0, 6).
		Radius(cue.CircularButtonSize / 2).
		Background(badgeBg).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Children(func() {
			ui.Text(c, label).
				Font("monospace").
				FontSize(10.5).
				FontWeight(600).
				TextColor(badgeFg).
				SingleLine()
		})
}

func renderCueInfoStack(c *ui.Context, p stackPalette, snap stackhelper.Snapshot, tr func(string) string) {
	cp := p.cue
	ui.Column(c.Key("bar-info")).
		Grow(1).
		MinWidth(0).
		Height(cue.PrimaryButtonHeight).
		Gap(1).
		Justify(ui.Center).
		Children(func() {
			if len(snap.Items) == 0 {
				ui.Text(c, tr("等待复制…")).
					FontSize(12.5).
					FontWeight(500).
					TextColor(cp.TextPrimary).
					FillWidth().
					MaxLines(1)
				ui.Text(c, tr("复制内容将自动按顺序加入待粘队列")).
					FontSize(10.5).
					TextColor(cp.TextSecondary).
					FillWidth().
					MaxLines(1)
				return
			}
			top := snap.Items[min(max(0, snap.Index), len(snap.Items)-1)]
			ui.Text(c, singleLinePreview(top.Title)).
				FontSize(12.5).
				FontWeight(500).
				TextColor(cp.TextPrimary).
				FillWidth().
				MaxLines(1)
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
			ui.Text(c, sub).
				FontSize(10.5).
				TextColor(subColor).
				FillWidth().
				MaxLines(1)
		})
}

func renderCuePasteButton(c *ui.Context, p stackPalette, snap stackhelper.Snapshot, hasItems bool, tr func(string) string, onPaste func()) {
	cp := p.cue
	rightPad := float32(12)
	if hasItems {
		rightPad = 11
	}
	pasteBtn := ui.ButtonBase(c.Key("bar-paste")).
		Label(tr("粘贴")).
		KeepFocus().
		Disabled(!hasItems).
		Height(cue.PrimaryButtonHeight).
		Padding(0, rightPad, 0, 12).
		Radius(cue.PrimaryButtonHeight / 2).
		Row().
		Gap(7).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer)
	if !hasItems {
		pasteBtn.Background(cp.Accent500).Opacity(.38)
	} else if pasteBtn.Hovered() {
		pasteBtn.Background(cp.Accent600)
	} else {
		pasteBtn.Background(cp.Accent500)
	}
	if hasItems && pasteBtn.Pressed() {
		pasteBtn.Scale(0.98, 0.98)
	}
	pasteBtn.Children(func() {
		ui.Icon(c.Key("bar-paste-ico"), pasteIconSVG()).
			Size(14, 14).
			TextColor(p.white).
			Shrink(0).
			AccessHidden(true)
		ui.Text(c, tr("粘贴")).
			FontSize(12.5).
			FontWeight(500).
			TextColor(p.white).
			SingleLine()
		if hasItems {
			ui.Row(c.Key("bar-paste-keycap")).
				Padding(2, 6, 2, 6).
				Radius(999).
				Background(cp.KeycapBg).
				Border(1, cp.KeycapBorder).
				AlignItems(ui.Center).
				Justify(ui.Center).
				Shrink(0).
				Children(func() {
					ui.Text(c, pasteShortcutHint(snap.PasteInterceptActive)).
						Font("monospace").
						FontSize(10.5).
						FontWeight(500).
						TextColor(p.white).
						SingleLine()
				})
		}
	})
	pasteBtn.OnClick(func() {
		if onPaste != nil {
			onPaste()
		}
	})
}

func renderCueIconButton(c *ui.Context, p stackPalette, key, label string, svg *ui.SVG, disabled bool, onClick func()) {
	cp := p.cue
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		KeepFocus().
		Disabled(disabled).
		Size(cue.CircularButtonSize, cue.CircularButtonSize).
		Radius(cue.CircularButtonSize / 2).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer)
	ink := cp.TextSecondary
	if disabled {
		btn.Opacity(.35)
	} else if btn.Hovered() {
		btn.Background(cp.SubtleHover)
		ink = cp.TextPrimary
	}
	if !disabled && btn.Pressed() {
		btn.Scale(0.95, 0.95)
	}
	btn.Children(func() {
		ui.Icon(c.Key(key+"-ico"), svg).
			Size(14, 14).
			TextColor(ink).
			Shrink(0).
			AccessHidden(true)
	})
	btn.OnClick(func() {
		if onClick != nil {
			onClick()
		}
	})
}

func renderCueGhostButton(c *ui.Context, p stackPalette, key, label string, disabled bool, onClick func()) {
	cp := p.cue
	btn := ui.ButtonBase(c.Key(key)).
		Label(label).
		KeepFocus().
		Disabled(disabled).
		Height(cue.PrimaryButtonHeight).
		Padding(0, 10, 0, 10).
		Radius(cue.PrimaryButtonHeight / 2).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer)
	if disabled {
		btn.Opacity(.35)
	} else if btn.Hovered() {
		btn.Background(cp.SubtleHover)
	}
	if !disabled && btn.Pressed() {
		btn.Scale(0.98, 0.98)
	}
	btn.Children(func() {
		ui.Text(c, label).
			FontSize(12.5).
			FontWeight(400).
			TextColor(cp.TextPrimary).
			SingleLine()
	})
	btn.OnClick(func() {
		if onClick != nil {
			onClick()
		}
	})
}

func renderCueDismissButton(c *ui.Context, p stackPalette, label string, onExit func()) {
	cp := p.cue
	btn := ui.ButtonBase(c.Key("bar-exit")).
		Label(label).
		KeepFocus().
		Size(cue.CircularButtonSize, cue.CircularButtonSize).
		Radius(cue.CircularButtonSize / 2).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Shrink(0).
		Cursor(ui.CursorPointer)
	ink := cp.TextSecondary
	if btn.Hovered() {
		btn.Background(cp.SubtleHover)
		ink = cp.TextPrimary
	}
	if btn.Pressed() {
		btn.Scale(0.95, 0.95)
	}
	btn.Children(func() {
		ui.Icon(c.Key("bar-exit-ico"), closeIconSVG()).
			Size(12, 12).
			TextColor(ink).
			Shrink(0).
			AccessHidden(true)
	})
	btn.OnClick(func() {
		if onExit != nil {
			onExit()
		}
	})
}

func renderPerchedCat(c *ui.Context, frame CatFrame, dark bool) {
	w := float32(CatGridW * CatPixelDIP)
	h := float32(catPerchHeight - catOverlapDIP)
	cat := ui.Row(c.Key("pixel-cat")).Size(w, h).Shrink(0).PassThrough().AccessHidden(true)
	cat.Draw(func(pt *ui.Painter, rc ui.Rect) {
		DrawPixelCat(pt, ui.Point{X: rc.X, Y: rc.Y}, CatPixelDIP, frame, dark)
	})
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

func pasteShortcutHint(interceptActive bool) string {
	if interceptActive {
		if runtime.GOOS == "darwin" {
			return "⌘V"
		}
		return "Ctrl+V"
	}
	if runtime.GOOS == "darwin" {
		return "⌘⌃⇧V"
	}
	return "Ctrl+Alt+Shift+V"
}

func exitShortcutHint() string {
	return "Esc 退出"
}
