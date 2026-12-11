package boardui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type SegmentedItem struct {
	Value, Label, Icon string
	IconOnly, Disabled bool
	Leading            func(size float32)
}

// SegmentedProps is the fixed source single-select group. Variant is solid or plain.
type SegmentedProps struct {
	Value          *ui.Signal[string]
	Items          []SegmentedItem
	Label, Variant string
	Disabled       bool
}

// SegmentedControl delegates keyboard focus movement to FocusGroup and commits
// a selection on native ButtonBase activation.
func (k Kit) SegmentedControl(p SegmentedProps) ui.Element {
	if p.Value == nil {
		panic("boardui: SegmentedControl requires Value")
	}
	if p.Variant != "" && p.Variant != "solid" && p.Variant != "plain" {
		panic("boardui: unsupported Segmented variant")
	}
	plain := p.Variant == "plain"
	track := ui.Row().Label(p.Label).Role(ui.RoleGroup).FocusGroup(ui.Horizontal).
		Style(s.Align(s.Start), s.Gap(2), s.Radius(10))
	if !plain {
		track.Style(s.Padding(4), s.Background(k.Color("segmented-control-background")))
	}
	firstEnabled := -1
	for i, item := range p.Items {
		if !item.Disabled {
			firstEnabled = i
			break
		}
	}
	track.Children(func() {
		for i, item := range p.Items {
			selected := func() bool { return p.Value.Get() == item.Value }
			disabled := p.Disabled || item.Disabled
			e := ui.ButtonBase().Key(item.Value).Role(ui.RoleToggleButton).Label(item.Label).
				Disabled(disabled).DimDisabled(false).Checked(selected).
				Style(s.Align(s.Center), s.Justify(s.Center), s.Padding(4, 10), s.Radius(6), s.MinWidth(0),
					s.TextColor(k.Color("text-secondary")),
					s.Hover(s.TextColor(k.Color("text-primary"))), s.Checked(s.TextColor(k.Color("text-primary"))),
					ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(.25, .1, .25, 1)}, Colors: true})).
				FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(0)
			e.OnClick(func() {
				if p.Value.Peek() != item.Value {
					p.Value.Set(item.Value)
					track.SetChanged()
				}
			})
			ui.Effect(func() {
				stop := selected()
				if !stop && i == firstEnabled {
					active := p.Value.Get()
					stop = true
					for _, candidate := range p.Items {
						stop = stop && candidate.Value != active
					}
				}
				e.TabStop(stop)
			})
			if disabled {
				e.Style(s.Opacity(.5))
			}
			e.Children(func() { k.segmentedItemContents(plain, selected, track, item) })
		}
	})
	return track
}

func (k Kit) segmentedItemContents(plain bool, selected func() bool, track ui.Element, item SegmentedItem) {
	if !plain {
		ui.Show(selected, func() {
			ui.Box().Key("selection").Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
				s.Radius(6), s.Background(k.Color("segmented-control-selected-background")), k.shadowStyle("2xs"),
				ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: ui.CubicBezier(.25, .1, .25, 1)},
					Position: true, Size: true, Match: segmentedSurface{track}})).AccessHidden(true)
		})
	}
	ui.Row().Key("content").Style(s.Align(s.Center), s.ZIndex(1)).Children(func() {
		if item.Leading != nil {
			item.Leading(16)
		} else if item.Icon != "" {
			ui.Icon(IconSVG(item.Icon)).Key("icon").Style(controlSize(16, 16)).AccessHidden(true)
		}
		if !item.IconOnly {
			ui.Text(item.Label).Key("label").Style(s.NoWrap(true), s.Ellipsis("…"), s.Dynamic(func() s.Attr {
				if selected() {
					return typeStyle("body-medium")
				}
				return typeStyle("body-regular")
			}))
		}
	})
}

type segmentedSurface struct{ Group ui.Element }
