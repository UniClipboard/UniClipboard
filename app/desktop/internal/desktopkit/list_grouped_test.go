package desktopkit

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

func manyItems(n int) []ItemListItem {
	out := make([]ItemListItem, n)
	for i := range out {
		out[i] = ItemListItem{ID: "i" + strconv.Itoa(i), Title: "Entry " + strconv.Itoa(i), Subtitle: "sub"}
	}
	return out
}

func scenarioCompositionGroupedListGroupsKeysAndWindow(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var st ListState
		var del []string
		footer := 0
		items := manyItems(200)
		tt := compositionTester(t, func(c *ui.Context) {
			k.Apply(c)
			k.GroupedList(c, &st, GroupedListProps{
				Label:  "History",
				Groups: []ListGroup{{ID: "g1", Title: "Today", Detail: "now", Trailing: "100 items", Count: 100}, {ID: "g2", Title: "Yesterday", Count: 100}},
				Items:  items,
				Footer: func() { footer++; ui.Text(c, "END") },
			})
			if ids, ok := st.DeleteRequested(); ok {
				del = ids
			}
		}, 500, 400)
		if !tt.HasText("Today") || !tt.HasText("Entry 0") {
			t.Fatalf("missing: %v", tt.Texts())
		}
		if tt.HasText("Entry 150") {
			t.Fatal("virtual list built an off-screen row")
		}
		if err := tt.Click("Entry 0"); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := tt.ClickWith(ui.Cmd, "Entry 2"); err != nil {
				t.Fatal(err)
			}
		}
		if got := st.Selection(); len(got) != 1 || got[0] != "i0" {
			t.Fatalf("selection after toggle: %v, want [i0]", got)
		}
		tt.Key(0, ui.KeyDown)
		if got := st.Selection(); len(got) != 1 || got[0] != "i3" {
			t.Fatalf("Down after toggling off Entry 2: %v, want [i3]", got)
		}
		if err := tt.Click("Entry 1"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyDown)
		tt.Key(ui.Shift, ui.KeyDown)
		if got := st.Selection(); len(got) != 2 || got[0] != "i2" {
			t.Fatalf("selection: %v", got)
		}
		tt.Key(ui.Cmd, ui.KeyA)
		if got := st.Selection(); len(got) != 200 {
			t.Fatalf("select all: %d", len(got))
		}
		tt.Key(0, ui.KeyDelete)
		if len(del) != 200 {
			t.Fatalf("delete: %d", len(del))
		}
		if footer == 0 {
			t.Fatal("footer not drawn")
		}

		st.Select("i4")
		items = items[2:]
		tt.Frame()
		tt.Key(0, ui.KeyDown)
		if got := st.Selection(); len(got) != 1 || got[0] != "i5" {
			t.Fatalf("Down after moving the programmatically selected row: %v, want [i5]", got)
		}
	})
}

func scenarioCompositionGroupedListViewportPlaceholders(t *testing.T) {
	layEach(t, func(t *testing.T, k Kit) {
		var st ListState
		items := manyItems(20)
		vp := &HistoryWindowViewport{Total: 100, Offset: 40}
		tt := compositionTester(t, func(c *ui.Context) {
			k.Apply(c)
			k.GroupedList(c, &st, GroupedListProps{Label: "H", Viewport: vp, Items: items})
		}, 500, 400)
		tt.Frame()
		f, l := st.VisibleRange()
		if f > l {
			t.Fatalf("range %d..%d", f, l)
		}
		vp.Reveal = "i5"
		tt.Frame()
		tt.Frame()
		if !tt.HasText("Entry 5") {
			t.Fatalf("reveal did not scroll: %v", tt.Texts())
		}
	})
}

func TestListStateScrollToTopAndDeferredScrollTo(t *testing.T) {
	t.Run("grouped-list", func(t *testing.T) {
		var st ListState
		k := Kit{}
		items := manyItems(60)
		groups := []ListGroup{{ID: "g1", Title: "Today", Count: 20}, {ID: "g2", Title: "Yesterday", Count: 40}}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			k.Apply(c)
			k.GroupedList(c, &st, GroupedListProps{Label: "H", Groups: groups, Items: items})
		}, 500, 320, ui.TesterOptions{})
		tt.Frame()

		// Scroll down to item 50.
		st.ScrollTo("i50")
		tt.Frame()
		tt.Frame()
		if first, _ := st.VisibleRange(); first == 0 {
			t.Fatalf("expected list to scroll away from top, first=%d", first)
		}

		// Replace items with a subset starting at old item i20, then ScrollToTop.
		items = manyItems(60)[20:45]
		groups = []ListGroup{{ID: "g2", Title: "Yesterday", Count: 25}}
		st.ScrollToTop()
		tt.Frame()
		tt.Frame()
		if first, _ := st.VisibleRange(); first != 0 {
			t.Fatalf("expected ScrollToTop to land at first=0, got %d", first)
		}
		if !tt.HasText("Entry 20") {
			t.Fatalf("expected top item Entry 20 visible after ScrollToTop, texts=%v", tt.Texts())
		}
	})

	t.Run("grouped-grid", func(t *testing.T) {
		var st ListState
		k := Kit{}
		items := gridItems(60)
		groups := []ListGroup{{ID: "g1", Title: "Today", Count: 20}, {ID: "g2", Title: "Yesterday", Count: 40}}
		tt := ui.NewTesterWith(func(c *ui.Context) {
			k.Apply(c)
			k.GroupedGrid(c, &st, GroupedGridProps{Label: "Grid", Groups: groups, Items: items})
		}, 700, 360, ui.TesterOptions{})
		tt.Frame()

		// Deferred ScrollTo must work on GroupedGrid using the visual grid row.
		st.ScrollTo("g50")
		tt.Frame()
		tt.Frame()
		if !tt.HasText("Card 50") {
			t.Fatalf("expected Card 50 visible after ScrollTo on grid, texts=%v", tt.Texts())
		}

		items = gridItems(60)[20:45]
		groups = []ListGroup{{ID: "g2", Title: "Yesterday", Count: 25}}
		st.ScrollToTop()
		tt.Frame()
		tt.Frame()
		if first, _ := st.VisibleRange(); first != 0 {
			t.Fatalf("expected grid ScrollToTop to land at first=0, got %d", first)
		}
		if !tt.HasText("Card 20") {
			t.Fatalf("expected top card Card 20 visible after ScrollToTop, texts=%v", tt.Texts())
		}
	})
}
