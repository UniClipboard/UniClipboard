package setupui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
)

type welcomeTourState struct {
	shortcuts     ShortcutHints
	page          int
	originAt      time.Time
	pageAt        time.Time
	rippleAt      time.Time
	rippleOrigin  ui.Point
	sixSender     int
	sixWaveAt     time.Time
	pluginIdx     int
	pluginAt      time.Time
	syncOffset    float64
	qpOffset      float64
	stackOffset   float64
	stackRotExtra int
	privacyOffset float64
	changed       func()
}

func (st *welcomeTourState) ensureInit(now time.Time) {
	if st.originAt.IsZero() {
		st.originAt = now
		st.pageAt = now
		st.rippleAt = now
		st.rippleOrigin = ui.Point{X: 0.5, Y: 0.5}
		st.sixWaveAt = now
		st.pluginAt = now
	}
}

func (st *welcomeTourState) goPage(next int, now time.Time) {
	if next < 0 || next >= welcomePageCount || next == st.page {
		return
	}
	st.page = next
	st.pageAt = now
	st.rippleAt = now
	st.rippleOrigin = ui.Point{X: 0.5, Y: 0.5}
	st.syncOffset = 0
	st.qpOffset = 0
	st.stackOffset = 0
	st.stackRotExtra = 0
	st.privacyOffset = 0
	st.sixWaveAt = now
	st.pluginAt = now
	st.changed()
}

func (st *welcomeTourState) syncTime(now time.Time, reduced bool) float64 {
	if reduced {
		return math.Mod(st.syncOffset+2.2, 7.4)
	}
	return math.Mod(now.Sub(st.pageAt).Seconds()+st.syncOffset, 7.4)
}

func (st *welcomeTourState) sixWaveTime(now time.Time, reduced bool) float64 {
	if reduced {
		return 1.6
	}
	return now.Sub(st.sixWaveAt).Seconds()
}

func (st *welcomeTourState) qpTime(now time.Time, reduced bool) float64 {
	if reduced {
		return math.Mod(st.qpOffset+4.1, 7.6)
	}
	return math.Mod(now.Sub(st.pageAt).Seconds()+st.qpOffset, 7.6)
}

func (st *welcomeTourState) stackTime(now time.Time, reduced bool) float64 {
	if reduced {
		return math.Mod(st.stackOffset+4.8, 9.2)
	}
	return math.Mod(now.Sub(st.pageAt).Seconds()+st.stackOffset, 9.2)
}

func (st *welcomeTourState) privacyTime(now time.Time, reduced bool) float64 {
	if reduced {
		return math.Mod(st.privacyOffset+3.4, 6.2)
	}
	return math.Mod(now.Sub(st.pageAt).Seconds()+st.privacyOffset, 6.2)
}

func (st *welcomeTourState) pluginTime(now time.Time, reduced bool) float64 {
	if reduced {
		return 1.6
	}
	return now.Sub(st.pluginAt).Seconds()
}

func (st *welcomeTourState) stackCursorPos(r ui.Rect, now time.Time, reduced bool) (float32, float32) {
	t := st.stackTime(now, reduced)
	w, h := float64(r.W), float64(r.H)
	if w <= 0 {
		w, h = 1100, 720
	}
	srcX := 180.0
	dstX := w - 260.0
	if w < 760 {
		srcX = 110.0
		dstX = w - 150.0
	}
	ys := [3]float64{h * 0.40, h * 0.54, h * 0.68}

	var x, y float64
	switch {
	case t < 0.9:
		u := easeInOutCubic(t / 0.9)
		x = lerp64(srcX-40, srcX, u)
		y = lerp64(ys[0]-32, ys[0], u)
	case t < 1.8:
		u := easeInOutCubic(clamp01((t - 0.9) / 0.45))
		x = srcX
		y = lerp64(ys[0], ys[1], u)
	case t < 3.0:
		u := easeInOutCubic(clamp01((t - 1.8) / 0.45))
		x = srcX
		y = lerp64(ys[1], ys[2], u)
	case t < 6.6:
		// Move directly onto Right Paste Input #1, cycle cards with Shift+Right there, then paste #1!
		u := easeInOutCubic(clamp01((t - 3.0) / 0.60))
		x = lerp64(srcX, dstX, u)
		y = lerp64(ys[2], ys[0], u)
	case t < 7.6:
		// Move directly onto Right Paste Input #2.
		u := easeInOutCubic(clamp01((t - 6.6) / 0.45))
		x = dstX
		y = lerp64(ys[0], ys[1], u)
	default:
		// Move directly onto Right Paste Input #3.
		u := easeInOutCubic(clamp01((t - 7.6) / 0.45))
		x = dstX
		y = lerp64(ys[1], ys[2], u)
	}
	return r.X + float32(x), r.Y + float32(y)
}

func stackTimeline(t float64, extraRot int) (pushed, rotations, popped int) {
	switch {
	case t < 0.55:
		pushed = 0
	case t < 1.45:
		pushed = 1
	case t < 2.35:
		pushed = 2
	default:
		pushed = 3
	}
	switch {
	case t < 3.60:
		rotations = 0
	case t < 4.70:
		rotations = 1
	default:
		rotations = 2
	}
	rotations = (rotations + extraRot) % 3
	switch {
	case t < 6.15:
		popped = 0
	case t < 7.15:
		popped = 1
	case t < 8.15:
		popped = 2
	default:
		popped = 3
	}
	return pushed, rotations, popped
}

func (st *welcomeTourState) advance(now time.Time) {
	switch {
	case st.page == 2 && st.sixWaveTime(now, false) >= 2.7:
		st.sixSender = (st.sixSender + 1) % 6
		st.sixWaveAt = now
		st.rippleAt = now
		st.rippleOrigin = ui.Point{X: sixOrbitCoords[st.sixSender][0], Y: sixOrbitCoords[st.sixSender][1]}
	case st.page == 5 && st.pluginTime(now, false) >= 3.2:
		st.pluginIdx = (st.pluginIdx + 1) % 4
		st.pluginAt = now
		st.rippleAt = now
		st.rippleOrigin = ui.Point{X: 0.41, Y: 0.56}
	}
}

type welcomeFrame struct {
	now      time.Time
	revision uint64
	reduced  bool
}

func renderWelcome(k desktopkit.Kit, read func() Model, a Actions, tr func(string) string, compact bool, topBand float32, st *welcomeTourState) {
	st.shortcuts = read().Shortcuts
	c := ui.Current()
	p := paletteFor(k)
	pal := welcomePalette(k.Dark)
	st.ensureInit(c.Now())
	page := ui.NewSignal(st.page)
	clock := ui.NewSignal(welcomeFrame{now: c.Now(), reduced: c.Preferences().ReduceMotion})
	root := ui.Box().Key("welcome-pixel-root").Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip))
	st.changed = func() {
		page.Set(st.page)
		clock.Update(func(f welcomeFrame) welcomeFrame {
			f.now = c.Now()
			f.revision++
			return f
		})
		root.Repaint()
	}
	ui.OnCleanup(func() { st.changed = nil })

	loop := ui.OnFrame(func(f ui.Frame) bool {
		st.advance(f.Now)
		clock.Update(func(v welcomeFrame) welcomeFrame {
			v.now = f.Now
			return v
		})
		return true
	})
	ui.Watch(func() bool { return c.Preferences().ReduceMotion }, func(reduced, _ bool) {
		clock.Update(func(f welcomeFrame) welcomeFrame {
			f.reduced = reduced
			return f
		})
		root.Repaint()
		if reduced {
			loop.Stop()
		} else {
			loop.Start()
		}
	})
	handleWelcomeShortcuts(st, read, a)

	var pointer ui.Point
	var hovered bool
	root.OnPointerMove(func(x, y float32) {
		pointer, hovered = ui.Point{X: x, Y: y}, true
		root.Repaint()
	}).OnHover(func(in bool) {
		hovered = in
		root.Repaint()
	})
	root.Draw(func(pt *ui.Painter, rc ui.Rect) {
		drawWelcomeMatrix(pt, rc, st, pal, pointer, hovered)
		drawWelcomeFX(pt, rc, st, pal)
		if !pt.Preferences().ReduceMotion {
			pt.RepaintNext()
		}
	})

	root.Children(func() {
		// Top macOS traffic-light clearance & drag band.
		dragH := max(topBand, float32(36))
		drag := ui.Row().Key("welcome-top-band").Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0), s.Height(dragH), s.Padding(0, 20), s.Align(s.Center))
		if topBand > 0 {
			drag.DragWindow()
		}
		drag.Children(func() {
			ui.Spacer()
			ui.Text(func() string { return fmt.Sprintf("0%d / 0%d", page.Get()+1, welcomePageCount) }).
				Key("welcome-step-meta").Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.textMuted)).AccessHidden(true)
		})

		topPad := max(topBand+12, float32(48))
		ui.DynamicOn(page.Get, func(current int) {
			if current == 0 {
				renderWelcomePageReady(k, p, pal, read, a, tr, compact)
				return
			}
			frame := clock.Get
			switch current {
			case 1:
				renderWelcomePageSync(k, p, pal, st, frame, tr, compact, topPad)
			case 2:
				renderWelcomePageSix(k, p, pal, st, frame, tr, compact, topPad)
			case 3:
				renderWelcomePageQuickPanel(k, p, pal, st, frame, tr, compact, topPad)
			case 4:
				renderWelcomePageStack(k, p, pal, st, frame, tr, compact, topPad)
			case 5:
				renderWelcomePagePlugins(k, p, pal, st, frame, tr, compact, topPad)
			case 6:
				renderWelcomePagePrivacy(k, p, pal, st, frame, tr, compact, topPad)
			}

		})
		type footerState struct {
			page int
			busy bool
		}
		ui.DynamicOn(func() footerState {
			m := read()
			current := page.Get()
			return footerState{current, current == welcomePageCount-1 && (m.PendingStart || m.Entering)}
		}, func(v footerState) {
			renderWelcomeBottomHUD(k, p, pal, st, Model{Entering: v.busy}, a, tr)
		})
	})

	renderWelcomeMigrationPrompt(k, p, read, a, tr)
}

// animatedContent remounts decorative content only when a discrete cue changes.
func animatedContent(clock func() welcomeFrame, sample func(welcomeFrame) float64, cuts []float64, render func(float64)) {
	ui.DynamicOn(func() int {
		t := sample(clock())
		for i, cut := range cuts {
			if t < cut {
				return i
			}
		}
		return len(cuts)
	}, func(_ int) { render(sample(ui.Untrack(clock))) })
}

func renderWelcomeMigrationPrompt(k desktopkit.Kit, p setupColors, read func() Model, a Actions, tr func(string) string) {
	modelOpen := func() bool { return read().MigrationPromptOpen }
	open := ui.NewSignal(false)
	ui.Watch(modelOpen, func(show, _ bool) { open.Set(show) })
	ui.Watch(open.Get, func(show, wasOpen bool) {
		if !show && wasOpen && modelOpen() && a.DismissMigrationPrompt != nil {
			a.DismissMigrationPrompt()
		}
	})
	native := boardui.Kit{Dark: k.Dark, Colors: k.Colors}
	native.Dialog(boardui.DialogProps{
		Open:        open,
		Title:       tr("检测到 Unic v1 数据"),
		Description: tr("是否将旧版历史记录、收藏与兼容设置迁移到当前版本？也可以稍后在设置中迁移。"),
	}, func() {
		ui.Show(func() bool { return read().Source != "" }, func() {
			ui.Row().Key("mig-prompt-src").Style(s.Width(s.Fill), s.Padding(8, 11), s.Radius(8), s.Background(p.inset), s.BorderWidth(1), s.BorderColor(p.cardBorder), s.Align(s.Center), s.Gap(8)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(1.5), s.Background(k.Color("accent-500"))).AccessHidden(true)
				ui.Text(func() string { return read().Source }).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.textSub), s.SingleLine(true))
			})
		})
		closeWith := func(action func()) func() {
			if action == nil {
				return nil
			}
			return func() {
				action()
				open.Set(false)
			}
		}
		ui.Row().Key("mig-prompt-actions").Style(s.Justify(s.End), s.Gap(12)).Children(func() {
			actionButton(k, "skip", tr("暂不迁移，直接进入"), desktopkit.Standard, desktopkit.SizeLarge, false, false, closeWith(a.SkipMigration))
			actionButton(k, "confirm", tr("迁移旧数据"), desktopkit.Primary, desktopkit.SizeLarge, false, false, closeWith(a.ConfirmMigration)).AutoFocus()
		})
	})
}

func handleWelcomeShortcuts(st *welcomeTourState, read func() Model, a Actions) {
	c := ui.Current()
	whenNoPrompt := func(action func()) func() {
		return func() {
			if !read().MigrationPromptOpen {
				action()
			}
		}
	}
	ui.Shortcut(0, ui.KeyRight, whenNoPrompt(func() { st.goPage(st.page+1, c.Now()) }))
	ui.Shortcut(0, ui.KeyLeft, whenNoPrompt(func() { st.goPage(st.page-1, c.Now()) }))
	ui.Shortcut(0, ui.KeyEnter, whenNoPrompt(func() {
		m := read()
		if st.page < welcomePageCount-1 {
			st.goPage(st.page+1, c.Now())
		} else if !m.PendingStart && !m.Entering && a.Begin != nil {
			a.Begin()
		}
	}))
	for i, key := range [...]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7} {
		ui.Shortcut(0, key, whenNoPrompt(func() { st.goPage(i, c.Now()) }))
	}
}

func renderWelcomeHeading(k desktopkit.Kit, kicker, title string, accent welcomeRGB, topPad float32, compact bool) {
	left := float32(52)
	titleSize := float32(36)
	kickerSize := float32(12)
	if compact {
		left = 22
		titleSize = 22
		kickerSize = 11
	}
	ui.Column().Key("ed-head").Style(s.Position(s.Absolute), s.Left(left), s.Top(topPad+6), s.Gap(8)).Children(func() {
		ui.Row().Key("ed-kicker-row").Style(s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Box().Key("ed-cursor").Style(s.Width(7), s.Height(13)).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
				a := float32(0.95)
				if !pt.Preferences().ReduceMotion && (pt.Now().UnixMilli()/430)%2 == 1 {
					a = 0.16
				}
				pt.Fill(rc, accent.rgba(a), 1)
				if !pt.Preferences().ReduceMotion {
					pt.RepaintNext()
				}
			})

			ui.Text(kicker).Key("ed-kicker").Style(s.Font("monospace"), s.FontSize(kickerSize), s.TextColor(accent.rgba(0.95)))
		})

		k.Text(title, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("ed-title").
			Style(s.FontSize(titleSize)).Style(s.LetterSpacing(-0.6))
	})
}

func renderModeChips(pal welcomePixelPalette, labels []string, active func() int, accent welcomeRGB, topPad float32, onPick func(int)) {
	ui.Row().Key("mode-chips").Style(s.Position(s.Absolute), s.Right(44), s.Top(topPad+10), s.Gap(8)).Children(func() {
		for i, lbl := range labels {
			idx := i
			on := func() bool { return idx == active() }
			bg := func() s.Color {
				if on() {
					return accent.rgba(0.16)
				}
				return pal.glass
			}
			bdr := func() s.Color {
				if on() {
					return accent.rgba(0.45)
				}
				return pal.border
			}
			fg := func() s.Color {
				if on() {
					return accent.rgba(1)
				}
				return pal.base.rgba(0.58)
			}
			btn := ui.ButtonBase().Key(fmt.Sprintf("mchip-%d", idx)).Label(lbl).
				Style(s.Direction(s.Horizontal), s.Height(30), s.Padding(0, 13, 0, 13), s.Radius(7), s.Background(bg), s.BorderWidth(1), s.BorderColor(bdr), s.Align(s.Center), s.Gap(6))
			btn.Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(1.2), s.Background(func() s.Color {
					if on() {
						return fg()
					}
					return fg().Alpha(0.35)
				})).AccessHidden(true)
				ui.Text(lbl).Style(s.FontSize(12), s.TextColor(fg), s.NoWrap(true))
			})
			btn.OnClick(func() {
				onPick(idx)
			})
		}
	})
}

// Page 0: Full-bleed Pixel Cat Monument + "一切就绪" blinking pixel cursor.
func renderWelcomePageReady(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, read func() Model, a Actions, tr func(string) string, compact bool) {
	spacerH := float32(168)
	titleSize := float32(20)
	if compact {
		spacerH = 98
		titleSize = 16
	}

	ui.Column().Key("p0-center").Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(16)).Style(s.Padding(0, 28, 40)).Children(func() {
		// Reserves centered vertical space for the pixel Cat + Unic lockup drawn in welcome_matrix.go.
		ui.Box().Key("p0-lockup-spacer").Style(s.Width(560), s.Height(spacerH)).AccessHidden(true)

		ui.Row().Key("p0-ready-row").Style(s.Align(s.Center), s.Gap(10)).Children(func() {

			k.Text(tr("一切就绪"), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).Key("heading").
				Style(s.FontSize(titleSize)).Style(s.TextColor(p.textSub))
			ui.Box().Key("p0-cursor").Style(s.Width(9), s.Height(18)).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
				alpha := float32(0.92)
				if pt.Preferences().ReduceMotion {
					alpha = 0.70
				} else if (pt.Now().UnixMilli()/450)%2 == 1 {
					alpha = 0.16
				}
				pt.Fill(rc, pal.accent.rgba(alpha), 1.5)
				if !pt.Preferences().ReduceMotion {
					pt.RepaintNext()
				}
			})
		})

		type status struct {
			message  string
			entering bool
		}
		ui.DynamicOn(func() status {
			m := read()
			return status{m.Error, m.Entering}
		}, func(v status) {
			if v.message != "" {
				renderWelcomeErrorChip(k, p, Model{Error: v.message, Entering: v.entering}, a, tr)
			}
			if v.entering {
				k.Text(tr("正在启动应用…"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).
					Key("starting").Style(s.FontSize(12), s.TextColor(p.textSub))
			}
		})
	})
}

func renderWelcomeErrorChip(k desktopkit.Kit, p setupColors, m Model, a Actions, tr func(string) string) {

	ui.Row().Key("chip-err").Style(s.Padding(6, 12), s.Radius(8), s.Background(p.errBg), s.BorderWidth(1), s.BorderColor(p.errEdge), s.Align(s.Center), s.Gap(10)).Children(func() {

		ui.Text(tr(m.Error)).Key("detection-error").Style(s.FontSize(11.5), s.TextColor(p.errFg))
		actionButton(k, "redetect", tr("重试"), desktopkit.Link, desktopkit.SizeSmall, m.Entering, false, a.Redetect)
		actionButton(k, "manual", tr("手动选择目录"), desktopkit.Link, desktopkit.SizeSmall, m.Entering, false, a.Pick)
	})
}

// Page 1: Full-bleed diagonal sync highway + encryption barrier.
func renderWelcomePageSync(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, clock func() welcomeFrame, tr func(string) string, compact bool, topPad float32) {
	sample := func(f welcomeFrame) float64 { return st.syncTime(f.now, f.reduced) }
	stepAt := func(t float64) int {
		if t >= 4.2 {
			return 2
		}
		if t >= 1.5 {
			return 1
		}
		return 0
	}

	renderWelcomeHeading(k, "02 · SYNC", tr("多设备同步，跨网也可用"), pal.accent, topPad, compact)
	if !compact {
		renderModeChips(pal, []string{tr("本机复制"), tr("局域网直连"), tr("跨网加密")}, func() int { return stepAt(sample(clock())) }, pal.accent, topPad, func(idx int) {
			offsets := [3]float64{0.1, 1.55, 4.45}
			st.pageAt = ui.Current().Now()
			st.syncOffset = offsets[idx]
			st.changed()
		})
	}

	animatedContent(clock, sample, []float64{1.3, 1.5, 2.6, 4.2, 5.0, 5.85, 6.4}, func(t float64) {
		step := stepAt(t)

		// Bottom-left MacBook slab (scaled for 1100×720).
		macBdr := pal.borderHi
		if t < 1.3 || (t > 4.2 && t < 5.0) {
			macBdr = pal.accent.rgba(0.60)
		}
		slabW := float32(280)
		if compact {
			slabW = 204
		}

		ui.Column().Key("sync-mac").Style(s.Position(s.Absolute), s.Left(60), s.Bottom(116), s.Width(slabW), s.Padding(18, 20), s.Radius(12), s.Background(pal.glassHi), s.BorderWidth(1.2), s.BorderColor(macBdr), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill)).Children(func() {

				ui.Text("MacBook Pro").Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.textMuted))
				ui.Spacer()

				if keycap.Mac {
					keycap.Draw("⌘C", pal.accent.rgba(1))
				} else {
					ui.Text("⌘C").Style(s.Font("monospace"), s.FontSize(12), s.TextColor(pal.accent.rgba(1)))
				}
			})

			ui.Text("unic sync --e2ee").Style(s.Font("monospace"), s.FontSize(15), s.TextColor(pal.catFg.rgba(0.96)))

			ui.Text("LOCAL · Terminal").Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.textMuted))
		})

		// Center barrier pill.
		bText, bCol := "CAPTURING ⌘C", pal.base
		switch step {
		case 1:
			bText, bCol = "⚡ LAN · 2ms", pal.ok
		case 2:
			bText, bCol = "🔒 E2EE RELAY", pal.accent
		}
		ui.Box().Key("sync-barrier").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.Align(s.Center), s.Justify(s.Center)).PassThrough(true).Children(func() {

			ui.Row().Style(s.Height(38), s.Padding(0, 16, 0, 16), s.Radius(8), s.Background(pal.glassHi), s.BorderWidth(1.2), s.BorderColor(bCol.rgba(0.50)), s.Align(s.Center)).Children(func() {

				ui.Text(bText).Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(bCol.rgba(0.98)), s.NoWrap(true))
			})
		})

		// Top-right peer slab.
		peerName, peerNet, peerCode, peerState := "iPhone 16 Pro", "Wi-Fi", "…", "STANDBY"
		peerBdr := pal.borderHi
		switch step {
		case 1:
			if t > 2.6 {
				peerCode, peerState = "unic sync --e2ee", "SYNCED · 2ms"
				peerBdr = pal.ok.rgba(0.60)
			}
		case 2:
			peerName, peerNet = "Windows", "5G WAN"
			if t > 5.85 && t < 6.4 {
				peerCode, peerState = "0x7F·A9·E2·4C…", "DECRYPTING"
				peerBdr = pal.accent.rgba(0.60)
			} else if t >= 6.4 {
				peerCode, peerState = "unic sync --e2ee", "E2EE ✓"
				peerBdr = pal.accent.rgba(0.60)
			}
		}

		ui.Column().Key("sync-peer").Style(s.Position(s.Absolute), s.Right(60), s.Top(topPad+114), s.Width(slabW), s.Padding(18, 20), s.Radius(12), s.Background(pal.glassHi), s.BorderWidth(1.2), s.BorderColor(peerBdr), s.Gap(10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill)).Children(func() {

				ui.Text(peerName).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.textMuted))
				ui.Spacer()

				ui.Text(peerNet).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(pal.ok.rgba(0.95)))
			})

			ui.Text(peerCode).Style(s.Font("monospace"), s.FontSize(15), s.TextColor(pal.catFg.rgba(0.96)))

			ui.Text(peerState).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.textMuted))
		})
	})
}

// Page 2: Full-canvas 6-platform constellation (click any satellite to broadcast!).
func renderWelcomePageSix(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, clock func() welcomeFrame, tr func(string) string, compact bool, topPad float32) {
	renderWelcomeHeading(k, "03 · 6 PLATFORMS", tr("横跨 6 端，全平台可用"), pal.cyan, topPad, compact)

	size := ui.Current().Size()
	nodes := [6][2]string{
		{"macOS", "Quick Panel"},
		{"Windows", "Win+V · Native"},
		{"Linux", "Wayland / X11"},
		{"iOS", "In-process Go"},
		{"Android", "E2EE Sync"},
		{"CLI", "$ unic paste"},
	}

	for i, nd := range nodes {
		idx := i
		signalColor := func(border bool) s.Color {
			f := clock()
			pOut := clamp01((st.sixWaveTime(f.now, f.reduced) - 0.65) / 0.85)
			if idx == st.sixSender {
				if border {
					return pal.accent.rgba(0.60)
				}
				return pal.accent.rgba(1)
			}
			if pOut >= 0.88 {
				if border {
					return pal.ok.rgba(0.55)
				}
				return pal.ok.rgba(1)
			}
			if border {
				return pal.border
			}
			return pal.base.rgba(0.28)
		}

		nodeW := float32(174)
		if compact {
			nodeW = 124
		}
		nx := func() float32 { return sixOrbitCoords[idx][0]*size.Get().Width - nodeW*0.5 }
		ny := func() float32 { return sixOrbitCoords[idx][1]*size.Get().Height - 32 }

		sat := ui.ButtonBase().Key(fmt.Sprintf("sat-%d", idx)).Style(s.Direction(s.Vertical), s.Position(s.Absolute), s.Left(nx), s.Top(ny), s.Width(nodeW), s.Padding(12, 16), s.Radius(10), s.Background(pal.glassHi), s.BorderWidth(1.2), s.BorderColor(func() s.Color { return signalColor(true) }), s.Gap(5)).
			Role(ui.RoleButton).Label(nd[0])
		sat.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {

				ui.Text(nd[0]).Style(s.FontSize(14), s.TextColor(pal.catFg.rgba(0.96)), s.NoWrap(true))
				ui.Spacer()

				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(1.5), s.Background(func() s.Color { return signalColor(false) })).AccessHidden(true)
			})

			if keycap.Mac && idx == 0 {
				hint := st.shortcuts.Panel
				if hint == "" || compact {
					hint = nd[1]
				} else {
					hint += " · " + nd[1]
				}
				ui.Text(hint).Style(s.FontSize(11), s.TextColor(p.textMuted), s.SingleLine(true), s.Ellipsis("…"))
			} else {
				ui.Text(nd[1]).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.textMuted), s.NoWrap(true))
			}
		})

		sat.OnClick(func() {
			st.sixSender = idx
			st.sixWaveAt = ui.Current().Now()
			st.rippleAt = st.sixWaveAt
			st.rippleOrigin = ui.Point{X: sixOrbitCoords[idx][0], Y: sixOrbitCoords[idx][1]}
			st.changed()
		})
	}
}

// Page 3: Full-bleed code backdrop + Quick Panel structured token search (#tag @device /ext) -> Enter paste.
func renderWelcomePageQuickPanel(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, clock func() welcomeFrame, tr func(string) string, compact bool, topPad float32) {
	sample := func(f welcomeFrame) float64 { return st.qpTime(f.now, f.reduced) }
	stepAt := func() int {
		t := sample(clock())
		switch {
		case t >= 3.7:
			return 2
		case t >= 2.4:
			return 1
		default:
			return 0
		}
	}

	renderWelcomeHeading(k, "04 · QUICK PANEL", tr("Quick Panel，追求高效"), pal.accent, topPad, compact)
	if !compact {
		renderModeChips(pal, []string{"# " + tr("标签"), "@ " + tr("设备"), "/ " + tr("后缀")}, stepAt, pal.accent, topPad, func(idx int) {
			offsets := [3]float64{1.3, 2.6, 3.9}
			st.pageAt = ui.Current().Now()
			st.qpOffset = offsets[idx]
			st.changed()
		})
	}

	animatedContent(clock, sample, []float64{0.12, 0.35, 0.50, 1.15, 1.50, 2.45, 2.8, 3.70, 4.05, 4.95, 5.35, 5.38, 6.45}, func(t float64) {

		renderQuickPanelCodeBackdrop(p, pal, t, topPad)

		// Floating Quick Panel modal open from 0.35s to 5.35s.
		if t >= 0.35 && t < 5.35 {
			hasTag := t >= 1.15
			hasDev := t >= 2.45
			hasExt := t >= 3.70
			renderQuickPanelTokenModal(p, pal, tr, hasTag, hasDev, hasExt, compact)
		}

		// Bottom-right keycap indicator synced to each token & Enter paste.
		kLabel, kDown := st.shortcuts.Panel, t > 0.12 && t < 0.50
		kCol := pal.accent
		switch {
		case t >= 4.95:
			kLabel = st.shortcuts.Accept
			kDown = t >= 4.95 && t < 5.35
			kCol = pal.ok
		case t >= 3.70:
			kLabel = "/json"
			kDown = t < 4.05
			kCol = pal.ok
		case t >= 2.45:
			kLabel = "@MacBook"
			kDown = t < 2.80
			kCol = pal.cyan
		case t >= 1.15:
			kLabel = "#" + tr("配置")
			kDown = t < 1.50
			kCol = pal.purple
		}
		kBg, kFg, kBdr := pal.glassHi, pal.catFg.rgba(0.95), kCol.rgba(0.55)
		if kDown {
			kBg, kFg, kBdr = kCol.rgba(0.95), s.RGB(255, 255, 255), kCol.rgba(1)
		}

		if !keycap.Mac && t < 1.15 {
			kLabel = "⌥ V"
		}
		if !keycap.Mac && t >= 4.95 {
			kLabel = "Enter ↵"
		}
		if kLabel == "" {
			return
		}
		ui.Row().Key("qp-keycap").Style(s.Position(s.Absolute), s.Right(52), s.Bottom(106), s.Height(38), s.Padding(0, 16, 0, 16), s.Radius(8), s.Background(kBg), s.BorderWidth(1.3), s.BorderColor(kBdr), s.Align(s.Center)).Children(func() {

			ui.Text(kLabel).Style(s.Font("monospace"), s.FontSize(13), s.TextColor(kFg), s.NoWrap(true))
		})
	})
}

func renderQuickPanelSearchBar(p setupColors, pal welcomePixelPalette, tr func(string) string, hasTag, hasDev, hasExt bool) {

	ui.Row().Key("qp-inp").Style(s.Width(s.Fill), s.Height(40), s.Padding(0, 12, 0, 12), s.Radius(8), s.Background(pal.bg), s.BorderWidth(1.2), s.BorderColor(pal.accent.rgba(0.55)), s.Align(s.Center), s.Gap(7)).Children(func() {
		if hasTag {

			renderTokenChip(pal.purple, "#"+tr("配置"))
		}
		if hasDev {

			renderTokenChip(pal.cyan, "@MacBook")
		}
		if hasExt {

			renderTokenChip(pal.ok, "/json")
		}
		if !hasTag && !hasDev && !hasExt {

			ui.Text("#"+tr("标签")+"  @"+tr("设备")+"  /"+tr("后缀")).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(p.textMuted), s.NoWrap(true))
		}
		ui.Box().Key("qp-inp-caret").Style(s.Width(6), s.Height(15)).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
			a := float32(0.92)
			if !pt.Preferences().ReduceMotion && (pt.Now().UnixMilli()/420)%2 == 1 {
				a = 0.16
			}
			pt.Fill(rc, pal.accent.rgba(a), 1)
		})
		ui.Spacer()

		ui.Text("ESC").Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.textMuted))
	})
}

func renderQuickPanelTokenModal(p setupColors, pal welcomePixelPalette, tr func(string) string, hasTag, hasDev, hasExt, compact bool) {
	modalW := float32(520)
	if compact {
		modalW = 360
	}
	ui.Box().Key("qp-center").Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(50), s.Bottom(50), s.Align(s.Center), s.Justify(s.Center)).PassThrough(true).Children(func() {

		ui.Column().Key("qp-modal").Style(s.Width(modalW), s.Padding(14), s.Radius(13), s.Background(pal.glassHi), s.BorderWidth(1.2), s.BorderColor(pal.borderHi), s.Gap(8)).Children(func() {
			renderQuickPanelSearchBar(p, pal, tr, hasTag, hasDev, hasExt)

			renderQPRow(pal, "prod-gateway.json", "#"+tr("配置")+" · @MacBook · /json", hasTag || hasDev || hasExt)
			if !hasTag {

				renderQPRow(pal, "launch-banner.png", "#"+tr("设计")+" · @iPhone · /png", false)

				renderQPRow(pal, "api-client.ts", "#"+tr("代码")+" · @MacBook · /ts", false)
			}
			if !hasDev && !hasExt {

				renderQPRow(pal, "deploy-notes.md", "#"+tr("配置")+" · @iPhone · /md", false)
			}
		})
	})
}

func renderTokenChip(col welcomeRGB, label string) {

	ui.Row().Style(s.Height(24), s.Padding(0, 8, 0, 8), s.Radius(5), s.Background(col.rgba(0.18)), s.BorderWidth(1), s.BorderColor(col.rgba(0.55)), s.Align(s.Center)).Children(func() {

		ui.Text(label).Style(s.Font("monospace"), s.FontSize(12), s.TextColor(col.rgba(1)), s.NoWrap(true))
	})
}

func renderQuickPanelCodeBackdrop(p setupColors, pal welcomePixelPalette, t float64, topPad float32) {
	pasted := t >= 5.38
	flash := pasted && t < 6.45
	ui.Column().Key("qp-bg-code").Style(s.Position(s.Absolute), s.Left(56), s.Top(topPad+128), s.Gap(16)).PassThrough(true).Children(func() {

		ui.Text("// workspace/deploy.ts").Style(s.Font("monospace"), s.FontSize(18), s.TextColor(p.textMuted.Alpha(0.55)))

		ui.Text(`import { loadConfig } from "@unic/core";`).Style(s.Font("monospace"), s.FontSize(18), s.TextColor(p.textMuted.Alpha(0.55)))
		ui.Row().Key("qp-active-line").Style(s.Align(s.Center), s.Gap(0)).Children(func() {

			ui.Text(`const config = "`).Style(s.Font("monospace"), s.FontSize(21), s.TextColor(pal.catFg.rgba(0.92)), s.NoWrap(true))
			if pasted {
				bgA := float32(0.14)
				bdrCol := s.Transparent
				if flash {
					bgA = 0.24
					bdrCol = pal.ok.rgba(0.55)
				}

				ui.Row().Key("qp-pasted-pill").Style(s.Padding(3, 9), s.Radius(6), s.Background(pal.ok.rgba(bgA)), s.BorderWidth(1), s.BorderColor(bdrCol), s.Align(s.Center)).Children(func() {

					ui.Text("prod-gateway.json").Style(s.Font("monospace"), s.FontSize(21), s.TextColor(pal.ok.rgba(0.98)), s.NoWrap(true))
				})
			}
			ui.Box().Key("qp-code-caret").Style(s.Width(9), s.Height(22), s.Margin(0, 3, 0, 3)).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
				a := float32(0.92)
				if !pt.Preferences().ReduceMotion && (pt.Now().UnixMilli()/430)%2 == 1 {
					a = 0.16
				}
				pt.Fill(rc, pal.accent.rgba(a), 1.5)
				if !pt.Preferences().ReduceMotion {
					pt.RepaintNext()
				}
			})

			ui.Text(`";`).Style(s.Font("monospace"), s.FontSize(21), s.TextColor(pal.catFg.rgba(0.92)), s.NoWrap(true))
		})

		ui.Text("await loadConfig(config);").Style(s.Font("monospace"), s.FontSize(18), s.TextColor(p.textMuted.Alpha(0.55)))
	})
}

func renderQPRow(pal welcomePixelPalette, label, meta string, sel bool) {
	bg := s.Transparent
	bdr := s.Transparent
	fg := pal.catFg.rgba(0.75)
	if sel {
		bg = pal.accent.rgba(0.18)
		bdr = pal.accent.rgba(0.45)
		fg = pal.catFg.rgba(1)
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(38), s.Padding(0, 12, 0, 12), s.Radius(7), s.Background(bg), s.BorderWidth(1), s.BorderColor(bdr), s.Align(s.Center)).Children(func() {

		ui.Text(label).Style(s.Font("monospace"), s.FontSize(13), s.TextColor(fg), s.NoWrap(true))
		ui.Spacer()

		ui.Text(meta).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.accent.rgba(0.9)))
	})
}

func buildStackDeck(pushed, rotations, popped int) (remaining, popOrder []int) {
	deck := make([]int, 0, 3)
	for i := range pushed {
		deck = append(deck, i)
	}
	if len(deck) == 3 {
		for range rotations {
			deck = []int{deck[2], deck[0], deck[1]}
		}
	}
	popOrder = make([]int, 0, len(deck))
	for _, cardIdx := range slices.Backward(deck) {
		popOrder = append(popOrder, cardIdx)
	}
	remaining = deck
	if popped > 0 && popped <= len(deck) {
		remaining = deck[:len(deck)-popped]
	}
	return remaining, popOrder
}

func renderStackKeycap(pal welcomePixelPalette, st *welcomeTourState, sample func() float64, stepAt func(float64) int) {
	size := ui.Current().Size()
	type demoKey struct {
		label          string
		bg, fg, border s.Color
	}
	state := func() demoKey {
		t := sample()
		step := stepAt(t)
		kLabel, kDown := "⌘C", (t >= 0.30 && t < 0.65) || (t >= 1.20 && t < 1.55) || (t >= 2.10 && t < 2.45)
		kCol := pal.accent
		switch step {
		case 1:
			kLabel = st.shortcuts.Next
			if !keycap.Mac {
				kLabel = "⇧ →"
			}
			kDown = (t >= 3.50 && t < 3.90) || (t >= 4.60 && t < 5.00)
			kCol = pal.cyan
		case 2:
			kLabel = st.shortcuts.Paste
			if !keycap.Mac {
				kLabel = "⌘ V"
			}
			kDown = (t >= 5.90 && t < 6.25) || (t >= 6.90 && t < 7.25) || (t >= 7.90 && t < 8.25)
			kCol = pal.ok
		}
		kBg, kFg, kBdr := pal.glassHi, pal.catFg.rgba(0.96), kCol.rgba(0.55)
		if kDown {
			kBg, kFg, kBdr = kCol.rgba(0.95), s.RGB(255, 255, 255), kCol.rgba(1)
		}

		return demoKey{kLabel, kBg, kFg, kBdr}
	}
	label := func() string { return state().label }
	keyBtn := ui.ButtonBase().Key("stack-keycap").Label(label).Style(
		s.Direction(s.Horizontal), s.Position(s.Absolute),
		s.Left(func() float32 { return size.Get().Width*0.5 - 54 }),
		s.Top(func() float32 { return size.Get().Height - 150 }),
		s.Height(38), s.Padding(0, 18, 0, 18), s.Radius(8),
		s.Background(func() s.Color { return state().bg }),
		s.BorderWidth(1.4), s.BorderColor(func() s.Color { return state().border }),
		s.Align(s.Center), s.Gap(8),
	)
	keyBtn.Style(s.Opacity(func() float32 {
		if label() == "" {
			return 0
		}
		return 1
	}))
	keyBtn.Children(func() {
		ui.Text(label).Style(s.Font("monospace"), s.FontSize(13.5), s.TextColor(func() s.Color { return state().fg }), s.NoWrap(true))
	})

	keyBtn.OnClick(func() {
		st.stackRotExtra = (st.stackRotExtra + 1) % 3
		st.rippleAt = ui.Current().Now()
		st.rippleOrigin = ui.Point{X: 0.33, Y: 0.54}
		st.changed()
	})
}

// Page 4: 3-Act Floating Stack demo:
//  1. Copy 3 items to build a 3D stacked card deck
//  2. Press Shift+Right (⇧ →) to cycle which card sits on top (changing pop order)
//  3. Paste (⌘V) in the newly chosen order onto the right-hand targets
func renderWelcomePageStack(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, frame func() welcomeFrame, tr func(string) string, compact bool, topPad float32) {
	sample := func(f welcomeFrame) float64 { return st.stackTime(f.now, f.reduced) }
	stepAt := func(t float64) int {
		if t >= 5.8 {
			return 2
		}
		if t >= 3.2 {
			return 1
		}
		return 0
	}
	c := ui.Current()

	renderWelcomeHeading(k, "05 · STACK MODE", tr("悬浮模式，复制堆叠粘贴出栈"), pal.cyan, topPad, compact)
	if !compact {
		renderModeChips(pal, []string{tr("复制堆叠"), tr("切换顺序"), tr("粘贴出栈")}, func() int { return stepAt(sample(frame())) }, pal.cyan, topPad, func(idx int) {
			offsets := [3]float64{0.1, 3.3, 5.85}
			st.pageAt = ui.Current().Now()
			st.stackOffset = offsets[idx]
			st.changed()
		})
	}

	vals := [3]string{"Alex Chen", "alex@unic.app", "UC-2048"}
	tags := [3]string{"#1", "#2", "#3"}

	cardW := float32(230)
	srcW := float32(210)
	dstW := float32(252)
	marginX := float32(60)
	if compact {
		cardW = 168
		srcW = 152
		dstW = 164
		marginX = 24
	}
	// The deck changes only on copy, rotation and paste cues.
	type deckState struct{ pushed, rotations, popped int }
	ui.DynamicOn(func() deckState {
		pushed, rotations, popped := stackTimeline(sample(frame()), st.stackRotExtra)
		return deckState{pushed, rotations, popped}
	}, func(d deckState) {
		pushed, popped := d.pushed, d.popped
		remaining, popOrder := buildStackDeck(d.pushed, d.rotations, d.popped)
		rowY := func(i int, offset float32) func() float32 {
			return func() float32 {
				return c.Size().Get().Height*[3]float32{.40, .54, .68}[i] + offset
			}
		}

		// Left-hand source items (where the cursor copies each card from!).
		for i := range 3 {
			copied := i < pushed
			bg, bdr := pal.glass, pal.border
			if copied {
				bg, bdr = pal.accent.rgba(0.14), pal.accent.rgba(0.50)
			}

			ui.Row().Key(fmt.Sprintf("fs-%d", i)).Style(s.Position(s.Absolute), s.Left(marginX), s.Top(rowY(i, -21)), s.Width(srcW), s.Height(42), s.Padding(0, 14, 0, 14), s.Radius(9), s.Background(bg), s.BorderWidth(1.2), s.BorderColor(bdr), s.Align(s.Center), s.Gap(8)).Children(func() {

				ui.Text(vals[i]).Style(s.Font("monospace"), s.FontSize(13.5), s.TextColor(pal.catFg.rgba(0.95)), s.NoWrap(true))
				ui.Spacer()

				ui.Text(tags[i]).Style(s.Font("monospace"), s.FontSize(10.5), s.TextColor(p.textMuted), s.NoWrap(true))
			})
		}

		// Right-hand paste target lines (cursor moves directly onto each line to paste!).
		for i := range 3 {
			filled := i < popped && i < len(popOrder)
			lineCol, txt, txtCol, tagTxt, tagCol := pal.borderHi, "…", p.textMuted, fmt.Sprintf("0%d", i+1), p.textMuted
			if filled {
				cardIdx := popOrder[i]
				lineCol, txt, txtCol, tagTxt, tagCol = pal.ok.rgba(0.90), vals[cardIdx], pal.catFg.rgba(0.96), tags[cardIdx]+" ✓", pal.ok.rgba(0.95)
			}

			ui.Column().Key(fmt.Sprintf("fd-%d", i)).Style(s.Position(s.Absolute), s.Right(marginX), s.Top(rowY(i, -18)), s.Width(dstW), s.Gap(6)).Children(func() {
				ui.Row().Style(s.Width(s.Fill)).Children(func() {

					ui.Text(txt).Style(s.Font("monospace"), s.FontSize(14), s.TextColor(txtCol), s.NoWrap(true))
					ui.Spacer()

					ui.Text(tagTxt).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(tagCol), s.NoWrap(true))
				})

				ui.Box().Style(s.Width(s.Fill), s.Height(2.5), s.Background(lineCol)).AccessHidden(true)
			})
		}

		// Trailing 3D-layered card stack: follows cursor smoothly and flips to left-of-cursor when pasting on the right!
		cursor := func() (float32, float32) {
			f := frame()
			size := c.Size().Get()
			w, h := size.Width, size.Height
			cx, cy := st.stackCursorPos(ui.Rect{W: w, H: h}, f.now, f.reduced)
			stackLeft := cx + 26
			if cx > w*0.58 {
				stackLeft = cx - cardW - 26
			}
			return min(max(stackLeft, marginX), w-marginX-cardW), min(max(cy+14, topPad+112), h-196)
		}

		for layer, cardIdx := range remaining {
			isTop := layer == len(remaining)-1
			depthFromTop := len(remaining) - 1 - layer
			lx := func() float32 {
				x, _ := cursor()
				return max(24, x-float32(depthFromTop)*10)
			}
			ly := func() float32 {
				_, y := cursor()
				return y - float32(depthFromTop)*18
			}
			bdr, bg := pal.borderHi, pal.glass
			if isTop {
				bdr, bg = pal.cyan.rgba(0.78), pal.glassHi
			}

			ui.Column().Key(fmt.Sprintf("stack-card-%d", cardIdx)).Style(s.Position(s.Absolute), s.Left(lx), s.Top(ly), s.Width(cardW), s.Padding(13, 16), s.Radius(11), s.Background(bg), s.BorderWidth(1.4), s.BorderColor(bdr), s.Gap(5)).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {

					ui.Text(tags[cardIdx]).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(pal.cyan.rgba(0.95)), s.NoWrap(true))
					ui.Spacer()
					if isTop {

						ui.Text("TOP · NEXT").Style(s.Font("monospace"), s.FontSize(10), s.TextColor(pal.cyan.rgba(1)), s.NoWrap(true))
					}
				})

				ui.Text(vals[cardIdx]).Style(s.Font("monospace"), s.FontSize(14.5), s.TextColor(pal.catFg.rgba(0.98)), s.NoWrap(true))
			})
		}

	})
	renderStackKeycap(pal, st, func() float64 { return sample(frame()) }, stepAt)
}

// Page 5: Plugin Marketplace constellation magnetically docking into your Personalized Clipboard.
func renderWelcomePagePlugins(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, clock func() welcomeFrame, tr func(string) string, compact bool, topPad float32) {
	size := ui.Current().Size()
	renderWelcomeHeading(k, "06 · PLUGIN MARKETPLACE", tr("插件系统，定制剪贴板"), pal.purple, topPad, compact)

	type marketPlugin struct {
		name, runtime, raw, out string
	}
	plugins := [4]marketPlugin{
		{
			name:    tr("链接净化"),
			runtime: "Lua · 0.4ms",
			raw:     "https://unic.app/docs?utm_source=x&spm=2026",
			out:     "https://unic.app/docs",
		},
		{
			name:    tr("本地 OCR"),
			runtime: "Go · Offline",
			raw:     "[ PNG 1280×720 ]",
			out:     "星云科技 · 91310000MA1K8829X",
		},
		{
			name:    tr("AI 翻译"),
			runtime: "Plugin · Stream",
			raw:     "Local-first clipboard sync",
			out:     "本地优先的跨端剪贴板同步",
		},
		{
			name:    tr("JSON 美化"),
			runtime: "Lua · 0.2ms",
			raw:     `{"sync":"e2ee","native":true}`,
			out:     "{\n  \"sync\": \"e2ee\", \"native\": true\n}",
		},
	}

	// Left-center: Living Personalized Clipboard core that mutates as plugins dock in.
	type dock struct {
		plugin int
		ready  bool
	}
	ui.DynamicOn(func() dock {
		f := clock()
		return dock{st.pluginIdx, st.pluginTime(f.now, f.reduced) >= 1.0}
	}, func(d dock) {
		active := plugins[d.plugin]
		activeCol := pal.pluginColor(d.plugin)
		docked := d.ready
		bodyText := active.raw
		bodyCol := p.textSub
		statusTag := "RAW"
		statusCol := p.textMuted
		if docked {
			bodyText = active.out
			bodyCol = pal.catFg.rgba(0.98)
			statusTag = tr("已装配") + " · " + active.name
			statusCol = activeCol.rgba(0.98)
		}

		clipW := func() float32 { return min(max(size.Get().Width*0.38, 340), 440) }
		clipLeft := func() float32 { return max(44, size.Get().Width*0.41-clipW()) }
		clipTop := func() float32 { return size.Get().Height*0.56 - 84 }

		ui.Column().Key("personal-clipboard").Style(s.Position(s.Absolute), s.Left(clipLeft), s.Top(clipTop), s.Width(clipW), s.Padding(20, 22), s.Radius(13), s.Background(pal.glassHi), s.BorderWidth(1.4), s.BorderColor(activeCol.rgba(0.60)), s.Gap(14)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {

				ui.Text(tr("你的剪贴板")).Style(s.FontSize(14), s.TextColor(pal.catFg.rgba(0.95)), s.NoWrap(true))
				ui.Spacer()
				ui.Row().Style(s.Gap(5), s.Align(s.Center)).Children(func() {
					for i := range 4 {
						ledA := float32(0.22)
						if i == d.plugin {
							ledA = 1
						}

						ui.Box().Style(s.Width(7), s.Height(7), s.Radius(1.5), s.Background(pal.pluginColor(i).rgba(ledA))).AccessHidden(true)
					}
				})
			})

			ui.Text(bodyText).Key("plug-body").Style(s.Font("monospace"), s.FontSize(16), s.TextColor(bodyCol))
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {

				ui.Text(statusTag).Key("plug-status").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(statusCol), s.NoWrap(true))
				ui.Spacer()

				ui.Text(active.runtime).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.textMuted), s.NoWrap(true))
			})
		})

	})

	// Right open pixel field: Floating Plugin Marketplace label + 4 clickable pluggable satellites.

	ui.Text("MARKETPLACE · "+tr("插件市场")).Key("market-label").Style(s.Position(s.Absolute), s.Left(func() float32 { return size.Get().Width * .58 }), s.Top(topPad+20), s.Font("monospace"), s.FontSize(12), s.TextColor(p.textMuted))

	satW := float32(182)
	if compact {
		satW = 124
	}

	for i, pl := range plugins {
		idx := i
		col := pal.pluginColor(idx)
		active := func() bool {
			clock()
			return idx == st.pluginIdx
		}
		bdr := func() s.Color {
			if active() {
				return col.rgba(0.70)
			}
			return pal.border
		}
		led := func() s.Color {
			if active() {
				return col.rgba(1)
			}
			return pal.base.rgba(0.25)
		}

		sx := func() float32 { return pluginMarketCoords[idx][0]*size.Get().Width - satW*0.5 }
		sy := func() float32 { return pluginMarketCoords[idx][1]*size.Get().Height - 32 }

		sat := ui.ButtonBase().Key(fmt.Sprintf("market-%d", idx)).Style(s.Direction(s.Vertical), s.Position(s.Absolute), s.Left(sx), s.Top(sy), s.Width(satW), s.Padding(12, 16), s.Radius(10), s.Background(pal.glassHi), s.BorderWidth(1.2), s.BorderColor(bdr), s.Gap(5)).
			Role(ui.RoleButton).Label(pl.name)
		sat.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {

				ui.Text(pl.name).Style(s.FontSize(14), s.TextColor(pal.catFg.rgba(0.96)), s.NoWrap(true))
				ui.Spacer()

				ui.Box().Style(s.Width(7), s.Height(7), s.Radius(1.5), s.Background(led)).AccessHidden(true)
			})

			ui.Text(pl.runtime).Style(s.Font("monospace"), s.FontSize(11), s.TextColor(p.textMuted), s.NoWrap(true))
		})

		sat.OnClick(func() {
			st.pluginIdx = idx
			st.pluginAt = ui.Current().Now()
			st.rippleAt = st.pluginAt
			st.rippleOrigin = ui.Point{X: 0.41, Y: 0.56}
			st.changed()
		})
	}
}

// Page 6: Borderless Full-Bleed X-Ray Provenance Trace + Physical Local-Shield Wall
// + Dual-Layer Live Pixel Memory & CPU Horizon (zero boxed cards!).
func renderWelcomePagePrivacy(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, frame func() welcomeFrame, tr func(string) string, compact bool, topPad float32) {
	size := ui.Current().Size()
	sample := func() float64 {
		f := frame()
		return st.privacyTime(f.now, f.reduced)
	}
	renderWelcomeHeading(k, "07 · PRIVACY & AUDIT", tr("隐私与透明，清清楚楚"), pal.ok, topPad, compact)

	screenX := func(i int, offset float32) func() float32 {
		return func() float32 { return [4]float32{.10, .36, .64, .90}[i]*size.Get().Width + offset }
	}
	mainY := func() float32 { return size.Get().Height*.37 + 20 }
	localY := func(offset float32) func() float32 {
		return func() float32 { return size.Get().Height*.56 + offset }
	}

	// Bare floating X-Ray typography pinned directly to the 4 luminous beam anchors (zero boxes!).
	type anchorSpec struct {
		title, sub string
		timeAt     float64
		col        welcomeRGB
		alignRight bool
	}
	anchors := [4]anchorSpec{
		{title: "VS Code", sub: "⌘C · 14:32:08", timeAt: 0.0, col: pal.accent},
		{title: tr("去重合并") + " ×2", sub: "DEDUP", timeAt: 1.35, col: pal.accent},
		{title: tr("加密同步"), sub: "E2EE → iPhone", timeAt: 2.65, col: pal.cyan},
		{title: "Terminal", sub: tr("已粘贴 ✓"), timeAt: 3.85, col: pal.ok, alignRight: true},
	}

	for i, an := range anchors {
		titleCol := func() s.Color {
			if sample() >= an.timeAt {
				return pal.catFg.rgba(0.96)
			}
			return p.textSub
		}
		subCol := func() s.Color {
			if sample() >= an.timeAt {
				return an.col.rgba(0.95)
			}
			return p.textMuted
		}
		offset := float32(-4)
		if an.alignRight {
			offset = -88
		}

		colBox := ui.Column().Key(fmt.Sprintf("xray-%d", i)).Style(s.Position(s.Absolute), s.Left(screenX(i, offset)), s.Top(mainY), s.Gap(4)).PassThrough(true)
		if an.alignRight {

			colBox.Style(s.Width(116), s.Align(s.End))
		}
		colBox.Children(func() {

			ui.Text(an.title).Style(s.FontSize(16), s.TextColor(titleCol), s.NoWrap(true))

			ui.Text(an.sub).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(subCol), s.NoWrap(true))
		})
	}

	// Lower sensitive track: 1Password -> vertical emerald Local-Shield laser wall (zero boxes!).

	ui.Column().Key("xray-1p").Style(s.Position(s.Absolute), s.Left(screenX(0, -4)), s.Top(localY(16)), s.Gap(4)).PassThrough(true).Children(func() {

		ui.Text("1Password").Style(s.FontSize(16), s.TextColor(pal.catFg.rgba(0.95)), s.NoWrap(true))

		ui.Text("••••••••").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.textMuted), s.NoWrap(true))
	})

	ui.Column().Key("xray-shield").Style(s.Position(s.Absolute), s.Left(screenX(1, 18)), s.Top(localY(-20)), s.Gap(4)).PassThrough(true).Children(func() {

		ui.Text(tr("仅本机 🔒")).Style(s.FontSize(16), s.TextColor(pal.ok.rgba(0.98)), s.NoWrap(true))

		ui.Text(tr("禁止同步")).Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(pal.ok.rgba(0.75)), s.NoWrap(true))
	})

	// Monumental unboxed Memory & CPU readouts floating directly over the live pixel horizon.
	padX := float32(52)
	numSize := float32(38)
	if compact {
		padX = 20
		numSize = 22
	}
	ui.Row().Key("priv-horizon").Style(s.Position(s.Absolute), s.Left(padX), s.Right(padX), s.Bottom(94), s.Align(s.End)).PassThrough(true).Children(func() {
		ui.Column().Key("m-unicd").Style(s.Gap(4)).Children(func() {

			ui.Text("18 MB").Style(s.Font("monospace"), s.FontSize(numSize), s.TextColor(pal.ok.rgba(0.96)), s.NoWrap(true))

			ui.Text("unicd · RAM").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.textMuted), s.NoWrap(true))
		})
		ui.Spacer()
		ui.Column().Key("m-cpu").Style(s.Align(s.Center), s.Gap(4)).Children(func() {

			ui.Text(func() string {
				return fmt.Sprintf("%.1f%%", 0.2+0.1*math.Sin(sample()*2.5))
			}).Style(s.Font("monospace"), s.FontSize(numSize), s.TextColor(pal.cyan.rgba(0.96)), s.NoWrap(true))

			ui.Text("CPU · NATIVE GO").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.textMuted), s.NoWrap(true))
		})
		ui.Spacer()
		ui.Column().Key("m-plug").Style(s.Align(s.End), s.Gap(4)).Children(func() {

			ui.Text("4 MB").Style(s.Font("monospace"), s.FontSize(numSize), s.TextColor(pal.catFg.rgba(0.85)), s.NoWrap(true))

			ui.Text("PLUGINS · RAM").Style(s.Font("monospace"), s.FontSize(11.5), s.TextColor(p.textMuted), s.NoWrap(true))
		})
	})
}

func renderWelcomePager(pal welcomePixelPalette, st *welcomeTourState) {

	ui.Row().Key("px-pager").Style(s.Padding(6, 9), s.Radius(8), s.Background(pal.glass), s.BorderWidth(1), s.BorderColor(pal.border), s.Gap(5), s.Align(s.Center)).Children(func() {

		for i := range welcomePageCount {
			idx := i
			w := float32(18)
			col := pal.base.rgba(0.14)
			if idx < st.page {
				col = pal.accent.rgba(0.42)
			}
			if idx == st.page {
				w = 38
				col = pal.accent.rgba(1)
			}

			seg := ui.Box().Key(fmt.Sprintf("pseg-%d", idx)).Style(s.Width(w), s.Height(7), s.Radius(1.5), s.Background(col)).
				Role(ui.RoleButton).Label(strconv.Itoa(idx + 1))
			seg.OnClick(func() {
				st.goPage(idx, ui.Current().Now())
			})
		}
	})
}

// Floating bottom HUD directly over the open 13px pixel field.
func renderWelcomeBottomHUD(k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, m Model, a Actions, tr func(string) string) {
	isLast := st.page == welcomePageCount-1
	ui.Row().Key("welcome-hud").Style(s.Position(s.Absolute), s.Left(40), s.Right(40), s.Bottom(24), s.Align(s.Center)).Children(func() {
		ui.Row().Key("hud-left").Style(s.Width(116), s.Align(s.Center)).Children(func() {
			if st.page > 0 {
				actionButton(k, "welcome-prev", tr("上一步"), desktopkit.Standard, desktopkit.SizeSmall, false, false, func() {
					st.goPage(st.page-1, ui.Current().Now())
				})
			}
		})

		ui.Spacer()

		renderWelcomePager(pal, st)

		ui.Spacer()

		ui.Row().Key("hud-right").Style(s.Width(116), s.Justify(s.End), s.Align(s.Center)).Children(func() {
			if isLast {
				actionButton(k, "begin", tr("开始使用"), desktopkit.Primary, desktopkit.SizeMedium, m.PendingStart || m.Entering, m.PendingStart || m.Entering, a.Begin)
			} else {
				actionButton(k, "welcome-next", tr("继续"), desktopkit.Primary, desktopkit.SizeMedium, false, false, func() {
					st.goPage(st.page+1, ui.Current().Now())
				})
			}
		})
	})
	_ = p
}
