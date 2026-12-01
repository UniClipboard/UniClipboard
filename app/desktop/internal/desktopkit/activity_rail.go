package desktopkit

import "github.com/egoist/mygo/ui"

// ActivityRailWidth is the fixed width of the vertical workspace rail inside a
// dual-column sidebar.
const ActivityRailWidth float32 = 52

type ActivityRailItem struct {
	ID           string
	Label        string
	Tooltip      string
	Icon         IconName
	Badge        string
	BadgeTone    StatusTone
	Indicator    *StatusTone
	ShortcutHint string
}

type ActivityRailProps struct {
	Label       string
	Items       []ActivityRailItem
	FooterItems []ActivityRailItem
}

// ActivityRail renders a narrow vertical workspace switcher rail designed to sit
// beside a contextual SidebarNav inside SplitView.
func (k Kit) ActivityRail(c *ui.Context, st *NavState, p ActivityRailProps) ui.Element {
	st.changed, st.cmd, st.cmdSec = false, NavNoCommand, ""
	label := p.Label
	if label == "" {
		label = "Workspace"
	}
	rail := ui.Column(c).
		Width(ActivityRailWidth).
		MinWidth(ActivityRailWidth).
		Shrink(0).
		AlignSelf(ui.Stretch).
		MinHeight(0).
		AlignItems(ui.Center).
		Padding(4, 0, 10, 0).
		Gap(4).
		Role(ui.RoleNavigation).
		Label(label)

	rail.Children(func() {
		for _, it := range p.Items {
			k.activityRailButton(c, st, it)
		}
		if len(p.FooterItems) > 0 {
			ui.Spacer(c)
			for _, it := range p.FooterItems {
				k.activityRailButton(c, st, it)
			}
		}
	})
	return rail
}

func (k Kit) activityRailButton(c *ui.Context, st *NavState, item ActivityRailItem) {
	selected := st.Value == item.ID
	accLabel := item.Label
	if item.Badge != "" {
		accLabel = item.Label + ", " + item.Badge
	}
	tip := item.Tooltip
	if tip == "" {
		tip = item.Label
	}
	if item.ShortcutHint != "" {
		tip += " (" + item.ShortcutHint + ")"
	}
	btn := ui.ButtonBase(c.Key(item.ID)).
		Width(42).
		Height(44).
		Shrink(0).
		Radius(10).
		AlignItems(ui.Center).
		Justify(ui.Center).
		Label(accLabel).
		Tooltip(tip).
		FocusRingColor(k.Color("border-focus-ring")).
		FocusRingOffset(-2)
	btn.AccessSelected(selected)

	iconColor := k.Color("foreground-icon-secondary")
	labelColor := k.Color("text-secondary")
	labelWeight := 500
	switch {
	case selected:
		btn.Background(k.navSelectedFill())
		if k.Dark {
			btn.Border(1, k.Color("text-primary").Alpha(.10))
			iconColor = k.Color("accent-400")
			labelColor = k.Color("accent-400")
		} else {
			btn.Border(1, k.Color("separator-border")).Shadow(0, 1, 2, 0, k.Color("sidebar-selection-shadow"))
			iconColor = k.Color("accent-600")
			labelColor = k.Color("accent-600")
		}
		labelWeight = 600
	case btn.Hovered():
		btn.Background(k.navHoverFill())
		iconColor = k.Color("foreground-icon-primary")
		labelColor = k.Color("text-primary")
	}

	btn.Children(func() {
		ui.Column(c.Key("inner")).AlignItems(ui.Center).Justify(ui.Center).Gap(2).AccessHidden(true).Children(func() {
			if item.Icon != "" {
				k.Icon(c.Key("icon"), item.Icon, 18).TextColor(iconColor).Shrink(0).AccessHidden(true)
			}
			if item.Label != "" {
				ui.Text(c.Key("lbl"), item.Label).FontSize(10).FontWeight(labelWeight).TextColor(labelColor).SingleLine().AccessHidden(true)
			}
		})
		if item.Badge != "" {
			tone := item.BadgeTone
			if tone == StatusNeutral {
				tone = StatusCritical
			}
			ui.Row(c.Key("badge")).
				MinWidth(15).Height(15).Padding(0, 4).Radius(7.5).
				Center().Shrink(0).
				Background(k.navStatusColor(tone)).
				Absolute().Top(2).Right(2).PassThrough().AccessHidden(true).
				Children(func() {
					ui.Text(c.Key("t"), item.Badge).FontSize(10).FontWeight(600).FontFeatures("tnum").
						TextColor(ui.RGB(255, 255, 255)).SingleLine()
				})
		} else if item.Indicator != nil {
			ui.Box(c.Key("ind")).
				Size(7, 7).Radius(3.5).
				Background(k.navStatusColor(*item.Indicator)).
				Absolute().Top(5).Right(5).PassThrough().AccessHidden(true)
		}
	})
	if btn.Clicked() {
		st.pick(item.ID)
	}
}
