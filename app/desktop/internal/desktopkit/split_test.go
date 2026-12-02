package desktopkit

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// layEach retains layout interaction for BoardUI light and dark schemes.
func layEach(t *testing.T, fn func(t *testing.T, k Kit)) {
	t.Helper()
	eachKit(t, fn)
}

func scenarioCompositionSplitView(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		hidden, detail := false, false
		toggled := 0
		view := func(c *ui.Context) {
			var r SplitViewResult
			k.UiRoot(c, func() {
				r = k.SplitView(c, SplitViewProps{
					Title: "History", Subtitle: "21 items",
					Sidebar:            func() { k.Text(c, "SidebarBody", TextProps{}) },
					SidebarHidden:      &hidden,
					SidebarToggleLabel: "Toggle sidebar",
					Search:             func() { k.Text(c, "SearchSlot", TextProps{}) },
					Toolbar:            func() { k.Text(c, "ToolbarSlot", TextProps{}) },
					DetailOpen:         &detail, BackLabel: "Back",
				}, func() {
					k.Pane(c.Key("l"), PaneProps{Kind: PaneList, Label: "List", DetailOpen: &detail}, func() { k.Text(c, "ListBody", TextProps{}) })
					k.Pane(c.Key("d"), PaneProps{Kind: PaneDetail, Label: "Detail", DetailOpen: &detail}, func() { k.Text(c, "DetailBody", TextProps{}) })
				})
			})
			if r.SidebarToggled {
				toggled++
			}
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
		if !hidden || toggled == 0 {
			t.Fatalf("toggle: hidden=%v toggled=%d", hidden, toggled)
		}
		// The zero-width body stays mounted to preserve animation identity.
		if _, ok := tt.Access("SidebarBody"); ok {
			t.Fatal("hidden sidebar is still exposed to accessibility")
		}

		// Narrow window: one pane at a time, Back returns to the list.
		tt = compositionTester(t, view, 600, 600)
		if !tt.HasText("ListBody") || tt.HasText("DetailBody") {
			t.Fatalf("narrow list: %v", tt.Texts())
		}
		detail = true
		tt.Frame()
		if tt.HasText("ListBody") || !tt.HasText("DetailBody") {
			t.Fatalf("narrow detail: %v", tt.Texts())
		}
		if err := tt.Click("Back"); err != nil {
			t.Fatal(err)
		}
		if detail {
			t.Fatal("back did not close the detail")
		}
	})
}

func scenarioCompositionSplitViewOverlayEscape(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		hidden := false
		view := func(c *ui.Context) {
			k.UiRoot(c, func() {
				k.SplitView(c, SplitViewProps{
					Title: "T", Sidebar: func() { k.Text(c, "SB", TextProps{}) },
					SidebarHidden: &hidden, SidebarOverlay: true, SidebarToggleLabel: "Toggle",
				}, nil)
			})
		}
		tt := compositionTester(t, view, 900, 500)
		tt.Key(0, ui.KeyEscape)
		if !hidden {
			t.Fatal("Escape did not dismiss the overlay sidebar")
		}
	})
}

func TestSplitViewTitleLeadingAlignment(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		measure := func(t *testing.T, titleBar ui.TitleBar, props SplitViewProps) ui.Rect {
			t.Helper()
			hidden := false
			props.SidebarHidden = &hidden
			props.SidebarToggleLabel = "Toggle sidebar"
			view := func(c *ui.Context) {
				k.UiRoot(c, func() {
					p := props
					p.Sidebar = func() { k.Text(c, "SB", TextProps{}) }
					p.ActivityRail = func() { ui.Box(c.Key("rail")).Width(ActivityRailWidth) }
					k.SplitView(c, p, func() {
						k.Text(c, "Body", TextProps{})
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
