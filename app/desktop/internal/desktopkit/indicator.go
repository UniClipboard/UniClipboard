package desktopkit

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type ProgressBarProps struct {
	// Label is the accessible name.
	Label string
	// Value is 0–100 for a determinate bar; nil shows indeterminate activity.
	Value *float64
}

func (k Kit) ProgressBar(p ProgressBarProps) ui.Element {
	v := -1.0
	if p.Value != nil {
		v = min(max(*p.Value, 0), 100) / 100
	}
	var h float32 = 6
	var track, fill s.Color
	{
		track, fill = k.Color("background-tertiary-default"), k.Color("accent-500")
	}

	return ui.ProgressBar(v).Label(p.Label).Style(s.Height(h), s.Radius(h/2), s.Background(track), s.TextColor(fill))
}

type BadgeProps struct {
	Count int
	// Label is the accessible name, e.g. "3 new items"; a bare number means nothing to a
	// screen reader.
	Label string
}

// Badge is a small count capsule.
func (k Kit) Badge(p BadgeProps) ui.Element {
	var h, padX, size float32
	var bg, fg s.Color
	weight := 700
	{
		h, padX, size = 20, 6, 12
		bg, fg = k.Color("accent-500"), k.Color("text-on-accent")
	}

	return ui.Row().Style(s.Height(h), s.MinWidth(h), s.Padding(0, padX, 0, padX), s.Radius(h/2), s.Align(s.Center), s.Justify(s.Center), s.Background(bg)).
		Label(p.Label).Children(func() {
		ui.Text(strconv.Itoa(p.Count)).Style(s.FontSize(size), s.FontWeight(s.Weight(weight)), s.TextColor(fg)).AccessHidden(true)
	})
}

func (k Kit) TagTint(color TagColor) (bg, ink s.Color) {
	if col, ok := parseCustomColor(string(color)); ok {
		return col.Alpha(0x29 / 255.0), col
	}
	if color == "" || color == "gray" {
		return k.Color("background-tertiary-default"), k.Color("text-secondary")
	}
	name := string(color)
	if name == "green" {
		name = "lime"
	}
	switch name {
	case "orange", "blue", "lime", "purple":
		return k.Color("status-" + name + "-background"), k.Color("status-" + name + "-text")
	}
	return k.Color("background-tertiary-default"), k.Color("text-secondary")
}

// SwatchColor preserves user-defined tag colors and maps named tags to BoardUI statuses.
func (k Kit) SwatchColor(color TagColor) s.Color {
	if col, ok := parseCustomColor(string(color)); ok {
		return col
	}
	switch color {
	case "", "gray":
		return k.Color("text-tertiary")
	case "blue":
		return k.Color("accent-500")
	case "green", "lime":
		return k.Color("notification-success-foreground")
	}
	_, ink := k.TagTint(color)
	return ink
}

type ColorDotProps struct {
	Color TagColor
	// Label names the dot for assistive technology; without it the dot is decorative.
	Label string
}

// ColorDot is a colour mark, e.g. a tag's colour beside its name.
func (k Kit) ColorDot(p ColorDotProps) ui.Element {
	var d float32 = 10

	col := k.SwatchColor(p.Color)

	e := ui.Box().Style(s.Width(d), s.Height(d), s.Radius(d/2), s.Background(col))
	if p.Label != "" {
		e.Label(p.Label)
	} else {
		e.AccessHidden(true)
	}
	return e
}

// KindVariant selects the form of a KindBadge.
type KindVariant int

const (
	// KindTile is the square leading visual of a list row.
	KindTile KindVariant = iota
	// KindPill is the capsule naming the kind in a detail header.
	KindPill
)

type KindBadgeProps struct {
	Kind ContentKind
	// Label is the visible text of the mark (TXT, PDF, Code); it is also the accessible name.
	Label   string
	Variant KindVariant
	// Image is the thumbnail an image tile shows.
	Image ui.ImageSource
}

// kindColors returns the background and ink for a content kind.
func (k Kit) kindColors(kind ContentKind) (bg, ink s.Color) {
	switch kind {
	case KindCode:
		{
		}

		return k.Color("accent-950"), k.Color("text-white")
	case KindFolder:
		return k.TagTint("purple")
	case KindFile, KindImage:
		return k.TagTint("orange")
	}
	return k.Color("background-tertiary-default"), k.Color("text-secondary")
}

// kindIcon is the glyph that names a content kind.
func kindIcon(kind ContentKind) IconName {
	switch kind {
	case KindCode:
		return IconCode
	case KindImage:
		return IconImage
	case KindFile:
		return IconFile
	case KindFolder:
		return IconFolder
	}
	return IconText
}

// KindBadge is the type mark of a clipboard entry: a square tile or a capsule label.
func (k Kit) KindBadge(p KindBadgeProps) ui.Element {
	bg, ink := k.kindColors(p.Kind)
	if p.Variant == KindPill {
		var h, padX, size float32
		var r float32
		weight := 700
		{
			h, padX, size, r = 22, 9, 12, 11
		}

		return ui.Row().Style(s.Height(h), s.Padding(0, padX, 0, padX), s.Radius(min(r, h/2)), s.Align(s.Center), s.Justify(s.Center), s.Gap(4), s.Background(bg), s.TextColor(ink)).
			Label(p.Label).Children(func() {
			k.Icon(kindIcon(p.Kind), size+3).AccessHidden(true)
			ui.Text(p.Label).Style(s.FontSize(size), s.FontWeight(s.Weight(weight))).AccessHidden(true)
		})
	}
	var w, h, r float32
	{
		w, h, r = 40, 32, 6
	}

	e := ui.Row().Style(s.Width(w), s.Height(h), s.Radius(r), s.Align(s.Center), s.Justify(s.Center), s.Overflow(s.Clip), s.Background(bg), s.TextColor(ink)).Label(p.Label)
	if p.Kind == KindImage {
		{
			e.Style(s.Background(k.Color("text-white")))
		}

		return e.Children(func() {
			if p.Image != nil {
				imageElement(p.Image).Fit(ui.Cover).Style(s.Width(w), s.Height(h))
				return
			}
			k.Icon(IconImage, 16).AccessHidden(true)
		})
	}
	return e.Children(func() {
		k.Icon(kindIcon(p.Kind), 16).AccessHidden(true)
	})
}

func (k Kit) StatusPillColors(tone StatusTone) (bg, fg, dot s.Color) {
	switch tone {
	case StatusPositive:
		fg = k.Color("state-success-text")
		if k.Dark {
			fg = k.Color("notification-success-foreground")
		}
		return k.Color("notification-success-background"), fg, k.Color("notification-success-foreground")
	case StatusWarning:
		bg = k.Color("status-yellow-background")
		if !k.Dark {
			bg = k.Color("background-primary-default").MixOklab(bg, 0.55)
		}
		return bg, k.Color("status-yellow-text"), k.Color("status-yellow-text")
	case StatusInfo:
		if k.Dark {
			return k.Color("accent-500").Alpha(0.20), k.Color("accent-300"), k.Color("accent-500")
		}
		return k.Color("badge-new-background"), k.Color("badge-new-text"), k.Color("accent-500")
	case StatusCritical:
		return k.Color("notification-error-background"), k.Color("notification-error-foreground"), k.Color("notification-error-foreground")
	default:
		return k.Color("background-tertiary-default"), k.ControlInk(), k.Color("text-tertiary")
	}
}

func (k Kit) InlineBadge(text string, tone StatusTone) ui.Element {
	bg, fg, _ := k.StatusPillColors(tone)

	return ui.Row().Style(s.Height(19), s.Padding(0, 6), s.Radius(5), s.Align(s.Center), s.NoShrink(true), s.Background(bg)).Children(func() {
		k.Text(text, TextProps{Role: RoleCaption, Emphasized: true}).Key("lbl").Style(s.TextColor(fg))
	})
}
