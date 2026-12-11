package setupui

import (
	"fmt"
	"math"
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

type welcomeTourState struct {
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
	rootBounds    ui.Rect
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
	elapsed := now.Sub(st.sixWaveAt).Seconds()
	if elapsed >= 2.7 {
		st.sixSender = (st.sixSender + 1) % 6
		st.sixWaveAt = now
		st.rippleAt = now
		st.rippleOrigin = ui.Point{X: sixOrbitCoords[st.sixSender][0], Y: sixOrbitCoords[st.sixSender][1]}
		return 0
	}
	return elapsed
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
	elapsed := now.Sub(st.pluginAt).Seconds()
	if elapsed >= 3.2 {
		st.pluginIdx = (st.pluginIdx + 1) % 4
		st.pluginAt = now
		st.rippleAt = now
		st.rippleOrigin = ui.Point{X: 0.41, Y: 0.56}
		return 0
	}
	return elapsed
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

func renderWelcome(c *ui.Context, k desktopkit.Kit, m Model, a Actions, tr func(string) string, compact bool, topBand float32) {
	p := paletteFor(k)
	pal := welcomePalette(k.Dark)
	now := time.Now()
	reduced := c.Preferences().ReduceMotion

	root := ui.Box(c.Key("welcome-pixel-root")).Fill().Clip()
	st := ui.Local(root, "setupui.welcomeTour", func() welcomeTourState {
		return welcomeTourState{}
	})
	st.ensureInit(now)

	if !reduced {
		c.After(16 * time.Millisecond)
	}

	// Keyboard pagination: Left / Right / Enter / 1-7 (suppressed while migration prompt is open).
	if !m.MigrationPromptOpen {
		handleWelcomeShortcuts(c, st, now, m, a)
	}

	px, py, hovered := root.PointerPosition()
	pointer := ui.Point{X: px, Y: py}

	root.Draw(func(pt *ui.Painter, rc ui.Rect) {
		st.rootBounds = rc
		drawWelcomeMatrix(pt, rc, st, pal, pointer, hovered)
		drawWelcomeFX(pt, rc, st, pal)
	})

	root.Children(func() {
		// Top macOS traffic-light clearance & drag band.
		dragH := max(topBand, float32(36))
		drag := ui.Row(c.Key("welcome-top-band")).Absolute().Top(0).Left(0).Right(0).Height(dragH).Padding(0, 20).AlignItems(ui.Center)
		if topBand > 0 {
			drag.DragWindow()
		}
		drag.Children(func() {
			ui.Spacer(c)
			meta := fmt.Sprintf("0%d / 0%d", st.page+1, welcomePageCount)
			ui.Text(c.Key("welcome-step-meta"), meta).Font("monospace").FontSize(11).TextColor(p.textMuted).AccessHidden(true)
		})

		topPad := max(topBand+12, float32(48))
		switch st.page {
		case 0:
			renderWelcomePageReady(c, k, p, pal, m, a, tr, compact)
		case 1:
			renderWelcomePageSync(c, k, p, pal, st, now, reduced, tr, compact, topPad)
		case 2:
			renderWelcomePageSix(c, k, p, pal, st, now, reduced, tr, compact, topPad)
		case 3:
			renderWelcomePageQuickPanel(c, k, p, pal, st, now, reduced, tr, compact, topPad)
		case 4:
			renderWelcomePageStack(c, k, p, pal, st, now, reduced, tr, compact, topPad)
		case 5:
			renderWelcomePagePlugins(c, k, p, pal, st, now, reduced, tr, compact, topPad)
		case 6:
			renderWelcomePagePrivacy(c, k, p, pal, st, now, reduced, tr, compact, topPad)
		}

		renderWelcomeBottomHUD(c, k, p, pal, st, m, a, tr, now)
	})

	renderWelcomeMigrationPrompt(c, k, p, m, a, tr)
}

func renderWelcomeMigrationPrompt(c *ui.Context, k desktopkit.Kit, p setupColors, m Model, a Actions, tr func(string) string) {
	open := m.MigrationPromptOpen
	var body func()
	if m.Source != "" {
		body = func() {
			ui.Row(c.Key("mig-prompt-src")).FillWidth().Padding(8, 11).Radius(8).
				Background(p.inset).Border(1, p.cardBorder).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Box(c).Size(6, 6).Radius(1.5).Background(k.Color("accent-500")).AccessHidden(true)
				ui.Text(c, m.Source).Font("monospace").FontSize(11.5).TextColor(p.textSub).SingleLine()
			})
		}
	}
	res := k.AlertDialog(c.Key("v1-migration-prompt"), desktopkit.AlertDialogProps{
		Open:         &open,
		Title:        tr("检测到 Unic v1 数据"),
		Description:  tr("是否将旧版历史记录、收藏与兼容设置迁移到当前版本？也可以稍后在设置中迁移。"),
		ConfirmLabel: tr("迁移旧数据"),
		CancelLabel:  tr("暂不迁移，直接进入"),
	}, body)
	switch {
	case res.Confirmed:
		if a.ConfirmMigration != nil {
			a.ConfirmMigration()
		}
	case res.Cancelled:
		if a.SkipMigration != nil {
			a.SkipMigration()
		}
	case m.MigrationPromptOpen && !open:
		if a.DismissMigrationPrompt != nil {
			a.DismissMigrationPrompt()
		}
	}
}

func handleWelcomeShortcuts(c *ui.Context, st *welcomeTourState, now time.Time, m Model, a Actions) {
	switch {
	case c.Shortcut(0, ui.KeyRight):
		st.goPage(st.page+1, now)
	case c.Shortcut(0, ui.KeyLeft):
		st.goPage(st.page-1, now)
	case c.Shortcut(0, ui.KeyEnter):
		if st.page < welcomePageCount-1 {
			st.goPage(st.page+1, now)
		} else if !m.PendingStart && !m.Entering && a.Begin != nil {
			a.Begin()
		}
	default:
		keys := [7]ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7}
		for i, key := range keys {
			if c.Shortcut(0, key) {
				st.goPage(i, now)
				break
			}
		}
	}
}

func renderWelcomeHeading(c *ui.Context, k desktopkit.Kit, kicker, title string, accent welcomeRGB, topPad float32, compact bool) {
	left := float32(52)
	titleSize := float32(36)
	kickerSize := float32(12)
	if compact {
		left = 22
		titleSize = 22
		kickerSize = 11
	}
	ui.Column(c.Key("ed-head")).Absolute().Left(left).Top(topPad + 6).Gap(8).Children(func() {
		ui.Row(c.Key("ed-kicker-row")).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Box(c.Key("ed-cursor")).Width(7).Height(13).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
				a := float32(0.95)
				if !pt.Preferences().ReduceMotion && (pt.Now().UnixMilli()/430)%2 == 1 {
					a = 0.16
				}
				pt.Fill(rc, accent.rgba(a), 1)
			})
			ui.Text(c.Key("ed-kicker"), kicker).Font("monospace").FontSize(kickerSize).TextColor(accent.rgba(0.95))
		})
		k.Text(c.Key("ed-title"), title, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).
			FontSize(titleSize).LetterSpacing(-0.6)
	})
}

func renderModeChips(c *ui.Context, pal welcomePixelPalette, labels []string, active int, accent welcomeRGB, topPad float32, onPick func(int)) {
	ui.Row(c.Key("mode-chips")).Absolute().Right(44).Top(topPad + 10).Gap(8).Children(func() {
		for i, lbl := range labels {
			idx := i
			on := idx == active
			bg := pal.glass
			bdr := pal.border
			fg := pal.base.rgba(0.58)
			if on {
				bg = accent.rgba(0.16)
				bdr = accent.rgba(0.45)
				fg = accent.rgba(1)
			}
			btn := ui.Row(c.Key(fmt.Sprintf("mchip-%d", idx))).Height(30).PaddingX(13).Radius(7).
				Background(bg).Border(1, bdr).AlignItems(ui.Center).Gap(6).
				Role(ui.RoleButton).Label(lbl)
			btn.Children(func() {
				dotA := float32(0.35)
				if on {
					dotA = 1
				}
				ui.Box(c).Size(6, 6).Radius(1.2).Background(fg.Alpha(dotA)).AccessHidden(true)
				ui.Text(c, lbl).FontSize(12).TextColor(fg).NoWrap()
			})
			if btn.Clicked() {
				onPick(idx)
			}
		}
	})
}

// Page 0: Full-bleed Pixel Cat Monument + "一切就绪" blinking pixel cursor.
func renderWelcomePageReady(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, a Actions, tr func(string) string, compact bool) {
	spacerH := float32(168)
	titleSize := float32(20)
	if compact {
		spacerH = 98
		titleSize = 16
	}
	ui.Column(c.Key("p0-center")).Fill().Padding(0, 28, 40).AlignItems(ui.Center).Justify(ui.Center).Gap(16).Children(func() {
		// Reserves centered vertical space for the pixel Cat + Unic lockup drawn in welcome_matrix.go.
		ui.Box(c.Key("p0-lockup-spacer")).Width(560).Height(spacerH).AccessHidden(true)

		ui.Row(c.Key("p0-ready-row")).AlignItems(ui.Center).Gap(10).Children(func() {
			k.Text(c.Key("heading"), tr("一切就绪"), desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true}).
				FontSize(titleSize).TextColor(p.textSub)
			ui.Box(c.Key("p0-cursor")).Width(9).Height(18).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
				alpha := float32(0.92)
				if pt.Preferences().ReduceMotion {
					alpha = 0.70
				} else if (pt.Now().UnixMilli()/450)%2 == 1 {
					alpha = 0.16
				}
				pt.Fill(rc, pal.accent.rgba(alpha), 1.5)
			})
		})

		if m.Error != "" {
			renderWelcomeErrorChip(c, k, p, pal, m, a, tr)
		}
		if m.Entering {
			k.Text(c.Key("starting"), tr("正在启动应用…"), desktopkit.TextProps{Role: desktopkit.RoleCaption}).FontSize(12).TextColor(p.textSub)
		}
	})
}

func renderWelcomeErrorChip(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, m Model, a Actions, tr func(string) string) {
	ui.Row(c.Key("chip-err")).Padding(6, 12).Radius(8).Background(p.errBg).Border(1, p.errEdge).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Text(c.Key("detection-error"), tr(m.Error)).FontSize(11.5).TextColor(p.errFg)
		actionButton(c, k, "redetect", tr("重试"), desktopkit.Link, desktopkit.SizeSmall, "", m.Entering, false, a.Redetect)
		actionButton(c, k, "manual", tr("手动选择目录"), desktopkit.Link, desktopkit.SizeSmall, "", m.Entering, false, a.Pick)
	})
	_ = pal
}

// Page 1: Full-bleed diagonal sync highway + encryption barrier.
func renderWelcomePageSync(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, now time.Time, reduced bool, tr func(string) string, compact bool, topPad float32) {
	t := st.syncTime(now, reduced)
	step := 0
	if t >= 4.2 {
		step = 2
	} else if t >= 1.5 {
		step = 1
	}

	renderWelcomeHeading(c, k, "02 · SYNC", tr("多设备同步，跨网也可用"), pal.accent, topPad, compact)
	if !compact {
		renderModeChips(c, pal, []string{tr("本机复制"), tr("局域网直连"), tr("跨网加密")}, step, pal.accent, topPad, func(idx int) {
			offsets := [3]float64{0.1, 1.55, 4.45}
			st.pageAt = now
			st.syncOffset = offsets[idx]
		})
	}

	// Bottom-left MacBook slab (scaled for 1100×720).
	macBdr := pal.borderHi
	if t < 1.3 || (t > 4.2 && t < 5.0) {
		macBdr = pal.accent.rgba(0.60)
	}
	slabW := float32(280)
	if compact {
		slabW = 204
	}
	ui.Column(c.Key("sync-mac")).Absolute().Left(60).Bottom(116).Width(slabW).Padding(18, 20).Radius(12).
		Background(pal.glassHi).Border(1.2, macBdr).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, "MacBook Pro").Font("monospace").FontSize(12).TextColor(p.textMuted)
			ui.Spacer(c)
			ui.Text(c, "⌘C").Font("monospace").FontSize(12).TextColor(pal.accent.rgba(1))
		})
		ui.Text(c, "unic sync --e2ee").Font("monospace").FontSize(15).TextColor(pal.catFg.rgba(0.96))
		ui.Text(c, "LOCAL · Terminal").Font("monospace").FontSize(10.5).TextColor(p.textMuted)
	})

	// Center barrier pill.
	bText, bCol := "CAPTURING ⌘C", pal.base
	switch step {
	case 1:
		bText, bCol = "⚡ LAN · 2ms", pal.ok
	case 2:
		bText, bCol = "🔒 E2EE RELAY", pal.accent
	}
	ui.Box(c.Key("sync-barrier")).Absolute().Left(0).Right(0).Top(0).Bottom(0).Center().PassThrough().Children(func() {
		ui.Row(c).Height(38).PaddingX(16).Radius(8).Background(pal.glassHi).Border(1.2, bCol.rgba(0.50)).AlignItems(ui.Center).Children(func() {
			ui.Text(c, bText).Font("monospace").FontSize(12.5).TextColor(bCol.rgba(0.98)).NoWrap()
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
	ui.Column(c.Key("sync-peer")).Absolute().Right(60).Top(topPad+114).Width(slabW).Padding(18, 20).Radius(12).
		Background(pal.glassHi).Border(1.2, peerBdr).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Children(func() {
			ui.Text(c, peerName).Font("monospace").FontSize(12).TextColor(p.textMuted)
			ui.Spacer(c)
			ui.Text(c, peerNet).Font("monospace").FontSize(12).TextColor(pal.ok.rgba(0.95))
		})
		ui.Text(c, peerCode).Font("monospace").FontSize(15).TextColor(pal.catFg.rgba(0.96))
		ui.Text(c, peerState).Font("monospace").FontSize(10.5).TextColor(p.textMuted)
	})
}

// Page 2: Full-canvas 6-platform constellation (click any satellite to broadcast!).
func renderWelcomePageSix(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, now time.Time, reduced bool, tr func(string) string, compact bool, topPad float32) {
	renderWelcomeHeading(c, k, "03 · 6 PLATFORMS", tr("横跨 6 端，全平台可用"), pal.cyan, topPad, compact)

	wt := st.sixWaveTime(now, reduced)
	pOut := clamp01((wt - 0.65) / 0.85)
	nodes := [6][2]string{
		{"macOS", "⌥V · Quick Panel"},
		{"Windows", "Win+V · Native"},
		{"Linux", "Wayland / X11"},
		{"iOS", "In-process Go"},
		{"Android", "E2EE Sync"},
		{"CLI", "$ unic paste"},
	}

	w, h := st.rootBounds.W, st.rootBounds.H
	if w <= 0 {
		w, h = 780, 540
	}
	for i, nd := range nodes {
		idx := i
		isSender := idx == st.sixSender
		isHit := !isSender && pOut >= 0.88
		bdr := pal.border
		led := pal.base.rgba(0.28)
		if isSender {
			bdr = pal.accent.rgba(0.60)
			led = pal.accent.rgba(1)
		} else if isHit {
			bdr = pal.ok.rgba(0.55)
			led = pal.ok.rgba(1)
		}

		nodeW := float32(174)
		if compact {
			nodeW = 124
		}
		nx := sixOrbitCoords[idx][0]*w - nodeW*0.5
		ny := sixOrbitCoords[idx][1]*h - 32
		sat := ui.Column(c.Key(fmt.Sprintf("sat-%d", idx))).Absolute().Left(nx).Top(ny).Width(nodeW).
			Padding(12, 16).Radius(10).Background(pal.glassHi).Border(1.2, bdr).Gap(5).
			Role(ui.RoleButton).Label(nd[0])
		sat.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, nd[0]).FontSize(14).TextColor(pal.catFg.rgba(0.96)).NoWrap()
				ui.Spacer(c)
				ui.Box(c).Size(7, 7).Radius(1.5).Background(led).AccessHidden(true)
			})
			ui.Text(c, nd[1]).Font("monospace").FontSize(11).TextColor(p.textMuted).NoWrap()
		})
		if sat.Clicked() {
			st.sixSender = idx
			st.sixWaveAt = now
			st.rippleAt = now
			st.rippleOrigin = ui.Point{X: sixOrbitCoords[idx][0], Y: sixOrbitCoords[idx][1]}
		}
	}
}

// Page 3: Full-bleed code backdrop + Quick Panel structured token search (#tag @device /ext) -> Enter paste.
func renderWelcomePageQuickPanel(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, now time.Time, reduced bool, tr func(string) string, compact bool, topPad float32) {
	t := st.qpTime(now, reduced)
	step := 0
	switch {
	case t >= 3.7:
		step = 2
	case t >= 2.4:
		step = 1
	}

	renderWelcomeHeading(c, k, "04 · QUICK PANEL", tr("Quick Panel，追求高效"), pal.accent, topPad, compact)
	if !compact {
		renderModeChips(c, pal, []string{"# " + tr("标签"), "@ " + tr("设备"), "/ " + tr("后缀")}, step, pal.accent, topPad, func(idx int) {
			offsets := [3]float64{1.3, 2.6, 3.9}
			st.pageAt = now
			st.qpOffset = offsets[idx]
		})
	}

	renderQuickPanelCodeBackdrop(c, p, pal, t, topPad)

	// Floating Quick Panel modal open from 0.35s to 5.35s.
	if t >= 0.35 && t < 5.35 {
		hasTag := t >= 1.15
		hasDev := t >= 2.45
		hasExt := t >= 3.70
		renderQuickPanelTokenModal(c, p, pal, tr, hasTag, hasDev, hasExt, compact)
	}

	// Bottom-right keycap indicator synced to each token & Enter paste.
	kLabel, kDown := "⌥ V", t > 0.12 && t < 0.50
	kCol := pal.accent
	switch {
	case t >= 4.95:
		kLabel = "Enter ↵"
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
		kBg, kFg, kBdr = kCol.rgba(0.95), ui.RGB(255, 255, 255), kCol.rgba(1)
	}
	ui.Row(c.Key("qp-keycap")).Absolute().Right(52).Bottom(106).Height(38).PaddingX(16).Radius(8).
		Background(kBg).Border(1.3, kBdr).AlignItems(ui.Center).Children(func() {
		ui.Text(c, kLabel).Font("monospace").FontSize(13).TextColor(kFg).NoWrap()
	})
}

func renderQuickPanelSearchBar(c *ui.Context, p setupColors, pal welcomePixelPalette, tr func(string) string, hasTag, hasDev, hasExt bool) {
	ui.Row(c.Key("qp-inp")).FillWidth().Height(40).PaddingX(12).Radius(8).
		Background(pal.bg).Border(1.2, pal.accent.rgba(0.55)).AlignItems(ui.Center).Gap(7).Children(func() {
		if hasTag {
			renderTokenChip(c.Key("tok-tag"), pal.purple, "#"+tr("配置"))
		}
		if hasDev {
			renderTokenChip(c.Key("tok-dev"), pal.cyan, "@MacBook")
		}
		if hasExt {
			renderTokenChip(c.Key("tok-ext"), pal.ok, "/json")
		}
		if !hasTag && !hasDev && !hasExt {
			ui.Text(c, "#"+tr("标签")+"  @"+tr("设备")+"  /"+tr("后缀")).Font("monospace").FontSize(12).TextColor(p.textMuted).NoWrap()
		}
		ui.Box(c.Key("qp-inp-caret")).Width(6).Height(15).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
			a := float32(0.92)
			if !pt.Preferences().ReduceMotion && (pt.Now().UnixMilli()/420)%2 == 1 {
				a = 0.16
			}
			pt.Fill(rc, pal.accent.rgba(a), 1)
		})
		ui.Spacer(c)
		ui.Text(c, "ESC").Font("monospace").FontSize(10.5).TextColor(p.textMuted)
	})
}

func renderQuickPanelTokenModal(c *ui.Context, p setupColors, pal welcomePixelPalette, tr func(string) string, hasTag, hasDev, hasExt, compact bool) {
	modalW := float32(520)
	if compact {
		modalW = 360
	}
	ui.Box(c.Key("qp-center")).Absolute().Left(0).Right(0).Top(50).Bottom(50).Center().PassThrough().Children(func() {
		ui.Column(c.Key("qp-modal")).Width(modalW).Padding(14).Radius(13).
			Background(pal.glassHi).Border(1.2, pal.borderHi).Gap(8).Children(func() {
			renderQuickPanelSearchBar(c, p, pal, tr, hasTag, hasDev, hasExt)
			renderQPRow(c.Key("qpr0"), pal, "prod-gateway.json", "#"+tr("配置")+" · @MacBook · /json", hasTag || hasDev || hasExt)
			if !hasTag {
				renderQPRow(c.Key("qpr1"), pal, "launch-banner.png", "#"+tr("设计")+" · @iPhone · /png", false)
				renderQPRow(c.Key("qpr2"), pal, "api-client.ts", "#"+tr("代码")+" · @MacBook · /ts", false)
			}
			if !hasDev && !hasExt {
				renderQPRow(c.Key("qpr3"), pal, "deploy-notes.md", "#"+tr("配置")+" · @iPhone · /md", false)
			}
		})
	})
}

func renderTokenChip(c *ui.Context, col welcomeRGB, label string) {
	ui.Row(c).Height(24).PaddingX(8).Radius(5).Background(col.rgba(0.18)).Border(1, col.rgba(0.55)).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Font("monospace").FontSize(12).TextColor(col.rgba(1)).NoWrap()
	})
}

func renderQuickPanelCodeBackdrop(c *ui.Context, p setupColors, pal welcomePixelPalette, t float64, topPad float32) {
	pasted := t >= 5.38
	flash := pasted && t < 6.45
	ui.Column(c.Key("qp-bg-code")).Absolute().Left(56).Top(topPad + 128).Gap(16).PassThrough().Children(func() {
		ui.Text(c, "// workspace/deploy.ts").Font("monospace").FontSize(18).TextColor(p.textMuted.Alpha(0.55))
		ui.Text(c, `import { loadConfig } from "@unic/core";`).Font("monospace").FontSize(18).TextColor(p.textMuted.Alpha(0.55))
		ui.Row(c.Key("qp-active-line")).AlignItems(ui.Center).Gap(0).Children(func() {
			ui.Text(c, `const config = "`).Font("monospace").FontSize(21).TextColor(pal.catFg.rgba(0.92)).NoWrap()
			if pasted {
				bgA := float32(0.14)
				bdrCol := ui.Transparent
				if flash {
					bgA = 0.24
					bdrCol = pal.ok.rgba(0.55)
				}
				ui.Row(c.Key("qp-pasted-pill")).Padding(3, 9).Radius(6).Background(pal.ok.rgba(bgA)).Border(1, bdrCol).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "prod-gateway.json").Font("monospace").FontSize(21).TextColor(pal.ok.rgba(0.98)).NoWrap()
				})
			}
			ui.Box(c.Key("qp-code-caret")).Width(9).Height(22).Margin(0, 3, 0, 3).AccessHidden(true).Draw(func(pt *ui.Painter, rc ui.Rect) {
				a := float32(0.92)
				if !pt.Preferences().ReduceMotion && (pt.Now().UnixMilli()/430)%2 == 1 {
					a = 0.16
				}
				pt.Fill(rc, pal.accent.rgba(a), 1.5)
			})
			ui.Text(c, `";`).Font("monospace").FontSize(21).TextColor(pal.catFg.rgba(0.92)).NoWrap()
		})
		ui.Text(c, "await loadConfig(config);").Font("monospace").FontSize(18).TextColor(p.textMuted.Alpha(0.55))
	})
}

func renderQPRow(c *ui.Context, pal welcomePixelPalette, label, meta string, sel bool) {
	bg := ui.Transparent
	bdr := ui.Transparent
	fg := pal.catFg.rgba(0.75)
	if sel {
		bg = pal.accent.rgba(0.18)
		bdr = pal.accent.rgba(0.45)
		fg = pal.catFg.rgba(1)
	}
	ui.Row(c).FillWidth().Height(38).PaddingX(12).Radius(7).Background(bg).Border(1, bdr).AlignItems(ui.Center).Children(func() {
		ui.Text(c, label).Font("monospace").FontSize(13).TextColor(fg).NoWrap()
		ui.Spacer(c)
		ui.Text(c, meta).Font("monospace").FontSize(11).TextColor(pal.accent.rgba(0.9))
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

func renderStackKeycap(c *ui.Context, pal welcomePixelPalette, st *welcomeTourState, now time.Time, t float64, step int, stackCenterX, stackBaseY float32) {
	kLabel, kDown := "⌘ C", (t >= 0.30 && t < 0.65) || (t >= 1.20 && t < 1.55) || (t >= 2.10 && t < 2.45)
	kCol := pal.accent
	switch step {
	case 1:
		kLabel = "⇧ →"
		kDown = (t >= 3.50 && t < 3.90) || (t >= 4.60 && t < 5.00)
		kCol = pal.cyan
	case 2:
		kLabel = "⌘ V"
		kDown = (t >= 5.90 && t < 6.25) || (t >= 6.90 && t < 7.25) || (t >= 7.90 && t < 8.25)
		kCol = pal.ok
	}
	kBg, kFg, kBdr := pal.glassHi, pal.catFg.rgba(0.96), kCol.rgba(0.55)
	if kDown {
		kBg, kFg, kBdr = kCol.rgba(0.95), ui.RGB(255, 255, 255), kCol.rgba(1)
	}
	keyBtn := ui.Row(c.Key("stack-keycap")).Absolute().Left(stackCenterX-54).Top(stackBaseY).Height(38).PaddingX(18).Radius(8).
		Background(kBg).Border(1.4, kBdr).AlignItems(ui.Center).Gap(8).
		Role(ui.RoleButton).Label(kLabel)
	keyBtn.Children(func() {
		ui.Text(c, kLabel).Font("monospace").FontSize(13.5).TextColor(kFg).NoWrap()
	})
	if keyBtn.Clicked() {
		st.stackRotExtra = (st.stackRotExtra + 1) % 3
		st.rippleAt = now
		st.rippleOrigin = ui.Point{X: 0.33, Y: 0.54}
	}
}

// Page 4: 3-Act Floating Stack demo:
//  1. Copy 3 items to build a 3D stacked card deck
//  2. Press Shift+Right (⇧ →) to cycle which card sits on top (changing pop order)
//  3. Paste (⌘V) in the newly chosen order onto the right-hand targets
func renderWelcomePageStack(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, now time.Time, reduced bool, tr func(string) string, compact bool, topPad float32) {
	t := st.stackTime(now, reduced)
	step := 0
	if t >= 5.8 {
		step = 2
	} else if t >= 3.2 {
		step = 1
	}

	renderWelcomeHeading(c, k, "05 · STACK MODE", tr("悬浮模式，复制堆叠粘贴出栈"), pal.cyan, topPad, compact)
	if !compact {
		renderModeChips(c, pal, []string{tr("复制堆叠"), "⇧→ " + tr("切换顺序"), tr("粘贴出栈")}, step, pal.cyan, topPad, func(idx int) {
			offsets := [3]float64{0.1, 3.3, 5.85}
			st.pageAt = now
			st.stackOffset = offsets[idx]
		})
	}

	pushed, rotations, popped := stackTimeline(t, st.stackRotExtra)
	vals := [3]string{"Alex Chen", "alex@unic.app", "UC-2048"}
	tags := [3]string{"#1", "#2", "#3"}

	remaining, popOrder := buildStackDeck(pushed, rotations, popped)

	w, h := st.rootBounds.W, st.rootBounds.H
	if w <= 0 {
		w, h = 1100, 720
	}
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
	rowYs := [3]float32{h * 0.40, h * 0.54, h * 0.68}

	// Left-hand source items (where the cursor copies each card from!).
	for i := range 3 {
		copied := i < pushed
		bg, bdr := pal.glass, pal.border
		if copied {
			bg, bdr = pal.accent.rgba(0.14), pal.accent.rgba(0.50)
		}
		ui.Row(c.Key(fmt.Sprintf("fs-%d", i))).Absolute().Left(marginX).Top(rowYs[i]-21).Width(srcW).
			Height(42).PaddingX(14).Radius(9).Background(bg).Border(1.2, bdr).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, vals[i]).Font("monospace").FontSize(13.5).TextColor(pal.catFg.rgba(0.95)).NoWrap()
			ui.Spacer(c)
			ui.Text(c, tags[i]).Font("monospace").FontSize(10.5).TextColor(p.textMuted).NoWrap()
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
		ui.Column(c.Key(fmt.Sprintf("fd-%d", i))).Absolute().Right(marginX).Top(rowYs[i] - 18).Width(dstW).Gap(6).Children(func() {
			ui.Row(c).FillWidth().Children(func() {
				ui.Text(c, txt).Font("monospace").FontSize(14).TextColor(txtCol).NoWrap()
				ui.Spacer(c)
				ui.Text(c, tagTxt).Font("monospace").FontSize(11).TextColor(tagCol).NoWrap()
			})
			ui.Box(c).FillWidth().Height(2.5).Background(lineCol).AccessHidden(true)
		})
	}

	// Trailing 3D-layered card stack: follows cursor smoothly and flips to left-of-cursor when pasting on the right!
	cx, cy := st.stackCursorPos(ui.Rect{W: w, H: h}, now, reduced)
	stackLeft := cx + 26
	if cx > w*0.58 {
		stackLeft = cx - cardW - 26
	}
	stackLeft = min(max(stackLeft, marginX), w-marginX-cardW)
	stackTop := min(max(cy+14, topPad+112), h-196)

	for layer, cardIdx := range remaining {
		isTop := layer == len(remaining)-1
		depthFromTop := len(remaining) - 1 - layer
		lx := stackLeft - float32(depthFromTop)*10
		ly := stackTop - float32(depthFromTop)*18
		bdr, bg := pal.borderHi, pal.glass
		if isTop {
			bdr, bg = pal.cyan.rgba(0.78), pal.glassHi
		}
		ui.Column(c.Key(fmt.Sprintf("stack-card-%d", cardIdx))).Absolute().Left(max(24, lx)).Top(ly).Width(cardW).
			Padding(13, 16).Radius(11).Background(bg).Border(1.4, bdr).Gap(5).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, tags[cardIdx]).Font("monospace").FontSize(11).TextColor(pal.cyan.rgba(0.95)).NoWrap()
				ui.Spacer(c)
				if isTop {
					ui.Text(c, "TOP · NEXT").Font("monospace").FontSize(10).TextColor(pal.cyan.rgba(1)).NoWrap()
				}
			})
			ui.Text(c, vals[cardIdx]).Font("monospace").FontSize(14.5).TextColor(pal.catFg.rgba(0.98)).NoWrap()
		})
	}

	renderStackKeycap(c, pal, st, now, t, step, w*0.50, h-150)
}

// Page 5: Plugin Marketplace constellation magnetically docking into your Personalized Clipboard.
func renderWelcomePagePlugins(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, now time.Time, reduced bool, tr func(string) string, compact bool, topPad float32) {
	pt := st.pluginTime(now, reduced)
	renderWelcomeHeading(c, k, "06 · PLUGIN MARKETPLACE", tr("插件系统，定制剪贴板"), pal.purple, topPad, compact)

	w, h := st.rootBounds.W, st.rootBounds.H
	if w <= 0 {
		w, h = 1100, 720
	}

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
	active := plugins[st.pluginIdx]
	activeCol := pal.pluginColor(st.pluginIdx)
	docked := pt >= 1.0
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

	clipW := min(max(w*0.38, 340), 440)
	clipLeft := w*0.41 - clipW
	clipTop := h*0.56 - 84
	ui.Column(c.Key("personal-clipboard")).Absolute().Left(max(44, clipLeft)).Top(clipTop).Width(clipW).
		Padding(20, 22).Radius(13).Background(pal.glassHi).Border(1.4, activeCol.rgba(0.60)).Gap(14).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Text(c, tr("你的剪贴板")).FontSize(14).TextColor(pal.catFg.rgba(0.95)).NoWrap()
			ui.Spacer(c)
			ui.Row(c).Gap(5).AlignItems(ui.Center).Children(func() {
				for i := range 4 {
					ledA := float32(0.22)
					if i == st.pluginIdx {
						ledA = 1
					}
					ui.Box(c).Size(7, 7).Radius(1.5).Background(pal.pluginColor(i).rgba(ledA)).AccessHidden(true)
				}
			})
		})
		ui.Text(c.Key("plug-body"), bodyText).Font("monospace").FontSize(16).TextColor(bodyCol)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c.Key("plug-status"), statusTag).Font("monospace").FontSize(11.5).TextColor(statusCol).NoWrap()
			ui.Spacer(c)
			ui.Text(c, active.runtime).Font("monospace").FontSize(11).TextColor(p.textMuted).NoWrap()
		})
	})

	// Right open pixel field: Floating Plugin Marketplace label + 4 clickable pluggable satellites.
	ui.Text(c.Key("market-label"), "MARKETPLACE · "+tr("插件市场")).Absolute().
		Left(w * 0.58).Top(topPad + 20).Font("monospace").FontSize(12).TextColor(p.textMuted)

	satW := float32(182)
	if compact {
		satW = 124
	}
	for i, pl := range plugins {
		idx := i
		isOn := idx == st.pluginIdx
		col := pal.pluginColor(idx)
		bdr := pal.border
		led := pal.base.rgba(0.25)
		if isOn {
			bdr = col.rgba(0.70)
			led = col.rgba(1)
		}
		sx := pluginMarketCoords[idx][0]*w - satW*0.5
		sy := pluginMarketCoords[idx][1]*h - 32
		sat := ui.Column(c.Key(fmt.Sprintf("market-%d", idx))).Absolute().Left(sx).Top(sy).Width(satW).
			Padding(12, 16).Radius(10).Background(pal.glassHi).Border(1.2, bdr).Gap(5).
			Role(ui.RoleButton).Label(pl.name)
		sat.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, pl.name).FontSize(14).TextColor(pal.catFg.rgba(0.96)).NoWrap()
				ui.Spacer(c)
				ui.Box(c).Size(7, 7).Radius(1.5).Background(led).AccessHidden(true)
			})
			ui.Text(c, pl.runtime).Font("monospace").FontSize(11).TextColor(p.textMuted).NoWrap()
		})
		if sat.Clicked() {
			st.pluginIdx = idx
			st.pluginAt = now
			st.rippleAt = now
			st.rippleOrigin = ui.Point{X: 0.41, Y: 0.56}
		}
	}
}

// Page 6: Borderless Full-Bleed X-Ray Provenance Trace + Physical Local-Shield Wall
// + Dual-Layer Live Pixel Memory & CPU Horizon (zero boxed cards!).
func renderWelcomePagePrivacy(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, now time.Time, reduced bool, tr func(string) string, compact bool, topPad float32) {
	t := st.privacyTime(now, reduced)
	renderWelcomeHeading(c, k, "07 · PRIVACY & AUDIT", tr("隐私与透明，清清楚楚"), pal.ok, topPad, compact)

	w, h := st.rootBounds.W, st.rootBounds.H
	if w <= 0 {
		w, h = 780, 540
	}
	yMain := h * 0.37
	yLocal := h * 0.56
	xs := [4]float32{w * 0.10, w * 0.36, w * 0.64, w * 0.90}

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
		lit := t >= an.timeAt
		titleCol := p.textSub
		subCol := p.textMuted
		if lit {
			titleCol = pal.catFg.rgba(0.96)
			subCol = an.col.rgba(0.95)
		}
		left := xs[i] - 4
		if an.alignRight {
			left = xs[i] - 88
		}
		colBox := ui.Column(c.Key(fmt.Sprintf("xray-%d", i))).Absolute().Left(left).Top(yMain + 20).Gap(4).PassThrough()
		if an.alignRight {
			colBox.Width(116).AlignItems(ui.End)
		}
		colBox.Children(func() {
			ui.Text(c, an.title).FontSize(16).TextColor(titleCol).NoWrap()
			ui.Text(c, an.sub).Font("monospace").FontSize(11.5).TextColor(subCol).NoWrap()
		})
	}

	// Lower sensitive track: 1Password -> vertical emerald Local-Shield laser wall (zero boxes!).
	ui.Column(c.Key("xray-1p")).Absolute().Left(xs[0] - 4).Top(yLocal + 16).Gap(4).PassThrough().Children(func() {
		ui.Text(c, "1Password").FontSize(16).TextColor(pal.catFg.rgba(0.95)).NoWrap()
		ui.Text(c, "••••••••").Font("monospace").FontSize(11.5).TextColor(p.textMuted).NoWrap()
	})
	ui.Column(c.Key("xray-shield")).Absolute().Left(xs[1] + 18).Top(yLocal - 20).Gap(4).PassThrough().Children(func() {
		ui.Text(c, tr("仅本机 🔒")).FontSize(16).TextColor(pal.ok.rgba(0.98)).NoWrap()
		ui.Text(c, tr("禁止同步")).Font("monospace").FontSize(11.5).TextColor(pal.ok.rgba(0.75)).NoWrap()
	})

	// Monumental unboxed Memory & CPU readouts floating directly over the live pixel horizon.
	cpuVal := 0.2 + 0.1*math.Sin(t*2.5)
	padX := float32(52)
	numSize := float32(38)
	if compact {
		padX = 20
		numSize = 22
	}
	ui.Row(c.Key("priv-horizon")).Absolute().Left(padX).Right(padX).Bottom(94).AlignItems(ui.End).PassThrough().Children(func() {
		ui.Column(c.Key("m-unicd")).Gap(4).Children(func() {
			ui.Text(c, "18 MB").Font("monospace").FontSize(numSize).TextColor(pal.ok.rgba(0.96)).NoWrap()
			ui.Text(c, "unicd · RAM").Font("monospace").FontSize(11.5).TextColor(p.textMuted).NoWrap()
		})
		ui.Spacer(c)
		ui.Column(c.Key("m-cpu")).AlignItems(ui.Center).Gap(4).Children(func() {
			ui.Text(c, fmt.Sprintf("%.1f%%", cpuVal)).Font("monospace").FontSize(numSize).TextColor(pal.cyan.rgba(0.96)).NoWrap()
			ui.Text(c, "CPU · NATIVE GO").Font("monospace").FontSize(11.5).TextColor(p.textMuted).NoWrap()
		})
		ui.Spacer(c)
		ui.Column(c.Key("m-plug")).AlignItems(ui.End).Gap(4).Children(func() {
			ui.Text(c, "4 MB").Font("monospace").FontSize(numSize).TextColor(pal.catFg.rgba(0.85)).NoWrap()
			ui.Text(c, "PLUGINS · RAM").Font("monospace").FontSize(11.5).TextColor(p.textMuted).NoWrap()
		})
	})
}

func renderWelcomePager(c *ui.Context, pal welcomePixelPalette, st *welcomeTourState, now time.Time) {
	ui.Row(c.Key("px-pager")).Padding(6, 9).Radius(8).Background(pal.glass).Border(1, pal.border).Gap(5).AlignItems(ui.Center).Children(func() {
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
			seg := ui.Box(c.Key(fmt.Sprintf("pseg-%d", idx))).Width(w).Height(7).Radius(1.5).Background(col).
				Role(ui.RoleButton).Label(strconv.Itoa(idx + 1))
			if seg.Clicked() {
				st.goPage(idx, now)
			}
		}
	})
}

// Floating bottom HUD directly over the open 13px pixel field.
func renderWelcomeBottomHUD(c *ui.Context, k desktopkit.Kit, p setupColors, pal welcomePixelPalette, st *welcomeTourState, m Model, a Actions, tr func(string) string, now time.Time) {
	isLast := st.page == welcomePageCount-1
	ui.Row(c.Key("welcome-hud")).Absolute().Left(40).Right(40).Bottom(24).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("hud-left")).Width(116).AlignItems(ui.Center).Children(func() {
			if st.page > 0 {
				actionButton(c, k, "welcome-prev", tr("上一步"), desktopkit.Standard, desktopkit.SizeSmall, "", false, false, func() {
					st.goPage(st.page-1, now)
				})
			}
		})

		ui.Spacer(c)

		renderWelcomePager(c, pal, st, now)

		ui.Spacer(c)

		ui.Row(c.Key("hud-right")).Width(116).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if isLast {
				actionButton(c, k, "begin", tr("开始使用"), desktopkit.Primary, desktopkit.SizeMedium, "", m.PendingStart || m.Entering, m.PendingStart || m.Entering, a.Begin)
			} else {
				actionButton(c, k, "welcome-next", tr("继续"), desktopkit.Primary, desktopkit.SizeMedium, "", false, false, func() {
					st.goPage(st.page+1, now)
				})
			}
		})
	})
	_ = p
}
