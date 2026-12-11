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
					p.ActivityRail = func() { ui.Box().Key("rail").Style(style.Width(ActivityRailWidth)) }
					k.SplitView(p, func() {
						k.Text("Body", TextProps{})
					})
				})
			}
			tt := ui.NewTesterWith(view, 1100, 640, ui.TesterOptions{Dark: k.Dark})
			tt.SetTitleBar(titleBar)
			for _, n := range tt.AccessAll() {
				if n.Role == ui.RoleText && n.Name == props.Title && n.Bounds.Y < 52 {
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
			{name: "integrated-caption", titleBar: ui.TitleBar{Height: 52, Left: 80}},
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

		// Reference color of the seamless top-bar + ActivityRail L-frame.
		railBg := at(10, 10)
		// 1. No horizontal divider line between the top toolbar and the ActivityRail (y=51..52, x < ActivityRailWidth).
		for x := 4; x < ActivityRailWidth-2; x += 4 {
			for _, y := range []int{50, 51, 52, 53} {
				if got := at(x, y); got != railBg {
					t.Fatalf("unexpected seam pixel at (%d,%d) between toolbar and ActivityRail: got %v, want rail bg %v", x, y, got, railBg)
				}
			}
		}
		// 2. Top-left corner (x=ActivityRailWidth, y=52) is rounded, while bottom-left stays square.
		sidebarBg := at(ActivityRailWidth+40, 80)
		if sidebarBg == railBg {
			t.Fatalf("expected sidebar background %v to differ from rail background %v", sidebarBg, railBg)
		}
		if got := at(ActivityRailWidth+1, 53); got != railBg {
			t.Fatalf("expected rounded top-left corner at (%d,53) to reveal rail background %v, got %v (sidebar=%v)", ActivityRailWidth+1, railBg, got, sidebarBg)
		}
		if got := at(ActivityRailWidth+2, 598); got != sidebarBg {
			t.Fatalf("expected square bottom-left corner at (%d,598) to keep sidebar background %v, got %v (rail=%v)", ActivityRailWidth+2, sidebarBg, got, railBg)
		}
		// 3. The hairline border continues along the top edge after the corner arc and down the left edge below it.
		if got := at(ActivityRailWidth+40, 52); got == railBg || got == sidebarBg {
			t.Fatalf("expected top workspace hairline at (%d,52), got %v (rail=%v sidebar=%v)", ActivityRailWidth+40, got, railBg, sidebarBg)
		}
		if got := at(ActivityRailWidth, 90); got == railBg || got == sidebarBg {
			t.Fatalf("expected left workspace hairline at (%d,90), got %v (rail=%v sidebar=%v)", ActivityRailWidth, got, railBg, sidebarBg)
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
	render := func(radius float32) (railBg, sidebarBg, probeTop color.RGBA) {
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
		im := tt.Image()
		scale := max(1, im.Bounds().Dx()/1000)
		at := func(x, y int) color.RGBA { return im.RGBAAt(x*scale, y*scale) }
		// Point (ActivityRailWidth+3, 55) is inside an 8-DIP arc (sidebarBg)
		// and outside a 16-DIP arc (railBg).
		return at(10, 10), at(ActivityRailWidth+40, 80), at(ActivityRailWidth+3, 55)
	}

	rail8, side8, top8 := render(8)
	if top8 != side8 {
		t.Fatalf("expected 8-DIP radius to keep (rail+3,55) inside sidebar=%v, got top=%v rail=%v", side8, top8, rail8)
	}
	rail16, side16, top16 := render(16)
	if top16 != rail16 {
		t.Fatalf("expected 16-DIP radius to clip (rail+3,55) to rail=%v, got top=%v sidebar=%v", rail16, top16, side16)
	}
}
