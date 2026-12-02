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
	// CompactStrip renders a single-row horizontal workspace strip for ultra-narrow
	// merged drawers (< UltraNarrowWidth).
	CompactStrip bool
}

type activityRailSelectionMatch struct{ rail uint64 }
type activityRailIndicatorMatch struct{ rail uint64 }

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
		strip.Children(func() {
			for _, it := range p.TopItems {
				if k.activityRailStripButton(c.Key(it.ID), strip.ID(), it, dur) {
					clicked = it.ID
				}
			}
			for _, it := range p.BottomItems {
				if k.activityRailStripButton(c.Key(it.ID), strip.ID(), it, dur) {
					clicked = it.ID
				}
			}
		})
		return clicked
	}

	rail := ui.Column(c.Key("activity-rail")).Role(ui.RoleNavigation).Label(label).
		Width(ActivityRailWidth).Shrink(0).MinHeight(0).ZIndex(22).
		AlignItems(ui.Center).Padding(8, 0, 10, 0).Gap(6).
		Background(k.activityRailSurface()).
		InsetShadow(-1, 0, 0, 0, k.Color("separator-border"))
	rail.Children(func() {
		top := ui.Column(c.Key("rail-top")).AlignItems(ui.Center).Gap(6).Shrink(0)
		top.Children(func() {
			for _, it := range p.TopItems {
				if k.activityRailButton(c.Key(it.ID), rail.ID(), it, dur) {
					clicked = it.ID
				}
			}
		})
		ui.Box(c.Key("rail-spacer")).Grow(1).MinHeight(8)
		if len(p.BottomItems) > 0 {
			bot := ui.Column(c.Key("rail-bottom")).AlignItems(ui.Center).Gap(6).Shrink(0)
			bot.Children(func() {
				for _, it := range p.BottomItems {
					if k.activityRailButton(c.Key(it.ID), rail.ID(), it, dur) {
						clicked = it.ID
					}
				}
			})
		}
	})
	return clicked
}

func (k Kit) activityRailSurface() ui.Color {
	if k.Dark {
		return ui.RGB(16, 16, 18)
	}
	return ui.RGB(239, 239, 242)
}

func (k Kit) activityRailButton(c *ui.Context, railID uint64, item ActivityRailItem, dur time.Duration) bool {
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
		Label(accLabel).Tooltip(tip).
		FocusRingColor(k.Color("border-focus-ring")).FocusRingOffset(2)
	btn.AccessSelected(item.Active)

	iconColor := k.Color("foreground-icon-secondary")
	textColor := k.Color("text-secondary")
	if item.Active {
		if k.Dark {
			iconColor = k.Color("accent-400")
			textColor = k.Color("accent-400")
		} else {
			iconColor = k.Color("accent-600")
			textColor = k.Color("accent-600")
		}
	} else if btn.Hovered() {
		btn.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
		textColor = k.Color("text-primary")
	}

	if dur > 0 {
		btn.Transition(ui.ElementTransition{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Colors: true})
	}

	// Tactile press-down micro-scale (respects ReduceMotion).
	pressScale := float32(1)
	if btn.Pressed() && dur > 0 {
		pressScale = 0.93
	}
	pressDur := 90 * time.Millisecond
	if dur == 0 {
		pressDur = 0
	}
	if s := btn.AnimateTo("rail-press-scale", pressScale, ui.Animation{Duration: pressDur, Ease: ui.EaseOut}); s != 1 {
		btn.Scale(s, s)
	}

	btn.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
		if item.Badge == "" && item.Indicator != nil {
			pt.Fill(ui.Rect{X: rc.X + rc.W - 11, Y: rc.Y + 5, W: 6.5, H: 6.5}, k.navStatusColor(*item.Indicator), 3.25)
		}
	})

	btn.Children(func() {
		if item.Active {
			// Sliding selection capsule shared across all buttons in this ActivityRail.
			pill := ui.Box(c.Key("selection")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Radius(10).Background(k.navSelectedFill()).PassThrough().AccessHidden(true)
			if !k.Dark {
				pill.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			}
			if dur > 0 {
				pill.Transition(ui.ElementTransition{
					Duration: dur,
					Ease:     ui.CubicBezier(.22, 1, .36, 1),
					Position: true,
					Size:     true,
					Match:    activityRailSelectionMatch{railID},
				})
			}

			// Sliding left-edge accent indicator bar inset 2 DIP from the window edge.
			ind := ui.Box(c.Key("indicator")).Absolute().Left(-5).Top(12).Width(2.5).Bottom(12).
				Radius(1.25).Background(k.Color("accent-500")).PassThrough().AccessHidden(true)
			if dur > 0 {
				ind.Transition(ui.ElementTransition{
					Duration: dur,
					Ease:     ui.CubicBezier(.22, 1, .36, 1),
					Position: true,
					Size:     true,
					Match:    activityRailIndicatorMatch{railID},
				})
			}
		}

		ui.Column(c.Key("content")).AlignItems(ui.Center).Justify(ui.Center).Gap(2).ZIndex(1).Children(func() {
			ic := k.Icon(c.Key("icon"), item.Icon, 17).TextColor(iconColor).AccessHidden(true)
			lbl := ui.Text(c.Key("lbl"), item.Label).FontSize(10).FontWeight(600).TextColor(textColor).SingleLine().AccessHidden(true)
			if dur > 0 {
				tr := ui.ElementTransition{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Colors: true}
				ic.Transition(tr)
				lbl.Transition(tr)
			}
		})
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

func (k Kit) activityRailStripButton(c *ui.Context, stripID uint64, item ActivityRailItem, dur time.Duration) bool {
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
	textColor := k.Color("text-secondary")
	if item.Active {
		if k.Dark {
			iconColor = k.Color("accent-400")
			textColor = k.Color("accent-400")
		} else {
			iconColor = k.Color("accent-600")
			textColor = k.Color("accent-600")
		}
	} else if btn.Hovered() {
		btn.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
		textColor = k.Color("text-primary")
	}

	if dur > 0 {
		btn.Transition(ui.ElementTransition{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Colors: true})
	}

	pressScale := float32(1)
	if btn.Pressed() && dur > 0 {
		pressScale = 0.94
	}
	pressDur := 90 * time.Millisecond
	if dur == 0 {
		pressDur = 0
	}
	if s := btn.AnimateTo("rail-strip-press", pressScale, ui.Animation{Duration: pressDur, Ease: ui.EaseOut}); s != 1 {
		btn.Scale(s, s)
	}

	btn.DrawOver(func(pt *ui.Painter, rc ui.Rect) {
		if item.Badge == "" && item.Indicator != nil {
			pt.Fill(ui.Rect{X: rc.X + rc.W - 10, Y: rc.Y + 5, W: 6, H: 6}, k.navStatusColor(*item.Indicator), 3)
		}
	})

	btn.Children(func() {
		if item.Active {
			pill := ui.Box(c.Key("selection")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
				Radius(8).Background(k.navSelectedFill()).PassThrough().AccessHidden(true)
			if !k.Dark {
				pill.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			}
			if dur > 0 {
				pill.Transition(ui.ElementTransition{
					Duration: dur,
					Ease:     ui.CubicBezier(.22, 1, .36, 1),
					Position: true,
					Size:     true,
					Match:    activityRailSelectionMatch{stripID},
				})
			}
		}

		ui.Column(c.Key("content")).AlignItems(ui.Center).Justify(ui.Center).Gap(2).ZIndex(1).Children(func() {
			ic := k.Icon(c.Key("icon"), item.Icon, 15).TextColor(iconColor).AccessHidden(true)
			lbl := ui.Text(c.Key("lbl"), item.Label).FontSize(10).FontWeight(600).TextColor(textColor).SingleLine().AccessHidden(true)
			if dur > 0 {
				tr := ui.ElementTransition{Duration: 150 * time.Millisecond, Ease: ui.EaseOut, Colors: true}
				ic.Transition(tr)
				lbl.Transition(tr)
			}
		})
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
