package desktopkit

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// PreviewKind selects the frame around an item's content in a detail pane.
type PreviewKind int

const (
	PreviewPlain PreviewKind = iota
	PreviewCode              // dark card
	PreviewImage             // checkerboard behind transparent pixels
	PreviewFile              // grows with its content; the others have a bounded height and scroll
)

type PreviewFrameProps struct {
	Kind PreviewKind
	// Caption is a caption bar above the content, e.g. "3 lines · 74 characters";
	// CaptionTrailing is its display-only trailing text, e.g. a shortcut.
	Caption, CaptionTrailing string
	TopEnd, BottomStart      func()
}

// PreviewFrame frames the content built by body.
func (k Kit) PreviewFrame(p PreviewFrameProps, body func()) ui.Element {
	c := ui.Current()
	t := k.layTok()
	windowSize := c.Size()
	minimumHeight := float32(160)
	if p.Kind == PreviewImage {
		minimumHeight = 260
	}
	e := ui.Column().Style(style.Radius(k.layRadius()), style.Overflow(style.Clip), style.NoShrink(true), style.Background(t.Card))
	fg, fg2 := t.Fg, t.Fg2
	switch p.Kind {
	case PreviewCode:
		e.Style(style.Background(t.Code))
		fg, fg2 = k.Color("text-white").Alpha(.88), k.Color("text-white").Alpha(.55)
	case PreviewImage:
		e.Style(style.Background(t.View))
		shade := t.Shade
		e.Draw(func(pt *ui.Painter, r ui.Rect) { drawPreviewCheckerboard(shade, pt, r) })
	}
	if p.Kind != PreviewCode {
		e.Style(style.BorderWidth(1), style.BorderColor(t.CardStroke))
	}
	if p.Kind != PreviewFile {
		e.Style(style.Height(func() float32 {
			return min(448, max(minimumHeight, windowSize.Get().Height*.4))
		}), style.MinHeight(minimumHeight))
	}
	e.Style(style.TextColor(fg))
	return e.Children(func() {
		if p.Caption != "" {
			ui.Row().Key("caption").Style(style.Padding(6, 12), style.Gap(8), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				k.Text(p.Caption, TextProps{Role: RoleCaption}).Style(style.TextColor(fg2))
				ui.Spacer()
				if p.CaptionTrailing != "" {
					k.Text(p.CaptionTrailing, TextProps{Role: RoleCaption}).Style(style.TextColor(fg2))
				}
			})
		}
		inner := func() {
			if body != nil {
				body()
			}
		}
		switch p.Kind {
		case PreviewFile:
			ui.Column().Key("body").Children(inner)
		case PreviewImage:
			ui.Box().Key("body").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(inner)
		default:
			k.Scroll().Style(style.Grow(1), style.MinHeight(0)).Children(inner)
		}
		if p.TopEnd != nil {
			ui.Row().Key("top-end").Style(style.Position(style.Absolute), style.Top(10), style.Right(10), style.Gap(6), style.ZIndex(2)).Children(p.TopEnd)
		}
		if p.BottomStart != nil {
			ui.Row().Key("bottom-start").Style(style.Position(style.Absolute), style.Left(10), style.Bottom(10), style.Gap(6), style.ZIndex(2)).Children(p.BottomStart)
		}
	})
}

func drawPreviewCheckerboard(shade style.Color, pt *ui.Painter, r ui.Rect) {
	const s = 8 // 16 px checks, two per axis
	for y, row := r.Y, 0; y < r.Y+r.H; y, row = y+s, row+1 {
		for x, col := r.X, 0; x < r.X+r.W; x, col = x+s, col+1 {
			if (row+col)%2 == 0 {
				w, hh := float32(s), float32(s)
				if x+w > r.X+r.W {
					w = r.X + r.W - x
				}
				if y+hh > r.Y+r.H {
					hh = r.Y + r.H - y
				}
				pt.Fill(ui.Rect{X: x, Y: y, W: w, H: hh}, shade, 0)
			}
		}
	}
}
