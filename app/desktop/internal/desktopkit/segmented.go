package desktopkit

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
)

type SegmentedItem struct {
	Value, Label string
	Icon         IconName
	IconOnly     bool
}
type SegmentedControlProps struct {
	Items   []SegmentedItem
	Value   *ui.Signal[string]
	Label   string
	Toolbar bool
}

type toolbarSegmentedSurface struct{ Group ui.Element }

func (k Kit) SegmentedControl(p SegmentedControlProps) ui.Element {
	if p.Value == nil {
		p.Value = ui.NewSignal("")
	}
	if p.Toolbar {
		return k.toolbarSegmentedControl(p)
	}
	items := make([]boardui.SegmentedItem, len(p.Items))
	for i, it := range p.Items {
		items[i] = boardui.SegmentedItem{Value: it.Value, Label: it.Label, IconOnly: it.IconOnly}
		if it.Icon != "" {
			items[i].Leading = func(size float32) { k.Icon(it.Icon, size).Key("icon").AccessHidden(true) }
		}
	}
	return k.native().SegmentedControl(boardui.SegmentedProps{Value: p.Value, Items: items, Label: p.Label})
}

// toolbarSegmentedControl draws the compact BoardUI toolbar switcher with a sliding thumb.
const toolbarSegmentDuration = 200 * time.Millisecond

func (k Kit) toolbarSegmentedControl(p SegmentedControlProps) ui.Element {
	ctx := ui.Current()
	trackBg, selectedBg := s.RGB(241, 241, 244), s.RGB(255, 255, 255)
	if k.Dark {
		trackBg, selectedBg = s.RGB(20, 20, 23), s.RGB(44, 44, 50)
	}
	track := ui.Row().Label(p.Label).Role(ui.RoleGroup).FocusGroup(ui.Horizontal).
		Style(s.Height(30), s.Padding(2), s.Gap(1), s.Radius(8), s.Align(s.Center), s.NoShrink(true),
			s.Background(trackBg), s.BorderWidth(1), s.BorderColor(k.Color("separator-border")))
	ease := ui.CubicBezier(.25, .1, .25, 1)
	colorTransition := ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: toolbarSegmentDuration, Ease: ease}, Colors: true})
	labelMotion := s.Dynamic(func() s.Attr {
		if ctx.Preferences().ReduceMotion {
			return ui.Animate(nil)
		}
		return colorTransition
	})

	track.Children(func() {
		selectedIndex := ui.NewMemo(func() int {
			for i, it := range p.Items {
				if it.Value == p.Value.Get() {
					return i
				}
			}
			return -1
		})
		for i, it := range p.Items {
			selected := func() bool { return selectedIndex.Get() == i }
			ink := k.Color("text-primary")
			btn := ui.ButtonBase().Key(it.Value).Role(ui.RoleToggleButton).Label(it.Label).Tooltip(it.Label).
				DimDisabled(false).Checked(selected).FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1).
				Style(s.Align(s.Center), s.Justify(s.Center), s.Radius(6), s.NoShrink(true), s.Height(24),
					s.TextColor(k.Color("foreground-icon-secondary")), s.Hover(s.TextColor(ink)), s.Checked(s.TextColor(ink)),
					labelMotion)
			if it.IconOnly {
				btn.Style(s.Width(26))
			} else {
				btn.Style(s.Padding(0, 8), s.Gap(5))
			}
			btn.OnClick(func() {
				if p.Value.Peek() != it.Value {
					p.Value.Set(it.Value)
					track.SetChanged()
				}
			})
			ui.Effect(func() {
				index := selectedIndex.Get()
				btn.TabStop(index == i || (index < 0 && i == 0))
			})
			btn.Children(func() { k.toolbarSegmentContents(selected, &selectedBg, ease, track, it) })
		}
	})
	return track
}

func (k Kit) toolbarSegmentContents(selected func() bool, selectedBg *s.Color, ease ui.Easing, track ui.Element, it SegmentedItem) {
	ui.Show(selected, func() {
		thumb := ui.Box().Key("selection").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Radius(6), s.Background((*selectedBg)),
			ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: toolbarSegmentDuration, Ease: ease},
				Position: true, Size: true, Match: toolbarSegmentedSurface{track}})).AccessHidden(true)
		if !k.Dark {
			thumb.Style(s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, .06)}))
		}
	})
	ui.Row().Key("content").Style(s.Align(s.Center), s.Justify(s.Center), s.Gap(5), s.ZIndex(1)).Children(func() {
		if it.Icon != "" {
			k.Icon(it.Icon, 14).Key("icon").AccessHidden(true)
		}
		if !it.IconOnly {
			text := boardui.Typography("body-2-regular")
			checked := boardui.Typography("body-2-medium")
			ui.Text(it.Label).Key("label").Style(s.Font(boardui.FontFamily), s.FontSize(text.Size),
				s.FontWeight(func() s.Weight {
					if selected() {
						return s.Weight(checked.Weight)
					}
					return s.Weight(text.Weight)
				}), s.FixedLineHeight(text.LineHeight), s.LetterSpacing(text.LetterSpacing), s.NoWrap(true))
		}
	})
}
