package desktopkit

import (
	"image/color"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// layEach retains layout interaction for BoardUI light and dark schemes.
func layEach(t *testing.T, fn func(t *testing.T, k Kit)) {
	t.Helper()
	eachKit(t, fn)
}

func scenarioCompositionSplitView(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		hidden, detail := ui.NewSignal(false), ui.NewSignal(false)
		toggled := 0
		view := func() {
			k.UiRoot(func() {
				k.SplitView(SplitViewProps{
					Title: "History", Subtitle: "21 items",
					Sidebar:            func() { k.Text("SidebarBody", TextProps{}) },
					SidebarHidden:      hidden.Get,
					OnSidebarHidden:    func(v bool) { hidden.Set(v); toggled++ },
					SidebarToggleLabel: "Toggle sidebar",
					Search:             func() { k.Text("SearchSlot", TextProps{}) },
					Toolbar:            func() { k.Text("ToolbarSlot", TextProps{}) },
					DetailOpen:         detail.Get, BackLabel: "Back", OnDetailBack: func() { detail.Set(false) },
				}, func() {
					k.Pane(PaneProps{Kind: PaneList, Label: "List", DetailOpen: detail.Get}, func() { k.Text("ListBody", TextProps{}) })
					k.Pane(PaneProps{Kind: PaneDetail, Label: "Detail", DetailOpen: detail.Get}, func() { k.Text("DetailBody", TextProps{}) })
				})
			})
		}
		tt := compositionTester(t, view, 1000, 600)
		for _, s := range []string{"History", "SidebarBody", "SearchSlot", "ToolbarSlot", "ListBody", "DetailBody"} {
			if !tt.HasText(s) {
				t.Fatalf("missing %q: %v", s, tt.Texts())
			}
		}
		if err := tt.Click("Toggle sidebar"); err != nil {
			t.Fatal(err)
		}
		tt.Advance(1e9)
		if !hidden.Peek() || toggled == 0 {
			t.Fatalf("toggle: hidden=%v toggled=%d", hidden.Peek(), toggled)
		}
		// The zero-width body stays mounted to preserve animation identity.
		if _, ok := tt.AccessByRole(ui.RoleText, "SidebarBody"); ok {
			t.Fatal("hidden sidebar is still exposed to accessibility")
		}

		// Narrow window: one pane at a time, Back returns to the list.
		tt = compositionTester(t, view, 600, 600)
		if !tt.HasText("ListBody") || tt.HasText("DetailBody") {
			t.Fatalf("narrow list: %v", tt.Texts())
		}
		detail.Set(true)
		tt.Frame()
		if tt.HasText("ListBody") || !tt.HasText("DetailBody") {
			t.Fatalf("narrow detail: %v", tt.Texts())
		}
		if err := tt.Click("Back"); err != nil {
			t.Fatal(err)
		}
		if detail.Peek() {
			t.Fatal("back did not close the detail")
		}
	})
}

func scenarioCompositionSplitViewOverlayEscape(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		hidden := ui.NewSignal(false)
		view := func() {
			k.UiRoot(func() {
				k.SplitView(SplitViewProps{
					Title: "T", Sidebar: func() { k.Text("SB", TextProps{}) },
					SidebarHidden: hidden.Get, OnSidebarHidden: hidden.Set, SidebarOverlay: true, SidebarToggleLabel: "Toggle",
				}, nil)
			})
		}
		tt := compositionTester(t, view, 900, 500)
		tt.KeyPress(0, ui.KeyEscape)
		if !hidden.Peek() {
			t.Fatal("Escape did not dismiss the overlay sidebar")
		}
	})
}

func TestSplitViewTitleLeadingAlignment(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		measure := func(t *testing.T, titleBar ui.TitleBar, props SplitViewProps) ui.Rect {
			t.Helper()
			hidden := ui.NewSignal(false)
			props.SidebarHidden = hidden.Get
			props.OnSidebarHidden = hidden.Set
			props.SidebarToggleLabel = "Toggle sidebar"
			view := func() {
				k.UiRoot(func() {
					p := props
					p.Sidebar = func() { k.Text("SB", TextProps{}) }
					p.ActivityRail = func() { ui.Box().Key("rail").Style(style.Width(k.ShellChrome().ActivityRailWidth)) }
					k.SplitView(p, func() {
						k.Text("Body", TextProps{})
					})
				})
			}
			tt := ui.NewTesterWith(view, 1100, 640, ui.TesterOptions{Dark: k.Dark})
			tt.SetTitleBar(titleBar)
			barH := k.ShellChrome().TitleBarHeight
			if titleBar.Height > barH {
				barH = titleBar.Height
			}
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleText && n.Name == props.Title && n.Bounds.Y < barH {
					return n.Bounds
				}
			}
			t.Fatalf("title %q not found in toolbar", props.Title)
			return ui.Rect{}
		}

		for _, mode := range []struct {
			name     string
			titleBar ui.TitleBar
		}{
			{name: "host-caption", titleBar: ui.TitleBar{}},
			{name: "integrated-caption", titleBar: ui.TitleBar{Height: 44, Left: 80}},
		} {
			t.Run(mode.name, func(t *testing.T) {
				searchCentered := measure(t, mode.titleBar, SplitViewProps{
					Title:          "All",
					Subtitle:       "50",
					SearchCentered: true,
					Search:         func() {},
					Toolbar:        func() {},
				})
				withToolbar := measure(t, mode.titleBar, SplitViewProps{
					Title:    "Devices",
					Subtitle: "1 online",
					Toolbar:  func() {},
				})
				plain := measure(t, mode.titleBar, SplitViewProps{
					Title: "General",
				})
				if searchCentered.X != withToolbar.X || searchCentered.X != plain.X {
					t.Errorf("title X misaligned: searchCentered=%+v withToolbar=%+v plain=%+v", searchCentered, withToolbar, plain)
				}
				if searchCentered.Y != withToolbar.Y || searchCentered.Y != plain.Y {
					t.Errorf("title Y misaligned: searchCentered=%+v withToolbar=%+v plain=%+v", searchCentered, withToolbar, plain)
				}
			})
		}
	})
}

func TestSplitViewRailFrameSeamlessCorner(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		hidden := ui.NewSignal(false)
		view := func() {
			k.UiRoot(func() {
				k.SplitView(SplitViewProps{
					Title:              "History",
					Sidebar:            func() { k.Text("SB", TextProps{}) },
					SidebarHidden:      hidden.Get,
					OnSidebarHidden:    hidden.Set,
					SidebarToggleLabel: "Toggle sidebar",
					ActivityRail: func() {
						k.ActivityRail(ActivityRailProps{
							Label: "Workspace",
							TopItems: []ActivityRailItem{
								{ID: "history", Label: "History", Icon: IconHistory, Active: true},
							},
						})
					},
				}, func() {
					k.Pane(PaneProps{Kind: PaneList, Label: "List"}, func() { k.Text("ListBody", TextProps{}) })
				})
			})
		}
		tt := ui.NewTesterWith(view, 1000, 600, ui.TesterOptions{Dark: k.Dark})
		im := tt.Image()
		scale := im.Bounds().Dx() / 1000
		if scale < 1 {
			scale = 1
		}
		at := func(x, y int) color.RGBA {
			return im.RGBAAt(x*scale, y*scale)
		}

		chrome := k.ShellChrome()
		railW := int(chrome.ActivityRailWidth)
		barH := int(chrome.TitleBarHeight)

		// Reference color of the seamless top-bar + ActivityRail L-frame.
		railBg := at(10, 10)
		// 1. No horizontal divider line between the top toolbar and the ActivityRail.
		for x := 4; x < railW-2; x += 4 {
			for _, y := range []int{barH - 2, barH - 1, barH, barH + 1} {
				if got := at(x, y); got != railBg {
					t.Fatalf("unexpected seam pixel at (%d,%d) between toolbar and ActivityRail: got %v, want rail bg %v", x, y, got, railBg)
				}
			}
		}
		// 2. Top-left corner (x=railW, y=barH) is rounded, while bottom-left stays square.
		sidebarBg := at(railW+40, barH+28)
		if sidebarBg == railBg {
			t.Fatalf("expected sidebar background %v to differ from rail background %v", sidebarBg, railBg)
		}
		if got := at(railW+1, barH+1); got != railBg {
			t.Fatalf("expected rounded top-left corner at (%d,%d) to reveal rail background %v, got %v (sidebar=%v)", railW+1, barH+1, railBg, got, sidebarBg)
		}
		if got := at(railW+2, 598); got != sidebarBg {
			t.Fatalf("expected square bottom-left corner at (%d,598) to keep sidebar background %v, got %v (rail=%v)", railW+2, sidebarBg, got, railBg)
		}
		// 3. The hairline border continues along the top edge after the corner arc and down the left edge below it.
		if got := at(railW+40, barH); got == railBg || got == sidebarBg {
			t.Fatalf("expected top workspace hairline at (%d,%d), got %v (rail=%v sidebar=%v)", railW+40, barH, got, railBg, sidebarBg)
		}
		if got := at(railW, barH+38); got == railBg || got == sidebarBg {
			t.Fatalf("expected left workspace hairline at (%d,%d), got %v (rail=%v sidebar=%v)", railW, barH+38, got, railBg, sidebarBg)
		}
	})
}

func TestDefaultWorkspaceCornerRadiusPerPlatform(t *testing.T) {
	if got := DefaultWorkspaceCornerRadius("darwin"); got != 10 {
		t.Fatalf("darwin default radius = %v, want 10", got)
	}
	if got := DefaultWorkspaceCornerRadius("windows"); got != 8 {
		t.Fatalf("windows default radius = %v, want 8", got)
	}
	if got := DefaultWorkspaceCornerRadius("linux"); got != 12 {
		t.Fatalf("linux default radius = %v, want 12", got)
	}
}

func TestSplitViewWorkspaceCornerRadiusOverride(t *testing.T) {
	k := Kit{Dark: true}
	render := func(radius float32, scale int) (railBg, sidebarBg, probeTop color.RGBA) {
		hidden := ui.NewSignal(false)
		view := func() {
			k.UiRoot(func() {
				k.SplitView(SplitViewProps{
					Title:                 "History",
					Sidebar:               func() { k.Text("SB", TextProps{}) },
					SidebarHidden:         hidden.Get,
					OnSidebarHidden:       hidden.Set,
					SidebarToggleLabel:    "Toggle sidebar",
					WorkspaceCornerRadius: radius,
					ActivityRail: func() {
						k.ActivityRail(ActivityRailProps{
							Label: "Workspace",
							TopItems: []ActivityRailItem{
								{ID: "history", Label: "History", Icon: IconHistory, Active: true},
							},
						})
					},
				}, func() {
					k.Pane(PaneProps{Kind: PaneList, Label: "List"}, func() { k.Text("ListBody", TextProps{}) })
				})
			})
		}
		tt := ui.NewTesterWith(view, 1000, 600, ui.TesterOptions{Dark: true})
		defer tt.Close()
		tt.SetScale(float32(scale))
		im := tt.Image()
		at := func(x, y int) color.RGBA { return im.RGBAAt(x*scale, y*scale) }
		chrome := k.ShellChrome()
		railW := int(chrome.ActivityRailWidth)
		barH := int(chrome.TitleBarHeight)
		// At (3,3) the 1-DIP stroke of the 8-DIP arc touches the pixel.
		// (3,4) clears its inner edge and remains outside the 16-DIP arc.
		return at(10, 10), at(railW+40, barH+28), at(railW+3, barH+4)
	}

	for _, scale := range []int{1, 2} {
		rail8, side8, top8 := render(8, scale)
		if rail8 == side8 || top8 != side8 {
			t.Errorf("%dx: expected 8-DIP radius to keep (3,4) inside sidebar=%v, got top=%v rail=%v", scale, side8, top8, rail8)
		}
		rail16, side16, top16 := render(16, scale)
		if rail16 == side16 || top16 != rail16 {
			t.Errorf("%dx: expected 16-DIP radius to clip (3,4) to rail=%v, got top=%v sidebar=%v", scale, rail16, top16, side16)
		}
	}
}
