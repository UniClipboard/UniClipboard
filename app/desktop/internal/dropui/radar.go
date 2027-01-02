// Package dropui renders the radar from a read-only snapshot and emits
// user actions. It owns no service, window or timing resources.
package dropui

import (
	"fmt"
	"math"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	model "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/drop"
	eng "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity/fingerprint"
)

const (
	PerPage     = 8
	Width       = 320
	Height      = 518
	stageWidth  = Width - 32
	stageHeight = Height - 130
)

type View struct {
	opened  time.Time
	avatars map[string]fingerprint.CatFeatures
}
type Actions struct {
	Close    func()
	Settings func()
	Page     func(int)
	Drop     func(string, transfer.Drop)
	Retry    func()
}

func Destination() transfer.DropOptions {
	return transfer.DropOptions{
		Formats:    []transfer.Format{transfer.FileList, transfer.PNG, transfer.Text},
		Operations: transfer.Copy,
	}
}

func (v *View) Render(k desktopkit.Kit, tr func(string) string, state model.State, actions Actions) {
	accent := k.Color("accent-500")
	surface := k.PanelColor(desktopkit.RadarPanel)
	if v.opened.IsZero() {
		v.opened = ui.Current().Now()
	}
	k.PanelSurface(desktopkit.RadarPanel).Style(s.Padding(16), s.Align(s.Center)).Children(func() {
		radarHeader(k, tr, state, actions)
		from := state.Page * PerPage
		page := state.Peers[from:min(from+PerPage, len(state.Peers))]
		completed := -1
		if !state.Busy && state.Result.Complete() {
			for i := range page {
				if page[i].ID == state.Result.ID {
					completed = i
					break
				}
			}
		}
		const height = stageHeight
		ui.Box().Style(s.Width(s.Fill), s.Height(height), s.Align(s.Center), s.Justify(s.Center)).DrawOver(func(p *ui.Painter, r ui.Rect) {
			v.illuminate(p, r, len(page), completed, accent)
		}).Children(func() {
			// Fade just the scan layer, leaving the native material visible beneath it.
			ui.Box().Style(s.Position(s.Absolute), s.Width(height), s.Height(height), s.Top(0), s.Left((stageWidth-height)/2)).PassThrough(true).AccessHidden(true).
				Mask(ui.Mask{Image: ui.RadialGradient{Radius: height / 2, Stops: []ui.GradientStop{
					{Color: accent, At: .52}, {Color: accent.Alpha(0), At: .98},
				}}}).Draw(func(p *ui.Painter, r ui.Rect) { v.waves(p, r, accent) })
			origin(accent)
			for n, d := range page {
				v.avatar(k, tr, n, d, state, actions, n == completed, len(page))
			}
			if !state.Busy && actions.Page != nil {
				if from > 0 {
					pageEdge(-1, accent, func() { actions.Page(state.Page - 1) })
				}
				if from+len(page) < len(state.Peers) {
					pageEdge(1, accent, func() { actions.Page(state.Page + 1) })
				}
			}
		})
		ui.Box().Style(s.Grow(1))
		ui.Row().Style(s.Width(s.Fill), s.Height(44), s.Align(s.Center), s.Justify(s.Center), s.Gap(8)).Children(func() {
			k.Text(tr(state.Result.Message), desktopkit.TextProps{Role: desktopkit.RoleCallout, Truncate: true}).Style(s.MinWidth(0), s.TextColor(k.Color("text-primary").MixOklab(surface, .35)))
			if state.Result.Retry != "" || state.Retrying {
				k.Button(tr("重试"), desktopkit.ButtonProps{Size: desktopkit.SizeSmall, Disabled: state.ShowBusy}).OnClick(actions.Retry)
			}
		})
	})
}

func radarHeader(k desktopkit.Kit, tr func(string) string, state model.State, actions Actions) {
	c := ui.Current()
	ui.DynamicOn(func() bool { return c.Preferences().HighContrast }, func(high bool) {
		renderRadarHeader(k, tr, state, actions, high)
	})
}

func renderRadarHeader(k desktopkit.Kit, tr func(string) string, state model.State, actions Actions, highContrast bool) {
	gear, cross, fill := s.Hex("#485c76"), s.Hex("#57667d"), s.Hex("#273e5b")
	if k.Dark {
		gear, cross, fill = s.Hex("#d8e2f0"), s.Hex("#c5d1e3"), s.Hex("#e1ebfc")
	}
	if highContrast {
		gear = k.Color("text-primary")
		cross, fill = gear, gear
	}
	button := func(label string, size float32, rest float32, click func(), icon func()) {
		b := ui.ButtonBase().Label(label).KeepFocus().Style(
			s.Width(size), s.Height(size), s.Radius(size/2), s.Background(fill.Alpha(rest)),
			s.Hover(s.Background(fill.Alpha(rest+.075))), s.Pressed(s.Background(fill.Alpha(rest+.15))),
		).OnClick(click)
		b.Children(icon)
		k.WithTooltip(b, label)
	}
	closeButton := func() {
		button(tr("关闭"), 29, .07, actions.Close, func() {
			ui.Box().Style(s.Width(16), s.Height(16)).Draw(func(p *ui.Painter, r ui.Rect) {
				var x ui.Path
				x.MoveTo(r.X+4, r.Y+4).LineTo(r.X+12, r.Y+12)
				x.MoveTo(r.X+12, r.Y+4).LineTo(r.X+4, r.Y+12)
				p.StrokePath(x.Cap(ui.RoundCap), 1.3, cross)
			})
		})
	}
	ui.Row().Style(s.Width(s.Fill), s.Height(36), s.Gap(8), s.Align(s.Center)).Children(func() {
		if runtime.GOOS == "darwin" {
			closeButton()
		}
		k.Text(tr("闪传"), desktopkit.TextProps{Role: desktopkit.RoleHeadline, Emphasized: true})
		ui.Box().Style(s.Grow(1))
		if len(state.Peers) > PerPage {
			k.Button("‹", desktopkit.ButtonProps{Variant: desktopkit.Subtle, Disabled: state.Page == 0 || state.ShowBusy}).OnClick(func() { actions.Page(state.Page - 1) })
			k.Text(fmt.Sprintf("%d / %d", state.Page+1, (len(state.Peers)+PerPage-1)/PerPage), desktopkit.TextProps{})
			k.Button("›", desktopkit.ButtonProps{Variant: desktopkit.Subtle, Disabled: (state.Page+1)*PerPage >= len(state.Peers) || state.ShowBusy}).OnClick(func() { actions.Page(state.Page + 1) })
		}
		ui.Row().Style(s.Gap(12), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			button(tr("闪传设置"), 28, 0, actions.Settings, func() {
				k.Icon(desktopkit.IconGear, 20).Style(s.TextColor(gear))
			})
			if runtime.GOOS != "darwin" {
				closeButton()
			}
		})
	})
}

// The stage is inset 16 horizontally and starts below the title bar.
// Leave the opening pointer clear even when there is only one peer.
func position(count, index int) ui.Point {
	const cx = stageWidth / 2
	top := ui.Point{X: cx, Y: 44}
	bottom := ui.Point{X: cx, Y: 302}
	left, right := ui.Point{X: 54, Y: 174}, ui.Point{X: stageWidth - 54, Y: 174}
	switch count {
	case 1:
		return bottom
	case 2:
		return [...]ui.Point{left, right}[index]
	case 3:
		return [...]ui.Point{top, {X: right.X, Y: 264}, {X: left.X, Y: 264}}[index]
	case 4:
		return [...]ui.Point{top, right, bottom, left}[index]
	// Stagger the diagonals so the two caption lines have space above the next portrait.
	case 5:
		return [...]ui.Point{{X: cx, Y: 42}, {X: 237, Y: 144}, {X: 207, Y: 289}, {X: 81, Y: 289}, {X: 51, Y: 144}}[index]
	case 6:
		return [...]ui.Point{{X: cx, Y: 40}, {X: 240, Y: 109}, {X: 240, Y: 246}, {X: cx, Y: 314}, {X: 48, Y: 246}, {X: 48, Y: 109}}[index]
	case 7:
		return [...]ui.Point{{X: cx, Y: 34}, {X: 236, Y: 86}, {X: 244, Y: 195}, {X: 208, Y: 306}, {X: 80, Y: 306}, {X: 44, Y: 195}, {X: 52, Y: 86}}[index]
	default:
		return [...]ui.Point{{X: cx, Y: 32}, {X: 236, Y: 78}, {X: 244, Y: 178}, {X: 236, Y: 278}, {X: cx, Y: 322}, {X: 52, Y: 278}, {X: 44, Y: 178}, {X: 52, Y: 78}}[index]
	}
}

func avatarScale(count int) float32 {
	if count >= 7 {
		return .78
	}
	return 1
}

func (v *View) avatar(k desktopkit.Kit, tr func(string) string, index int, d model.Device, state model.State, actions Actions, complete bool, count int) {
	at := position(count, index)
	width := min(float32(148), 2*at.X, 2*(stageWidth-at.X))
	if count == 5 {
		width = min(width, 116)
	} else if count >= 6 {
		width = min(width, 96)
	}
	scale := avatarScale(count)
	accent := k.Color("accent-500")
	bg := k.Color("background-primary-default")
	ink := k.Color("text-primary")
	selected := state.Result.ID == d.ID
	ui.Column().Style(s.Position(s.Absolute), s.Left(at.X-width/2), s.Top(at.Y-38), s.Width(width), s.Align(s.Center), s.Gap(3)).Children(func() {
		v.avatarTarget(k, tr, d, state, actions, complete, scale)
		k.Text(d.Name, desktopkit.TextProps{Emphasized: true, Truncate: true}).Style(s.MaxWidth(width-4), s.TextColor(ink.MixOklab(bg, .1)))
		label := tr(d.Link)
		if selected {
			switch {
			case state.Result.RouteLabel != "":
				label = tr(state.Result.RouteLabel)
			case state.Busy:
				label = tr("正在选择传输路径")
			default:
				label = tr("传输路径未知")
			}
		}
		color := ink.MixOklab(bg, .41)
		if selected && state.Busy && state.Result.Total > 0 {
			label = fmt.Sprintf("%.0f%% · %s", 100*float64(state.Result.Sent)/float64(state.Result.Total), label)
			color = accent.MixOklab(ink, .27)
		}
		k.Text(label, desktopkit.TextProps{Role: desktopkit.RoleCaption, Truncate: true}).
			Style(s.MaxWidth(width-4), s.TextColor(color))
	})
}

func (v *View) avatarTarget(k desktopkit.Kit, tr func(string) string, d model.Device, state model.State, actions Actions, complete bool, scale float32) {
	accent := k.Color("accent-500")
	bg := k.Color("background-primary-default")
	selected := state.Result.ID == d.ID
	features, valid := v.features(d.Fingerprint)
	var active bool
	target := ui.Box().Key(d.ID).Role(ui.RoleImage).Label(d.Name).Description(desktopkit.DeviceCategoryLabel(tr, d.Kind)).Style(
		s.Width(76), s.Height(76), s.Radius(38), s.Align(s.Center), s.Justify(s.Center))
	if scale != 1 {
		target.Style(s.Scale(scale), s.Margin(0, 0, -8))
	}
	if !state.Busy {
		target.OnDataDragOver(func(_ transfer.Offer, on bool) {
			if active != on {
				active = on
				target.Repaint()
			}
		}).OnDataDrop(Destination(), func(drop transfer.Drop) {
			actions.Drop(d.ID, drop)
		})
	}
	paintAvatar := func(layer ui.Element) {
		layer.Draw(func(p *ui.Painter, r ui.Rect) {
			if active && !complete {
				p.Shadow(r, 38, 0, 3, 18, 3, accent.Alpha(.24))
			}
			if valid {
				portrait(p, r, features)
			} else {
				p.Fill(ui.Rect{X: r.X + 6, Y: r.Y + 6, W: 64, H: 64}, accent.MixOklab(bg, .84), 32)
			}
			switch {
			case active && !complete:
				progressRing(p, r, accent, 1)
			case !complete && selected && state.Result.Total > 0:
				progressRing(p, r, accent.Alpha(.15), 1)
				progressRing(p, r, accent, float64(state.Result.Sent)/float64(state.Result.Total))
			}
		})
		layer.Children(func() {
			deviceBadge(k, d.Kind)
			if valid {
				return
			}
			initial := "?"
			for _, ch := range strings.TrimSpace(d.Name) {
				initial = strings.ToUpper(string(ch))
				break
			}
			k.Text(initial, desktopkit.TextProps{Role: desktopkit.RoleTitle, Emphasized: true})
		})
	}
	if complete {
		target.Children(func() { completionMotion(paintAvatar) })
		target.DrawOver(func(p *ui.Painter, r ui.Rect) {
			if active {
				progressRing(p, r, accent, 1)
			}
		})
	} else {
		paintAvatar(target)
	}
}

// Only the artwork moves. The drop target and its label stay in place.
// These tracks belong to the result branch, so dismissal or a new drop
// stops them, and reduced motion goes straight to the last frame.
func completionMotion(paintAvatar func(ui.Element)) {
	const ms = time.Millisecond
	fade := ui.Keyframes([]ui.Keyframe{{Value: 1}, {At: 135 * ms, Value: 0, Ease: ui.EaseInOut}})
	shrink := ui.Keyframes([]ui.Keyframe{{Value: 1}, {At: 135 * ms, Value: .78, Ease: ui.EaseIn}})
	disc := ui.Keyframes([]ui.Keyframe{{Value: 0}, {At: 70 * ms, Value: 0}, {At: 200 * ms, Value: 1.07, Ease: ui.EaseOut}, {At: 285 * ms, Value: 1, Ease: ui.EaseInOut}})
	stroke := ui.Keyframes([]ui.Keyframe{{Value: 0}, {At: 185 * ms, Value: 0}, {At: 350 * ms, Value: 1, Ease: ui.EaseInOut}})
	layer := ui.Box().PassThrough(true).Style(s.Width(76), s.Height(76), s.Align(s.Center), s.Justify(s.Center), ui.LiveOpacity(fade), ui.LivePose(ui.AnimatedPose{Scale: shrink}))
	paintAvatar(layer)
	ui.Box().PassThrough(true).AccessHidden(true).Style(s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(76), s.Height(76)).Draw(func(p *ui.Painter, r ui.Rect) {

		if stroke.Peek() < 1 {
			p.RepaintNext()
		}
		drawComplete(p, r, disc.Peek(), stroke.Peek())
	})
}

func drawComplete(p *ui.Painter, r ui.Rect, scale, progress float32) {
	if scale <= 0 {
		return
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	bg := s.Hex("#11865D")
	if p.Preferences().HighContrast {
		bg = s.RGB(0, 0, 0)
	}
	radius := 32 * scale
	p.Fill(ui.Rect{X: cx - radius, Y: cy - radius, W: 2 * radius, H: 2 * radius}, bg, radius)
	if progress <= 0 {
		return
	}
	var check ui.Path
	check.MoveTo(cx-14, cy).LineTo(cx-4, cy+10).LineTo(cx+15, cy-10)
	p.StrokePath(check.Trim(0, progress).Cap(ui.RoundCap), 5, s.RGB(255, 255, 255))
}

// The badge is part of the target, including its overlap with the rim.
func deviceBadge(k desktopkit.Kit, kind eng.DeviceKind) {
	bg, ink := k.Color("background-primary-default"), k.Color("text-primary")
	ui.Box().Key("device-kind").Style(
		s.Position(s.Absolute), s.Right(1), s.Bottom(2), s.Width(22), s.Height(22), s.Radius(11),
		s.Align(s.Center), s.Justify(s.Center),
	).PassThrough(true).AccessHidden(true).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Shadow(r, 11, 0, 1, 4, 0, s.RGBA(13, 26, 53, .20))
		p.Fill(r, bg, 11)
	}).Children(func() {
		glyph := k.Icon(desktopkit.DeviceCategoryIcon(kind), 14).Style(s.TextColor(ink.MixOklab(bg, .22)))
		if kind == eng.DeviceKindTablet {
			glyph.Style(s.Rotate(90))
		}
	})
}

func progressRing(p *ui.Painter, r ui.Rect, color s.Color, fraction float64) {
	if fraction <= 0 {
		return
	}
	cx, cy := r.X+r.W/2, r.Y+r.H/2
	var arc ui.Path
	arc.Circle(cx, cy, min(r.W, r.H)/2-2)
	if fraction < 1 {
		arc.Trim(0, float32(fraction)).Cap(ui.RoundCap)
	}
	// Circle starts at three o'clock. Start transfer progress at twelve.
	p.Transform(ui.Rotation(-90).Around(cx, cy), func() {
		p.StrokePath(&arc, 3, color)
	})
}

// Both layers use the same frame clock, including across progress updates.
const turn = 9 * time.Second

func sweepAngle(elapsed time.Duration) float64 {
	return 53 + 360*float64(elapsed%turn)/float64(turn)
}

// Draw on the moving stage so cached portraits need no frame callbacks.
func (v *View) illuminate(p *ui.Painter, stage ui.Rect, count, completed int, accent s.Color) {
	if p.Preferences().ReduceMotion {
		return
	}
	angle := sweepAngle(p.Now().Sub(v.opened))
	for n := range count {
		if n == completed {
			continue
		}
		at := position(count, n)
		dx, dy := float64(at.X-stage.W/2), float64(at.Y-stage.H/2)
		bearing := math.Atan2(dx, -dy) * 180 / math.Pi
		delta := math.Remainder(angle-bearing, 360)
		// Start when the beam touches the portrait and peak at
		// its center. At 40 degrees per second the light fades over 1.6s.
		scale := avatarScale(count)
		lead := math.Asin(32*float64(scale)/math.Hypot(dx, dy)) * 180 / math.Pi
		if delta < -lead || delta >= 64 {
			continue
		}
		t := float32(1 - delta/64)
		if delta < 0 {
			t = float32(1 + delta/lead)
		}
		strength := t * t * (3 - 2*t)
		white := s.RGB(255, 255, 255)
		radius := 48 * scale
		glow := ui.Rect{X: stage.X + at.X - radius, Y: stage.Y + at.Y - radius, W: 2 * radius, H: 2 * radius}
		// Keep the device-type badge crisp above the light.
		cx, cy := stage.X+at.X, stage.Y+at.Y
		var mask ui.Path
		mask.Circle(cx, cy, radius).Circle(cx+26*scale, cy+25*scale, 11*scale).FillRule(ui.EvenOdd)
		p.ClipPath(&mask, func() {
			p.FillRadialGradient(glow, ui.RadialGradient{Radius: radius, Stops: []ui.GradientStop{
				{Color: white.Alpha(.09 * strength)},
				{Color: white.Alpha(.16 * strength), At: .61},
				{Color: white.Alpha(.42 * strength), At: .66},
				{Color: accent.Alpha(.25 * strength), At: .69},
				{Color: accent.Alpha(.08 * strength), At: .83},
				{Color: accent.Alpha(0), At: 1},
			}}, 0)
		})
	}
}

// The paint clock belongs to this window. Snapshot updates (including
// transfer progress) must not rewind either animation.
func (v *View) waves(p *ui.Painter, r ui.Rect, accent s.Color) {
	radius := r.H / 2
	cx, cy := r.X+radius, r.Y+radius
	if !p.Preferences().ReduceMotion {
		const pulse = 4400 * time.Millisecond
		elapsed := p.Now().Sub(v.opened)
		angle := sweepAngle(elapsed)
		p.FillConicGradient(r, ui.ConicGradient{Angle: float32(angle), Stops: []ui.GradientStop{
			{Color: accent.Alpha(0)},
			{Color: accent.Alpha(0), At: .75},
			{Color: accent.Alpha(.14), At: .998},
			{Color: accent.Alpha(0), At: 1},
		}}, radius)

		// A narrow angular stop collapses to subpixel dots near the center.
		// Stroke the leading edge at a constant width instead.
		sin, cos := math.Sincos(angle * math.Pi / 180)
		var edge ui.Path
		edge.MoveTo(cx, cy).LineTo(cx+radius*float32(sin), cy-radius*float32(cos))
		p.StrokePath(&edge, 1, accent.Alpha(.2))

		t := float32(elapsed%pulse) / float32(pulse)
		opacity := min(t/.18, (1-t)/.82)
		var ripple ui.Path
		ripple.Circle(cx, cy, radius*(.153+.567*ui.EaseOut(t)))
		p.StrokePath(&ripple, 1, accent.Alpha(.16*opacity))
		p.RepaintNext()
	}

	p.FillRadialGradient(r, ui.RadialGradient{Radius: radius - 1, Stops: []ui.GradientStop{
		{Color: accent.Alpha(.16)},
		{Color: accent.Alpha(.10), At: .254},
		{Color: accent.Alpha(.035), At: .274},
		{Color: accent.Alpha(.072), At: .492},
		{Color: accent.Alpha(.02), At: .522},
		{Color: accent.Alpha(.10), At: .744},
		{Color: accent.Alpha(.016), At: .78},
		{Color: accent.Alpha(0), At: .98},
	}}, 0)
}

func origin(blue s.Color) {
	ui.Box().Key("origin").AccessHidden(true).Style(s.Width(48), s.Height(48)).Draw(func(p *ui.Painter, r ui.Rect) {
		p.Transform(ui.Translation(r.X, r.Y), func() {
			var fold, wing, body ui.Path
			fold.MoveTo(15, 26).LineTo(46, 4).LineTo(18, 40).Close()
			p.FillPath(&fold, s.Hex("#1C55B8"))
			wing.MoveTo(3, 20).LineTo(44, 3).QuadTo(48, 1, 45, 5).LineTo(15, 27).LineTo(3, 23).QuadTo(-1, 22, 3, 20).Close()
			p.FillPathGradient(&wing, ui.LinearGradient{From: s.Hex("#7ED9FF"), To: blue, Angle: 145})
			body.MoveTo(18, 30).LineTo(45, 3).QuadTo(47, 1, 46, 5).LineTo(35, 43).QuadTo(34, 46, 32, 44).Close()
			p.FillPathGradient(&body, ui.LinearGradient{From: s.Hex("#61C9FF"), To: s.Hex("#2363ED"), Angle: 195})
		})
	})
}
