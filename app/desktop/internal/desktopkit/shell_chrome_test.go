package desktopkit

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestDefaultShellChromeDimensions(t *testing.T) {
	c := DefaultShellChrome()
	if c.TitleBarHeight != 44 {
		t.Fatalf("TitleBarHeight = %v, want 44", c.TitleBarHeight)
	}
	if c.ActivityRailWidth != 48 || c.ActivityButtonSize != 38 || c.ActivityIconSize != 17 {
		t.Fatalf("unexpected ActivityRail metrics: %+v", c)
	}
	if c.SidebarWidth != 196 || c.StandaloneSidebarWidth != 232 || c.UltraNarrowDrawerWidth != 244 {
		t.Fatalf("unexpected sidebar metrics: %+v", c)
	}
	// Sidebar toggle (28 DIP) at ToolbarPadLeft must share vertical axis with the ActivityRail.
	if gotCenter, railCenter := c.ToolbarPadLeft+14, c.ActivityRailWidth/2; gotCenter != railCenter {
		t.Fatalf("toggle center = %v, want rail center %v", gotCenter, railCenter)
	}
}

func TestSplitViewUnifiedShellChromeGeometryAndCorner(t *testing.T) {
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		t.Run(name, func(t *testing.T) {
			k := Kit{Dark: dark}
			hidden := ui.NewSignal(false)
			view := func() {
				k.UiRoot(func() {
					k.SplitView(SplitViewProps{
						Title:                 "History",
						Sidebar:               func() { k.Text("SB", TextProps{}) },
						SidebarHidden:         hidden.Get,
						OnSidebarHidden:       hidden.Set,
						SidebarToggleLabel:    "Toggle sidebar",
						WorkspaceCornerRadius: DefaultWorkspaceCornerRadius("windows"),
						ActivityRail: func() {
							k.ActivityRail(ActivityRailProps{
								Label: "Workspace",
								TopItems: []ActivityRailItem{
									{ID: "history", Label: "History", Icon: IconHistory, Active: true},
									{ID: "devices", Label: "Devices", Icon: IconDevices},
								},
								BottomItems: []ActivityRailItem{
									{ID: "settings", Label: "Settings", Icon: IconGear},
								},
							})
						},
					}, func() {
						k.Pane(PaneProps{Kind: PaneList, Label: "List"}, func() { k.Text("ListBody", TextProps{}) })
					})
				})
			}

			tt := ui.NewTesterWith(view, 1000, 600, ui.TesterOptions{Dark: dark})
			bar, ok := tt.AccessByRole(ui.RoleToolbar, "History")
			if !ok || bar.Bounds.H != 44 {
				t.Fatalf("toolbar bounds = %+v (ok=%v), want H=44", bar.Bounds, ok)
			}
			toggle, ok := tt.AccessByRole(ui.RoleButton, "Toggle sidebar")
			if !ok || toggle.Bounds.X != 10 || toggle.Bounds.W != 28 || toggle.Bounds.H != 28 {
				t.Fatalf("toggle bounds = %+v (ok=%v), want X=10 28x28", toggle.Bounds, ok)
			}
			histBtn, ok := tt.AccessByRole(ui.RoleButton, "History")
			if !ok || histBtn.Bounds.X != 5 || histBtn.Bounds.W != 38 || histBtn.Bounds.H != 38 || histBtn.Bounds.Y != 50 {
				t.Fatalf("rail button bounds = %+v (ok=%v), want X=5 Y=50 38x38", histBtn.Bounds, ok)
			}
			if toggle.Bounds.X+toggle.Bounds.W/2 != histBtn.Bounds.X+histBtn.Bounds.W/2 {
				t.Fatalf("toggle center %v != rail button center %v", toggle.Bounds.X+toggle.Bounds.W/2, histBtn.Bounds.X+histBtn.Bounds.W/2)
			}
			listPane, ok := tt.AccessByRole(ui.RoleRegion, "List")
			if !ok || listPane.Bounds.X != 244 || listPane.Bounds.Y != 44 {
				t.Fatalf("list pane bounds = %+v (ok=%v), want X=244 Y=44", listPane.Bounds, ok)
			}

			im := tt.Image()
			scale := max(1, im.Bounds().Dx()/1000)
			at := func(x, y int) color.RGBA { return im.RGBAAt(x*scale, y*scale) }
			railBg := at(10, 10)
			sidebarBg := at(48+40, 44+28)
			if sidebarBg == railBg {
				t.Fatalf("expected sidebar background %v to differ from rail background %v", sidebarBg, railBg)
			}
			// Seamless L-frame transition between 44-DIP top bar and 48-DIP rail.
			for x := 4; x < 46; x += 4 {
				for _, y := range []int{42, 43, 44, 45} {
					if got := at(x, y); got != railBg {
						t.Fatalf("unexpected seam pixel at (%d,%d): got %v want %v", x, y, got, railBg)
					}
				}
			}
			if got := at(49, 45); got != railBg {
				t.Fatalf("expected rounded top-left corner at (49,45) to show rail bg %v, got %v", railBg, got)
			}
			if got := at(48+40, 44); got == railBg || got == sidebarBg {
				t.Fatalf("expected top workspace hairline at (88,44), got %v", got)
			}
			if got := at(48, 80); got == railBg || got == sidebarBg {
				t.Fatalf("expected left workspace hairline at (48,80), got %v", got)
			}
		})
	}
}
