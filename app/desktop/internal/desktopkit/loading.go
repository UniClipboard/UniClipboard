package desktopkit

import (
	"math"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var singleLineTextReplacer = strings.NewReplacer("\n", " ", "\r", " ")

// SingleLineText flattens line breaks into spaces for single-line UI text,
// matching Quick Panel's single-line title normalization while trimming
// leading/trailing whitespace when non-empty content exists.
func SingleLineText(text string) string {
	flat := singleLineTextReplacer.Replace(text)
	if trimmed := strings.TrimSpace(flat); trimmed != "" {
		return trimmed
	}
	return flat
}

// HighlightTextProps configures Kit.HighlightedText.
type HighlightTextProps struct {
	FontSize   float32
	FontWeight int
	TextColor  s.Color
	Monospace  bool
	SingleLine bool
	MaxLines   int
	// OnDark selects higher-contrast highlight styling for dark surfaces such as code blocks.
	OnDark bool
}

// SearchHighlightColors returns the inline background and foreground colors used
// to mark matched search terms on normal or dark (code) surfaces.
func (k Kit) SearchHighlightColors(onDark bool) (bg, fg s.Color) {
	if onDark {
		return k.Color("accent-500").Alpha(.32), s.RGB(191, 219, 254)
	}
	if k.Dark {
		return k.Color("accent-500").Alpha(.24), k.Color("accent-500")
	}
	return k.Color("accent-500").Alpha(.18), k.Color("accent-600")
}

// HighlightedText draws text with matched search terms highlighted as rounded inline
// spans via ui.RichText so single-line truncation and multi-line wrapping stay intact.
func (k Kit) HighlightedText(text string, terms []string, p HighlightTextProps) ui.Element {
	if p.SingleLine {
		text = SingleLineText(text)
	}
	col := p.TextColor
	if col == (s.Color{}) {
		col = k.Color("text-primary")
	}
	runs, hit := highlightRuns(text, terms)
	var e ui.Element
	if len(runs) == 1 && !hit[0] {
		e = ui.Text(text).Style(s.TextColor(col))
	} else {
		bg, fg := k.SearchHighlightColors(p.OnDark)
		spans := make([]ui.Span, len(runs))
		for i, r := range runs {
			sp := ui.Span{Text: r, Style: s.TextColor(col)}
			if hit[i] {
				sp.Style = s.Of(s.Background(bg), s.TextColor(fg), s.Radius(3), s.Padding(0, 1.5))
			}
			spans[i] = sp
		}
		e = ui.Spans(spans).Style(s.TextColor(col))
	}
	if p.FontSize > 0 {
		e.Style(s.FontSize(p.FontSize))
	}
	if p.FontWeight > 0 {
		e.Style(s.FontWeight(p.FontWeight))
	}
	if p.Monospace {
		e.Style(s.Font("monospace"))
	}
	if p.SingleLine {
		e.Style(s.SingleLine(true))
	} else if p.MaxLines > 0 {
		e.Style(s.MaxLines(p.MaxLines))
	}
	return e
}

// TopHairlineProgress draws a 2-DIP indeterminate accent progress hairline pinned to
// the bottom edge of its parent container (e.g. a toolbar or Quick Panel search row).
// Motion runs inside Painter.Draw so the view tree does not rebuild each frame.
func (k Kit) TopHairlineProgress(active bool) {
	if !active {
		return
	}
	bar := ui.Box().Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(0),
		s.Height(2), s.Overflow(s.Clip), s.ZIndex(10), s.Enter(s.Opacity(0)), s.Exit(s.Opacity(0)),
		ui.Animate(&ui.Transition{Opacity: true, Animation: ui.Animation{
			Duration: 160 * time.Millisecond, Ease: ui.EaseOut, NonMotion: true,
		}})).AccessHidden(true)
	accent := k.Color("accent-500")
	ease := easeStandard
	bar.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		if p.Preferences().ReduceMotion {
			p.Fill(r, accent.Alpha(.55), 1)
			return
		}
		const period = 1050 * time.Millisecond
		phase := float32(p.Now().UnixNano()%period.Nanoseconds()) / float32(period.Nanoseconds())
		eased := ease(phase)
		segW := r.W * 0.42
		x := r.X - segW + (r.W+segW)*eased
		seg := ui.Rect{X: x, Y: r.Y, W: segW, H: r.H}
		p.Clip(r, 0, func() {
			p.FillGradient(seg, ui.LinearGradient{
				Angle: 90,
				Stops: []ui.GradientStop{
					{Color: accent.Alpha(0), At: 0},
					{Color: accent.Alpha(.92), At: 0.45},
					{Color: accent.Alpha(.92), At: 0.65},
					{Color: accent.Alpha(0), At: 1},
				},
			}, r.H/2)
		})
		p.AnimationFrame()
	})
}

// ShimmerBox draws a calm BoardUI skeleton block with a low-contrast shimmer sweep.
// When ReduceMotion is enabled it renders a static tinted box with no animation loop.
func (k Kit) ShimmerBox(radius float32) ui.Element {
	return k.ShimmerBoxPhase(radius, 0)
}

// ShimmerBoxPhase draws a BoardUI skeleton block whose shimmer sweep is offset
// by phaseOffset (0..1 of one cycle), allowing stacked cards or rows to cascade
// smoothly without rebuilding the view tree each frame.
func (k Kit) ShimmerBoxPhase(radius, phaseOffset float32) ui.Element {
	base := k.Color("background-tertiary-default")
	hi := k.Color("background-primary-default").Alpha(.72)
	if k.Dark {
		base = s.RGBA(255, 255, 255, .055)
		hi = s.RGBA(255, 255, 255, .115)
	}
	box := ui.Box().Style(s.Radius(radius), s.Overflow(s.Clip)).AccessHidden(true)
	box.Draw(func(p *ui.Painter, r ui.Rect) {
		if r.W <= 0 || r.H <= 0 {
			return
		}
		p.Fill(r, base, radius)
		if p.Preferences().ReduceMotion {
			return
		}
		const period = 1350 * time.Millisecond
		raw := float64(p.Now().UnixNano()%period.Nanoseconds())/float64(period.Nanoseconds()) - float64(phaseOffset)
		phase := float32(raw - math.Floor(raw))
		bandW := r.W * 0.65
		x := r.X - bandW + (r.W+bandW)*phase
		band := ui.Rect{X: x, Y: r.Y, W: bandW, H: r.H}
		p.Clip(r, radius, func() {
			p.FillGradient(band, ui.LinearGradient{
				Angle: 90,
				Stops: []ui.GradientStop{
					{Color: hi.Alpha(0), At: 0},
					{Color: hi, At: 0.5},
					{Color: hi.Alpha(0), At: 1},
				},
			}, 0)
		})
		p.AnimationFrame()
	})
	return box
}
