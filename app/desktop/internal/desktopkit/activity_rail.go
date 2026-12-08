package desktopkit

import (
	"time"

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
	// BottomSlot renders an optional dynamic widget directly above BottomItems
	// (or directly before BottomItems in CompactStrip mode), such as the
	// sidebar transfer progress trigger.
	BottomSlot func()
	// BottomSlotVisible reports whether BottomSlot currently occupies a rail
	// button slot so layout calculations account for it.
	BottomSlotVisible bool
	// CompactStrip renders a single-row horizontal workspace strip for ultra-narrow
	// merged drawers (< UltraNarrowWidth).
	CompactStrip bool
}

var activityRailEase = ui.CubicBezier(.22, 1, .36, 1)

// ActivityRail renders the persistent global workspace rail (vertical docked rail
// or horizontal compact strip inside an ultra-narrow drawer) and returns the ID
// of the item clicked on this frame, or "".
func (k Kit) ActivityRail(c *ui.Context, p ActivityRailProps) string {
	clicked := ""
	label := p.Label
	if label == "" {
		label = "Workspace"
	}
	dur := 220 * time.Millisecond
	if c.Preferences().ReduceMotion {
		dur = 0
	}
	if p.CompactStrip {
		strip := ui.Row(c.Key("activity-rail-strip")).Role(ui.RoleNavigation).Label(label).
			Padding(6, 8).Gap(4).AlignItems(ui.Center).Shrink(0).
			Background(k.activityRailSurface()).
			InsetShadow(0, -1, 0, 0, k.Color("separator-border"))
		total := len(p.TopItems) + len(p.BottomItems)
		activeIdx := -1
		for i, it := range p.TopItems {
			if it.Active {
				activeIdx = i
				break
			}
		}
		if activeIdx < 0 {
			for i, it := range p.BottomItems {
				if it.Active {
					activeIdx = len(p.TopItems) + i
					break
				}
			}
		}
		stripW := strip.LayoutBounds().W
		extraSlotW := float32(0)
		if p.BottomSlot != nil && p.BottomSlotVisible {
			extraSlotW = 40 + 4
		}
		strip.Children(func() {
			if activeIdx >= 0 && stripW > 0 && total > 0 {
				innerW := max(0, stripW-16-extraSlotW-float32(max(0, total-1))*4)
				btnW := innerW / float32(total)
				targetX := 8 + float32(activeIdx)*(btnW+4)
				if activeIdx >= len(p.TopItems) {
					targetX += extraSlotW
				}
				pill := ui.Box(c.Key("selection")).Absolute().Left(0).Top(6).Width(btnW).Height(40).
					Radius(8).Background(k.navSelectedFill()).PassThrough().AccessHidden(true)
				if !k.Dark {
					pill.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
				}
				if dur > 0 {
					pill.AnimatePose(ui.Pose{X: targetX}, ui.Animation{Duration: dur, Ease: activityRailEase})
				} else {
					pill.Translate(targetX, 0)
				}
			}
			for _, it := range p.TopItems {
				if k.activityRailStripButton(c.Key(it.ID), it, dur, stripW <= 0) {
					clicked = it.ID
				}
			}
			if p.BottomSlot != nil {
				p.BottomSlot()
			}
			for _, it := range p.BottomItems {
				if k.activityRailStripButton(c.Key(it.ID), it, dur, stripW <= 0) {
					clicked = it.ID
				}
			}
		})
		return clicked
	}

	rail := ui.Column(c.Key("activity-rail")).Role(ui.RoleNavigation).Label(label).
		Width(ActivityRailWidth).Shrink(0).MinHeight(0).ZIndex(22).
		AlignItems(ui.Center).Padding(8, 0, 10, 0).Gap(6).
		Background(k.activityRailSurface())
	railH := rail.LayoutBounds().H
	activeY, hasActiveY := activityRailActiveY(p.TopItems, p.BottomItems, p.BottomSlot != nil && p.BottomSlotVisible, railH)
	rail.Children(func() {
		if hasActiveY {
			// Single persistent selection capsule animated via paint-only AnimatePose
			// so workspace switches do not rebuild the full view.
			pillX := float32(ActivityRailWidth-44) / 2
			pill := ui.Box(c.Key("selection")).Absolute().Left(pillX).Top(0).Size(44, 44).
				Radius(10).Background(k.navSelectedFill()).PassThrough().AccessHidden(true)
			if !k.Dark {
				pill.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			}
			if dur > 0 {
				anim := ui.Animation{Duration: dur, Ease: activityRailEase}
				pill.AnimatePose(ui.Pose{Y: activeY}, anim)
			} else {
				pill.Translate(0, activeY)
			}
		}
		top := ui.Column(c.Key("rail-top")).AlignItems(ui.Center).Gap(6).Shrink(0).ZIndex(1)
		top.Children(func() {
			for _, it := range p.TopItems {
				if k.activityRailButton(c.Key(it.ID), it, dur, !hasActiveY) {
					clicked = it.ID
				}
			}
		})
		ui.Box(c.Key("rail-spacer")).Grow(1).MinHeight(8)
		if p.BottomSlot != nil || len(p.BottomItems) > 0 {
			bot := ui.Column(c.Key("rail-bottom")).AlignItems(ui.Center).Gap(6).Shrink(0).ZIndex(1)
			bot.Children(func() {
				if p.BottomSlot != nil {
					p.BottomSlot()
				}
				for _, it := range p.BottomItems {
					if k.activityRailButton(c.Key(it.ID), it, dur, !hasActiveY) {
						clicked = it.ID
					}
				}
			})
		}
	})
	return clicked
}

func activityRailActiveY(topItems, bottomItems []ActivityRailItem, hasBottomSlot bool, railH float32) (float32, bool) {
	const (
		padTop = float32(8)
		padBot = float32(10)
		btnH   = float32(44)
		gap    = float32(6)
	)
	for i, it := range topItems {
		if it.Active {
			return padTop + float32(i)*(btnH+gap), true
		}
	}
	for i, it := range bottomItems {
		if it.Active {
			if railH <= 0 {
				return 0, false
			}
			extra := float32(0)
			if hasBottomSlot {
				extra = btnH + gap
			}
			botH := extra + float32(len(bottomItems))*btnH + float32(max(0, len(bottomItems)-1))*gap
			topH := float32(len(topItems))*btnH + float32(max(0, len(topItems)-1))*gap
			minBotTop := padTop + topH + gap + 8 + gap
			botTop := max(minBotTop, railH-padBot-botH)
			return botTop + extra + float32(i)*(btnH+gap), true
		}
	}
	return 0, false
}

func (k Kit) activityRailSurface() ui.Color {
	if k.Dark {
		return ui.RGB(16, 16, 18)
	}
	return ui.RGB(239, 239, 242)
}

func (k Kit) activityRailButton(c *ui.Context, item ActivityRailItem, dur time.Duration, fallbackSelection bool) bool {
	accLabel := item.Label
	if item.Badge != "" {
		accLabel = item.Label + ", " + item.Badge
	}
	tip := item.Label
	if item.ShortcutHint != "" {
		tip += " (" + item.ShortcutHint + ")"
	}
	btn := ui.ButtonBase(c).Size(44, 44).Radius(10).Shrink(0).
		AlignItems(ui.Center).Justify(ui.Center).
		Label(accLabel).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	btn.AccessSelected(item.Active)
	k.WithRightTooltip(c.Key("tip"), btn, tip)

	iconColor := k.Color("foreground-icon-secondary")
	if item.Active {
		if k.Dark {
			iconColor = k.Color("accent-400")
		} else {
			iconColor = k.Color("accent-600")
		}
	} else if btn.Hovered() {
		btn.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
	}

	// Tactile press-down micro-scale via paint-only AnimatePose (0 view rebuilds).
	if dur > 0 {
		pressScale := float32(1)
		if btn.Pressed() {
			pressScale = 0.93
		}
		btn.AnimatePose(ui.Pose{Scale: pressScale}, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	}

	btn.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
		if item.Badge == "" && item.Indicator != nil {
			pt.Fill(ui.Rect{X: rc.X + rc.W - 11, Y: rc.Y + 5, W: 6.5, H: 6.5}, k.navStatusColor(*item.Indicator), 3.25)
		}
	})

	btn.Children(func() {
		if item.Active && fallbackSelection {
			pill := ui.Box(c.Key("selection")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Radius(10).Background(k.navSelectedFill()).PassThrough().AccessHidden(true)
			if !k.Dark {
				pill.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			}
		}

		k.Icon(c.Key("icon"), item.Icon, 18).TextColor(iconColor).ZIndex(1).AccessHidden(true)
		if item.Badge != "" {
			tone := item.BadgeTone
			if tone == StatusNeutral {
				tone = StatusCritical
			}
			ui.Row(c.Key("badge")).Absolute().Top(2).Right(2).MinWidth(15).Height(15).Padding(0, 4).Radius(7.5).ZIndex(2).
				Justify(ui.Center).AlignItems(ui.Center).Background(k.navStatusColor(tone)).AccessHidden(true).Children(func() {
				ui.Text(c.Key("bt"), item.Badge).FontSize(9.5).FontWeight(700).FontFeatures("tnum").
					TextColor(ui.RGB(255, 255, 255)).SingleLine()
			})
		}
	})
	return btn.Clicked()
}

func (k Kit) activityRailStripButton(c *ui.Context, item ActivityRailItem, dur time.Duration, fallbackSelection bool) bool {
	accLabel := item.Label
	if item.Badge != "" {
		accLabel = item.Label + ", " + item.Badge
	}
	btn := ui.ButtonBase(c).Grow(1).MinWidth(0).Height(40).Radius(8).
		AlignItems(ui.Center).Justify(ui.Center).
		Label(accLabel).Tooltip(item.Label).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(1)
	btn.AccessSelected(item.Active)

	iconColor := k.Color("foreground-icon-secondary")
	if item.Active {
		if k.Dark {
			iconColor = k.Color("accent-400")
		} else {
			iconColor = k.Color("accent-600")
		}
	} else if btn.Hovered() {
		btn.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
	}

	if dur > 0 {
		pressScale := float32(1)
		if btn.Pressed() {
			pressScale = 0.94
		}
		btn.AnimatePose(ui.Pose{Scale: pressScale}, ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut})
	}

	btn.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
		if item.Badge == "" && item.Indicator != nil {
			pt.Fill(ui.Rect{X: rc.X + rc.W - 10, Y: rc.Y + 5, W: 6, H: 6}, k.navStatusColor(*item.Indicator), 3)
		}
	})

	btn.Children(func() {
		if item.Active && fallbackSelection {
			pill := ui.Box(c.Key("selection")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Radius(8).Background(k.navSelectedFill()).PassThrough().AccessHidden(true)
			if !k.Dark {
				pill.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			}
		}

		k.Icon(c.Key("icon"), item.Icon, 16).TextColor(iconColor).ZIndex(1).AccessHidden(true)
		if item.Badge != "" {
			tone := item.BadgeTone
			if tone == StatusNeutral {
				tone = StatusCritical
			}
			ui.Row(c.Key("badge")).Absolute().Top(2).Right(3).MinWidth(14).Height(14).Padding(0, 3.5).Radius(7).ZIndex(2).
				Justify(ui.Center).AlignItems(ui.Center).Background(k.navStatusColor(tone)).AccessHidden(true).Children(func() {
				ui.Text(c.Key("bt"), item.Badge).FontSize(9).FontWeight(700).FontFeatures("tnum").
					TextColor(ui.RGB(255, 255, 255)).SingleLine()
			})
		}
	})
	return btn.Clicked()
}
