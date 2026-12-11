package desktopkit

import (
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ActivityRailWidth is the docked width of the persistent global workspace rail.
const ActivityRailWidth = 58

// ActivitySidebarWidth is the default contextual sidebar width when paired with ActivityRail.
const ActivitySidebarWidth = 214

// UltraNarrowWidth is the scaled window width below which the docked ActivityRail
// moves into the overlay sidebar drawer so single-pane content keeps full width.
const UltraNarrowWidth = 540

// UltraNarrowDrawerWidth is the width of the merged workspace+sidebar overlay
// drawer when the docked ActivityRail is hidden below UltraNarrowWidth.
const UltraNarrowDrawerWidth = 266

// ActivityRailItem describes one top-level workspace button in ActivityRail.
type ActivityRailItem struct {
	ID           string
	Label        string
	Icon         IconName
	Badge        string
	BadgeTone    StatusTone
	Indicator    *StatusTone
	ShortcutHint string
	Active       bool
}

// ActivityRailProps configures the persistent workspace rail.
type ActivityRailProps struct {
	Label       string
	TopItems    []ActivityRailItem
	BottomItems []ActivityRailItem
	// ReadItems supplies the rail's current items when the app updates them.
	ReadItems func() (top, bottom []ActivityRailItem)
	OnSelect  func(string)

	// BottomSlot renders an optional dynamic widget before the bottom group.
	BottomSlot        func()
	BottomSlotVisible func() bool

	// CompactStrip puts the workspace buttons in a single row.
	CompactStrip bool
}

var activityRailAnimation = ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.CubicBezier(.22, 1, .36, 1)}

// ActivityRail renders the docked workspace rail or compact drawer strip.
func (k Kit) ActivityRail(p ActivityRailProps) {
	label := p.Label
	if label == "" {
		label = "Workspace"
	}
	top := func() []ActivityRailItem {
		if p.ReadItems != nil {
			items, _ := p.ReadItems()
			return items
		}
		return p.TopItems
	}
	bottom := func() []ActivityRailItem {
		if p.ReadItems != nil {
			_, items := p.ReadItems()
			return items
		}
		return p.BottomItems
	}
	activeTop := ui.NewMemo(func() int {
		return slices.IndexFunc(top(), func(item ActivityRailItem) bool { return item.Active })
	})
	buttons := func(items func() []ActivityRailItem, fallback func() bool) {
		ui.ForStore(items, func(item ActivityRailItem) string { return item.ID }, func(item *ui.Store[ActivityRailItem]) {
			k.activityRailButton(item, p.CompactStrip, fallback, p.OnSelect)
		})
	}
	if p.CompactStrip {
		strip := ui.Row().Key("activity-rail-strip").Role(ui.RoleNavigation).Label(label).
			Style(s.Padding(6, 8), s.Gap(4), s.Align(s.Center), s.NoShrink(true), s.Background(k.activityRailSurface()), s.Shadow(s.BoxShadow{Y: -1, Color: k.Color("separator-border"), Inset: true}))
		size := strip.Size()
		strip.Children(func() {
			ui.Show(func() bool { return activeTop.Get() >= 0 && size.Get().Width > 0 }, func() {
				buttonWidth := ui.NewMemo(func() float32 {
					total := len(top()) + len(bottom())
					if total == 0 {
						return 0
					}
					slot := float32(0)
					if p.BottomSlotVisible != nil && p.BottomSlotVisible() {
						slot = 44
					}
					inner := max(0, size.Get().Width-16-slot-float32(total-1)*4)
					return inner / float32(total)
				})
				x := activityRailSlide(func() float32 {
					return 8 + float32(activeTop.Get())*(buttonWidth.Get()+4)
				})
				k.activitySelection(8, s.Left(0), s.Top(6), s.Width(buttonWidth.Get), s.Height(40), s.X(x))
			})
			buttons(top, func() bool { return size.Get().Width <= 0 })
			if p.BottomSlot != nil {
				p.BottomSlot()
			}
			buttons(bottom, func() bool { return true })
		})
		return
	}
	rail := ui.Column().Key("activity-rail").Role(ui.RoleNavigation).Label(label).
		Style(s.Width(ActivityRailWidth), s.NoShrink(true), s.MinHeight(0), s.ZIndex(22), s.Align(s.Center), s.Padding(8, 0, 10, 0), s.Gap(6), s.Background(k.activityRailSurface()))
	rail.Children(func() {
		ui.Show(func() bool { return activeTop.Get() >= 0 }, func() {
			y := activityRailSlide(func() float32 { return 8 + float32(activeTop.Get())*50 })
			k.activitySelection(10, s.Left(float32(ActivityRailWidth-44)/2), s.Top(0), s.Width(44), s.Height(44), s.Y(y))
		})
		ui.Column().Key("rail-top").Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true), s.ZIndex(1)).Children(func() {
			buttons(top, func() bool { return false })
		})
		ui.Box().Key("rail-spacer").Style(s.Grow(1), s.MinHeight(8))
		ui.Column().Key("rail-bottom").Style(s.Align(s.Center), s.Gap(6), s.NoShrink(true), s.ZIndex(1)).Children(func() {
			if p.BottomSlot != nil {
				p.BottomSlot()
			}
			buttons(bottom, func() bool { return true })
		})
	})
}

// Start the slide on the next frame so it opens at the previously painted position.
func activityRailSlide(target func() float32) func() float32 {
	next := ui.Untrack(target)
	slide := ui.NewAnimated(next, activityRailAnimation)
	frame := ui.OnFrame(func(ui.Frame) bool {
		slide.Set(next)
		return false
	})
	frame.Stop()
	ui.Watch(target, func(now, previous float32) {
		if now != previous {
			next = now
			frame.Start()
		}
	})
	return slide.Get
}

func (k Kit) activitySelection(radius float32, geometry ...s.Attr) {
	pill := ui.Box().Key("selection").Style(s.Position(s.Absolute), s.Radius(radius), s.Background(k.navSelectedFill())).PassThrough(true).AccessHidden(true)
	pill.Style(s.Of(geometry...))
	if !k.Dark {
		pill.Style(s.BorderWidth(1), s.BorderColor(k.Color("separator-border")), s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: k.Color("sidebar-selection-shadow")}))
	}
}

func (k Kit) activityRailSurface() s.Color {
	if k.Dark {
		return s.RGB(16, 16, 18)
	}
	return s.RGB(239, 239, 242)
}

func (k Kit) activityRailButton(item *ui.Store[ActivityRailItem], compact bool, fallbackSelection func() bool, selectItem func(string)) {
	initial := item.Peek()
	accLabel := func() string {
		current := item.Get()
		if current.Badge != "" {
			return current.Label + ", " + current.Badge
		}
		return current.Label
	}
	active := item.Select(func(current *ActivityRailItem) bool { return current.Active })
	press := ui.NewSignal(false)
	pressScale := float32(.93)
	radius, iconSize, focusOffset := float32(10), float32(18), float32(2)
	badgeSize, badgeRight, badgePadding, badgeFont := float32(15), float32(2), float32(4), float32(9.5)
	dotSize, dotRight := float32(6.5), float32(4.5)
	buttonSize := s.Of(s.Width(44), s.Height(44))
	if compact {
		pressScale = .94
		radius, iconSize, focusOffset = 8, 16, 1
		badgeSize, badgeRight, badgePadding, badgeFont = 14, 3, 3.5, 9
		dotSize, dotRight = 6, 4
		buttonSize = s.Of(s.Grow(1), s.MinWidth(0), s.Height(40))
	} else {
		buttonSize = s.Of(buttonSize, s.NoShrink(true))
	}
	scale := ui.AnimateTo(func() float32 {
		if press.Get() {
			return pressScale
		}
		return 1
	}, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	accent := k.Color("accent-600")
	if k.Dark {
		accent = k.Color("accent-400")
	}
	btn := ui.ButtonBase().Key(initial.ID).Label(accLabel).AccessSelected(active).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(focusOffset).
		Style(buttonSize, s.Radius(radius), s.Align(s.Center), s.Justify(s.Center), s.Scale(scale.Get), s.Dynamic(func() s.Attr {
			if active.Get() {
				return s.TextColor(accent)
			}
			return s.Of(s.TextColor(k.Color("foreground-icon-secondary")), s.Hover(s.Background(k.navHoverFill()), s.TextColor(k.Color("foreground-icon-primary"))))
		}))
	btn.OnPress(press.Set)
	if compact {
		btn.Tooltip(func() string { return item.Get().Label })
	} else {
		tip := initial.Label
		if initial.ShortcutHint != "" {
			tip += " (" + initial.ShortcutHint + ")"
		}
		k.WithRightTooltip(btn, tip)
	}
	btn.Children(func() {
		ui.Show(func() bool { return active.Get() && fallbackSelection() }, func() {
			k.activitySelection(radius, s.Left(0), s.Top(0), s.Right(0), s.Bottom(0))
		})
		ui.DynamicOn(func() IconName { return item.Get().Icon }, func(icon IconName) {
			k.Icon(icon, iconSize).Style(s.ZIndex(1))
		})
		ui.Show(func() bool { return item.Get().Badge != "" }, func() {
			ui.Row().Key("badge").Style(s.Position(s.Absolute), s.Top(2), s.Right(badgeRight), s.MinWidth(badgeSize), s.Height(badgeSize), s.Padding(0, badgePadding), s.Radius(badgeSize/2), s.ZIndex(2), s.Justify(s.Center), s.Align(s.Center), s.Background(func() s.Color {
				tone := item.Get().BadgeTone
				if tone == StatusNeutral {
					tone = StatusCritical
				}
				return k.navStatusColor(tone)
			})).AccessHidden(true).PassThrough(true).Children(func() {
				ui.Text(func() string { return item.Get().Badge }).Key("bt").
					Style(s.FontSize(badgeFont), s.FontWeight(700), s.FontFeatures("tnum"), s.TextColor(s.RGB(255, 255, 255)), s.SingleLine(true))
			})
		}, func() {
			ui.Show(func() bool { return item.Get().Indicator != nil }, func() {
				ui.Box().Style(s.Position(s.Absolute), s.Top(5), s.Right(dotRight), s.Width(dotSize), s.Height(dotSize), s.Radius(dotSize/2), s.ZIndex(2), s.Background(func() s.Color {
					if tone := item.Get().Indicator; tone != nil {
						return k.navStatusColor(*tone)
					}
					return s.Transparent
				})).AccessHidden(true).PassThrough(true)
			})
		})
	})
	if selectItem != nil {
		btn.OnClick(func() { selectItem(initial.ID) })
	}
}
