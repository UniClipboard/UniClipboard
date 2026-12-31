package desktopkit

import "testing"

func TestWorkspaceMeasurement(t *testing.T) {
	chrome := DefaultShellChrome()
	for _, test := range []struct {
		viewport, minimum           float32
		hidden, overlay, railHidden bool
		width, reflow               float32
	}{
		{900, 0, false, false, false, 656, 656},
		{899, 0, false, true, false, 851, 656},
		{918, SettingsPreviewMinimum, false, false, false, 674, 674},
		{917, SettingsPreviewMinimum, false, true, false, 869, 674},
		{918, SettingsPreviewMinimum, true, false, false, 870, 870},
		{917, SettingsPreviewMinimum, true, true, false, 869, 869},
		{540, 0, false, true, false, 492, 492},
		{539, 0, false, true, true, 539, 492},
	} {
		for _, zoom := range []float32{1, 1.5} {
			got := chrome.Measure(test.viewport*zoom, zoom, test.minimum, test.hidden)
			if got.Viewport != test.viewport || got.Width != test.width || got.Reflow != test.reflow || got.Overlay != test.overlay || got.RailHidden != test.railHidden {
				t.Errorf("measurement at %v× for %+v: %+v", zoom, test, got)
			}
		}
	}
}

func TestReflowDoesNotPromoteAtChromeBoundaries(t *testing.T) {
	chrome := DefaultShellChrome()
	for _, minimum := range []float32{0, SettingsPreviewMinimum, 780} {
		for _, hidden := range []bool{false, true} {
			var previous float32
			for width := float32(400); width <= 1200; width++ {
				metrics := chrome.Measure(width, 1, minimum, hidden)
				if metrics.Reflow > metrics.Width || metrics.Reflow < previous {
					t.Fatalf("minimum %.0f, hidden %v: %.0f -> %+v", minimum, hidden, previous, metrics)
				}
				previous = metrics.Reflow
			}
		}
	}
}

func TestContainerCapacity(t *testing.T) {
	grid := CardGrid{Basis: 240, Gap: 12}
	for columns := 2; columns <= 4; columns++ {
		width := grid.Width(columns)
		if grid.Columns(width-1) != columns-1 || grid.Columns(width) != columns || grid.Columns(width+1) != columns {
			t.Fatalf("wrong capacity at %.0f", width)
		}
	}
	if !SplitDensity(699, 700, 920).Single || SplitDensity(700, 700, 920).Single || !SplitDensity(919, 700, 920).Compact || SplitDensity(920, 700, 920).Compact {
		t.Fatal("split must reserve both panes before expanding")
	}
	if ToolbarDensity(729).Fits(130) || !ToolbarDensity(730).Fits(130) || !ToolbarDensity(479).Narrow || ToolbarDensity(480).Narrow {
		t.Fatal("secondary actions must fit after primary controls")
	}
}
