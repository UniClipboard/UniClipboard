package panel

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"weak"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestQuickPanelSatelliteSizeFitsWrappedContent(t *testing.T) {
	const prodRecord = "修复 UniClipboard/UniClipboard PR #2319 失败的 CI 检查：https://github.com/UniClipboard/UniClipboard/pull/2319"

	cases := []struct {
		name       string
		entry      qpEntry
		textZoom   int
		windowZoom int
		live       bool
	}{
		{
			name: "production-single-line-cjk-and-url",
			entry: qpEntry{
				id:     "prod-2319",
				title:  prodRecord,
				text:   prodRecord,
				kind:   panelmodel.Text,
				source: "本机",
				age:    "昨天 18:50",
			},
		},
		{
			name: "production-record-text-zoom-up",
			entry: qpEntry{
				id:     "prod-2319-zoom",
				title:  prodRecord,
				text:   prodRecord,
				kind:   panelmodel.Text,
				source: "本机",
				age:    "昨天 18:50",
			},
			textZoom: 3,
		},
		{
			name: "production-record-narrow-window-zoom",
			entry: qpEntry{
				id:     "prod-2319-narrow",
				title:  prodRecord,
				text:   prodRecord,
				kind:   panelmodel.Text,
				source: "本机",
				age:    "昨天 18:50",
			},
			windowZoom: -2,
		},
		{
			name: "wrapped-code-entry",
			entry: qpEntry{
				id:     "code-long",
				title:  "func syncWindow",
				text:   "func syncWindow(width int, height int, anchor Rectangle) error { return applySatelliteBounds(width, height, anchor, true) }",
				kind:   panelmodel.Code,
				source: "本机",
				age:    "刚刚",
			},
		},
		{
			name: "wrapped-link-entry",
			entry: qpEntry{
				id:     "link-long",
				title:  "Unic Pull Request #2319: Remove inline status alert component from Desktop quick panel",
				text:   "https://github.com/UniClipboard/UniClipboard/pull/2319/files?diff=split&w=1#diff-quick-panel-window",
				kind:   panelmodel.Link,
				source: "本机",
				age:    "昨天 18:50",
			},
		},
		{
			name: "wrapped-file-list",
			entry: qpEntry{
				id:     "files-long",
				title:  "files",
				text:   "/Users/mark/workspace/UniClipboard/app/desktop/internal/desktopui/quick_panel_window.go\nuni-clipboard-desktop-quick-panel-rendering-and-satellite-sizing.go",
				kind:   panelmodel.File,
				source: "本机",
				age:    "刚刚",
			},
		},
		{
			name: "short-single-line-min-height",
			entry: qpEntry{
				id:     "short",
				title:  "hello",
				text:   "hello",
				kind:   panelmodel.Text,
				source: "本机",
				age:    "刚刚",
			},
		},
		{
			name: "unbroken-long-token",
			entry: qpEntry{
				id:     "token",
				title:  "jwt",
				text:   strings.Repeat("eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9", 4),
				kind:   panelmodel.Text,
				source: "本机",
				age:    "刚刚",
			},
		},
		{
			name: "trailing-newlines",
			entry: qpEntry{
				id:     "trailing-nl",
				title:  "line 1",
				text:   "第一行内容\n第二行内容\n\n",
				kind:   panelmodel.Text,
				source: "本机",
				age:    "刚刚",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := &View{queue: fixtureQueue(),
				theme: "light",

				visible:    true,
				keyboard:   true,
				hovered:    -1,
				textZoom:   tc.textZoom,
				windowZoom: tc.windowZoom,
				entries:    []qpEntry{tc.entry},
				rows:       []qpEntry{tc.entry},
			}
			bindFixtureQuick(t, p)
			var gotW, gotH int
			p.onUpdate = func() {
				gotW, gotH = p.SatelliteSize()
				p.satelliteWidth, p.satelliteHeight = gotW, gotH
			}
			panel := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
			panel.Advance(510 * time.Millisecond)
			if p.previewID != tc.entry.id {
				t.Fatalf("previewID = %q, want %q", p.previewID, tc.entry.id)
			}
			if gotW <= 0 || gotH <= 0 {
				t.Fatalf("unexpected satellite size %dx%d", gotW, gotH)
			}
			if tc.windowZoom == 0 && gotH < 100 {
				t.Fatalf("satellite height %d at default zoom is below minimum native frame floor 100", gotH)
			}

			sat := ui.NewTesterWith(p.DrawSatellite, float32(gotW), float32(gotH), ui.TesterOptions{Dark: false})
			sat.Frame()
			// If satellite refined its size, apply and re-check.
			if gotW != p.satelliteWidth || gotH != p.satelliteHeight {
				sat.Resize(float32(p.satelliteWidth), float32(p.satelliteHeight))
				sat.Frame()
				gotW, gotH = p.satelliteWidth, p.satelliteHeight
			}

			probe := tc.entry.text
			if tc.entry.kind == panelmodel.File {
				parts := strings.Split(tc.entry.text, "\n")
				probe = parts[len(parts)-1]
			}
			before, ok := sat.Find(probe)
			if !ok {
				t.Fatalf("could not find preview text %q in satellite", probe)
			}
			bottomEdge := before.Y + before.H + qpSatelliteBodyPadBot + qpSatelliteBorder
			if bottomEdge > float32(gotH)+1 {
				t.Fatalf("preview content clipped: text bottom+padding=%.1f > satellite height=%d (text rect=%+v)", bottomEdge, gotH, before)
			}

			// Verify scroll container has zero vertical overflow in either scroll direction.
			for _, dy := range []float32{200, -200} {
				sat.Scroll(ui.Point{X: float32(gotW) / 2, Y: float32(gotH) / 2}, 0, dy)
				sat.Frame()
				after, ok := sat.Find(probe)
				if !ok {
					t.Fatalf("lost preview text after scroll dy=%v", dy)
				}
				if after.Y != before.Y {
					t.Fatalf("satellite overflowed and scrolled (dy=%v): before.Y=%.1f after.Y=%.1f (height=%d, text rect=%+v)", dy, before.Y, after.Y, gotH, before)
				}
			}
		})
	}
}

func TestQuickPanelMenuMatchesPanelWidth(t *testing.T) {
	for _, zoom := range []int{-2, 0, 3} {
		p := newFixtureQuick(t, "light", "history")
		p.windowZoom = zoom
		want := int(qpPanelWidth * desktopkit.ZoomScale(zoom))
		p.openActions()
		if w, _ := p.SatelliteSize(); w != want {
			t.Fatalf("zoom %d: actions width %d, want %d", zoom, w, want)
		}
		p.openSendMenu(true)
		if p.menu != "send" {
			t.Fatal("send submenu did not open")
		}
		if w, _ := p.SatelliteSize(); w != want {
			t.Fatalf("zoom %d: send width %d, want %d", zoom, w, want)
		}
	}
}

func TestQuickPanelSatelliteMenuFitsWithoutOverflow(t *testing.T) {
	for _, textZoom := range []int{0, 3} {
		p := newFixtureQuick(t, "light", "history")
		p.textZoom = textZoom
		var gotW, gotH int
		p.onUpdate = func() {
			gotW, gotH = p.SatelliteSize()
			p.satelliteWidth, p.satelliteHeight = gotW, gotH
		}
		panel := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
		panel.Advance(510 * time.Millisecond)
		p.openActions()
		panel.Frame()
		sat := ui.NewTesterWith(p.DrawSatellite, float32(gotW), float32(gotH), ui.TesterOptions{Dark: false})
		sat.Frame()
		if gotW != p.satelliteWidth || gotH != p.satelliteHeight {
			sat.Resize(float32(p.satelliteWidth), float32(p.satelliteHeight))
			sat.Frame()
			gotW, gotH = p.satelliteWidth, p.satelliteHeight
		}
		actions := p.actions()
		lastLabel := p.actionLabel(actions[len(actions)-1])
		before, ok := sat.Find(lastLabel)
		if !ok {
			t.Fatalf("textZoom=%d: missing last action %q", textZoom, lastLabel)
		}
		for _, dy := range []float32{200, -200} {
			sat.Scroll(ui.Point{X: float32(gotW) / 2, Y: float32(gotH) / 2}, 0, dy)
			sat.Frame()
			after, ok := sat.Find(lastLabel)
			if !ok || after.Y != before.Y {
				t.Fatalf("textZoom=%d: actions menu scrolled (dy=%v): before=%v after=%v (height=%d)", textZoom, dy, before, after, gotH)
			}
		}
	}
}

func TestQuickPanelSatelliteSizeClampsHugeTextAndFollowsPreviewID(t *testing.T) {
	short := qpEntry{id: "short", title: "hi", text: "hi", kind: panelmodel.Text, source: "本机", age: "刚刚"}
	huge := qpEntry{id: "huge", title: "huge", text: strings.Repeat("这是一段非常长的剪贴板文本内容用于验证高度上限。", 4000), kind: panelmodel.Text, source: "本机", age: "刚刚"}
	multi := qpEntry{id: "multi", title: "multi", text: strings.Repeat("第 1 行内容\n", 10), kind: panelmodel.Text, source: "本机", age: "刚刚"}

	p := &View{queue: fixtureQueue(),
		theme: "light",

		visible:  true,
		keyboard: true,
		hovered:  -1,
		entries:  []qpEntry{multi, short, huge},
		rows:     []qpEntry{multi, short, huge},
	}
	bindFixtureQuick(t, p)
	var gotW, gotH int
	p.onUpdate = func() {
		gotW, gotH = p.SatelliteSize()
		p.satelliteWidth, p.satelliteHeight = gotW, gotH
	}
	panel := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	panel.Advance(510 * time.Millisecond)
	multiH := gotH
	if p.previewID != "multi" || multiH <= qpSatelliteMinHeight {
		t.Fatalf("expected multi preview taller than min height, previewID=%q height=%d", p.previewID, multiH)
	}

	// Move selection to short item, but stay within the 120ms preview delay:
	// satellite is still showing "multi" and must keep sizing for previewID ("multi"), not active ("short").
	p.SelectRow(1)
	panel.Frame()
	if p.previewID != "multi" {
		t.Fatalf("preview switched too early: %q", p.previewID)
	}
	if gotH != multiH {
		t.Fatalf("satellite resized to active() before previewID changed: got %d, want %d", gotH, multiH)
	}

	// Select huge text and wait for preview to switch: height must clamp cleanly to qpSatelliteMaxHeight
	// and remain scrollable.
	p.SelectRow(2)
	panel.Advance(150 * time.Millisecond)
	if p.previewID != "huge" {
		t.Fatalf("preview did not switch to huge: %q", p.previewID)
	}
	proof.WaitView(t, panel, func() bool {
		e := p.previewEntry()
		return e != nil && len(e.text) == len(huge.text)
	})
	if gotW != qpSatellitePreviewWidth || gotH != qpSatelliteMaxHeight {
		t.Fatalf("huge text satellite size = %dx%d, want %dx%d", gotW, gotH, qpSatellitePreviewWidth, qpSatelliteMaxHeight)
	}
	sat := ui.NewTesterWith(p.DrawSatellite, float32(gotW), float32(gotH), ui.TesterOptions{Dark: false})
	sat.Frame()
	before, ok := sat.Find(huge.text)
	if !ok {
		t.Fatal("missing huge text in satellite")
	}
	scrolled := false
	for _, dy := range []float32{200, -200} {
		sat.Scroll(ui.Point{X: float32(gotW) / 2, Y: float32(gotH) / 2}, 0, dy)
		sat.Frame()
		if after, ok := sat.Find(huge.text); ok && after.Y != before.Y {
			scrolled = true
			break
		}
	}
	if !scrolled {
		t.Fatalf("expected huge text satellite to be scrollable (height=%d, rect=%+v)", gotH, before)
	}
}

func TestQuickPanelExitFavoritesResetsSelectionAndAnchor(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	client := api.NewClient(filepath.Join(t.TempDir(), "unused.sock"))
	q := fixtureLiveQuick(ctx, client, "light", nil)
	defer q.live.binding.Events.Close()
	// Keep poll() from spawning background RPCs against the unused socket.
	q.live.binding.Browse.Loading = true

	allEntries := testQuickEntries(30, "hist")
	allEntries[25].Pinned = true
	allEntries[25].Title = "NixOS/nixpkgs"
	allEntries[25].Text = "NixOS/nixpkgs"

	// Step 1-2: enter Favorites with the old record selected at row 0.
	q.search().Favorite = true
	favKey := q.live.binding.Browse.QueryKey()
	q.live.binding.Browse.Rows = []browse.Entry{allEntries[25]}
	q.live.binding.Browse.Loaded = true
	q.live.binding.Browse.DisplayedKey = favKey
	q.live.binding.Browse.Revision = 1

	var syncedBounds []mygo.Rectangle
	q.onUpdate = func() {
		if q.menu == "" && q.previewEntry() == nil {
			q.satelliteWidth, q.satelliteHeight = 0, 0
			q.satelliteAnchor = mygo.Rectangle{}
			return
		}
		q.satelliteWidth, q.satelliteHeight = q.SatelliteSize()
		bounds := q.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
		q.satelliteAnchor = bounds
		syncedBounds = append(syncedBounds, bounds)
	}

	tt := ui.NewTesterWith(q.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	tt.Advance(510 * time.Millisecond)
	if q.selected != 0 || q.active() == nil || q.active().id != "hist-25" {
		t.Fatalf("favorites selection = (%d, %v), want (0, hist-25)", q.selected, q.active())
	}
	if q.previewID != "hist-25" {
		t.Fatalf("favorites previewID = %q, want hist-25", q.previewID)
	}

	// Step 3: exit Favorites. Render an intermediate frame while the "All" query
	// is still in flight (d.entries and displayedKey still belong to Favorites).
	q.toggleFavoriteFilter()
	// Cancel the synthetic RPC against unused.sock and keep loading=true so
	// the test controls exact delivery timing deterministically.
	q.live.binding.Browse.Invalidate()
	q.live.binding.Browse.Loading = true
	tt.Frame()
	if len(q.rows) != 0 {
		t.Fatalf("stale favorites rows leaked while exiting favorites: len=%d first=%+v", len(q.rows), q.rows[0])
	}
	if q.previewEntry() != nil {
		t.Fatalf("satellite preview stayed open for stale entry %+v while exiting favorites", q.previewEntry())
	}

	// Now deliver the "All" results where hist-25 sits far below the viewport.
	q.live.binding.Browse.Rows = allEntries
	q.live.binding.Browse.DisplayedKey = q.live.binding.Browse.QueryKey()
	q.live.binding.Browse.Revision = 2
	syncedBounds = nil
	q.live.binding.Owner.Post()

	tt.Frame()
	tt.Advance(510 * time.Millisecond)

	if q.selected != 0 || q.active() == nil || q.active().id != "hist-00" {
		t.Fatalf("post-exit selection = (%d, %v), want (0, hist-00)", q.selected, q.active())
	}
	if q.previewID != "hist-00" {
		t.Fatalf("post-exit previewID = %q, want hist-00", q.previewID)
	}
	const headerBottom = qpSearchRowHeight
	const footerTop = qpPanelHeight - 34
	row0, ok := tt.AccessByRole(ui.RoleButton, "历史：hist item 00")
	if !ok {
		t.Fatal("row 0 missing after exiting favorites")
	}
	if row0.Bounds.Y < headerBottom || row0.Bounds.Y+row0.Bounds.H > footerTop {
		t.Fatalf("row 0 bounds %+v outside visible viewport [%d, %d]", row0.Bounds, headerBottom, footerTop)
	}
	if len(syncedBounds) == 0 {
		t.Fatal("expected satellite anchor sync after exiting favorites")
	}
	last := syncedBounds[len(syncedBounds)-1]
	if last.Y < headerBottom || last.Y+last.Height > footerTop {
		t.Fatalf("satellite anchor %+v outside visible viewport [%d, %d]", last, headerBottom, footerTop)
	}
}

func TestQuickPanelSatelliteAnchorClampsOffscreenSelectedRow(t *testing.T) {
	entries := make([]qpEntry, 30)
	for i := range entries {
		entries[i] = qpEntry{
			id:     "e-" + string(rune('a'+i/26)) + string(rune('a'+i%26)),
			title:  "item " + string(rune('A'+i%26)),
			text:   "preview text",
			kind:   panelmodel.Text,
			source: "本机",
			age:    "刚刚",
		}
	}
	p := &View{queue: fixtureQueue(),
		theme: "light",

		visible:  true,
		keyboard: true,
		hovered:  -1,
		entries:  entries,
		rows:     entries,
	}
	bindFixtureQuick(t, p)
	var lastBounds mygo.Rectangle
	updates := 0
	p.onUpdate = func() {
		updates++
		p.satelliteWidth, p.satelliteHeight = p.SatelliteSize()
		lastBounds = p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
		p.satelliteAnchor = lastBounds
	}

	tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	tt.Advance(510 * time.Millisecond)

	const headerBottom = qpSearchRowHeight
	const footerTop = qpPanelHeight - 34
	if lastBounds.Y < headerBottom || lastBounds.Y+lastBounds.Height > footerTop {
		t.Fatalf("initial anchor %+v outside [%d, %d]", lastBounds, headerBottom, footerTop)
	}

	// Scroll row 0 far above the viewport while keeping it selected.
	for range 6 {
		tt.Scroll(ui.Point{X: qpPanelWidth / 2, Y: qpPanelHeight / 2}, 0, 240)
		tt.Frame()
	}
	if lastBounds.Y < headerBottom || lastBounds.Y+lastBounds.Height > footerTop {
		t.Fatalf("anchor after scrolling selected row above viewport = %+v, want inside [%d, %d]", lastBounds, headerBottom, footerTop)
	}

	// Select row 25, scroll it into view, then scroll the list back to top so
	// row 25 sits far below the panel; the anchor must remain clamped inside the viewport.
	p.SelectRow(25)
	tt.Frame()
	tt.Advance(150 * time.Millisecond)
	for range 6 {
		tt.Scroll(ui.Point{X: qpPanelWidth / 2, Y: qpPanelHeight / 2}, 0, -240)
		tt.Frame()
	}
	if lastBounds.Y < headerBottom || lastBounds.Y+lastBounds.Height > footerTop {
		t.Fatalf("anchor after scrolling selected row below viewport = %+v, want inside [%d, %d]", lastBounds, headerBottom, footerTop)
	}

	// Direct guard against extreme raw anchor coordinates (e.g. off-screen row or zoom).
	p.anchor = ui.Rect{Y: 950, H: 30}
	if b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight); b.Y < headerBottom || b.Y+b.Height > footerTop {
		t.Fatalf("extreme positive anchor not clamped: %+v", b)
	}
	p.anchor = ui.Rect{Y: -400, H: 30}
	if b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight); b.Y < headerBottom || b.Y+b.Height > footerTop {
		t.Fatalf("extreme negative anchor not clamped: %+v", b)
	}
	if updates == 0 {
		t.Fatal("expected satellite updates")
	}
}

func TestQuickPanelSuggestionFlyoutCompactCaretAnchorAndNoSqueeze(t *testing.T) {
	p := newFixtureQuick(t, "light", "history")
	tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	tt.Frame()

	firstRowLabel := p.tr("历史：") + p.rows[0].title
	beforeRow, ok := tt.AccessByRole(ui.RoleButton, firstRowLabel)
	if !ok {
		t.Fatalf("missing initial history row %q", firstRowLabel)
	}

	// Typing "#" opens the independent suggestion flyout without shifting the history list down.
	tt.Type("#")
	afterRow, ok := tt.AccessByRole(ui.RoleButton, firstRowLabel)
	if !ok {
		t.Fatalf("missing history row %q after opening suggestions", firstRowLabel)
	}
	if afterRow.Bounds.Y != beforeRow.Bounds.Y {
		t.Fatalf("history row shifted when suggestions opened: before.Y=%.1f after.Y=%.1f", beforeRow.Bounds.Y, afterRow.Bounds.Y)
	}

	sw, sh := p.suggestionFlyoutSize()
	if sw != qpSuggestFlyoutWidth || sh <= 0 {
		t.Fatalf("suggestionFlyoutSize() = %dx%d, want width=%d height>0", sw, sh, qpSuggestFlyoutWidth)
	}
	startAnchor := p.suggestionAnchorBounds(qpPanelWidth, sw)
	if startAnchor.Y != 0 || startAnchor.Height != qpSearchRowHeight || startAnchor.Width != sw {
		t.Fatalf("unexpected start anchor %+v", startAnchor)
	}

	// Render the flyout at default and zoomed text sizes; verify no vertical clipping and bottom-up order.
	for _, textZoom := range []int{0, 3} {
		p.textZoom = textZoom
		w, h := p.suggestionFlyoutSize()
		flyout := ui.NewTesterWith(p.suggestView, float32(w), float32(h), ui.TesterOptions{Dark: false})
		flyout.Frame()
		opts := p.Suggestions()
		if len(opts) < 3 {
			t.Fatalf("expected at least 3 suggestions for '#', got %d", len(opts))
		}
		row0, ok0 := flyout.AccessByRole(ui.RoleButton, p.tr("建议：")+p.filterLabel(opts[0]))
		row1, ok1 := flyout.AccessByRole(ui.RoleButton, p.tr("建议：")+p.filterLabel(opts[1]))
		if !ok0 || !ok1 {
			t.Fatalf("textZoom=%d: missing rendered suggestion rows (ok0=%v ok1=%v)", textZoom, ok0, ok1)
		}
		if row0.Bounds.Y <= row1.Bounds.Y {
			t.Fatalf("textZoom=%d: expected option 0 below option 1 (bottom-up), got row0.Y=%.1f row1.Y=%.1f", textZoom, row0.Bounds.Y, row1.Bounds.Y)
		}
		if bottom := row0.Bounds.Y + row0.Bounds.H + qpSuggestPad + qpSatelliteBorder; bottom > float32(h)+1 {
			t.Fatalf("textZoom=%d: bottom suggestion row clipped: bottom=%.1f > height=%d", textZoom, bottom, h)
		}
	}
	p.textZoom = 0

	// Caret-following anchor moves right as text precedes the prefix, and clamps within the panel.
	p.search().Buffer = "API 调试 #"
	p.search().Start = len([]rune(p.search().Buffer))
	p.search().End = p.search().Start
	p.search().Open = true
	p.update()
	tt.Frame()
	midAnchor := p.suggestionAnchorBounds(qpPanelWidth, sw)
	if midAnchor.X <= startAnchor.X {
		t.Fatalf("expected caret anchor to shift right for %q: start.X=%d mid.X=%d", p.search().Buffer, startAnchor.X, midAnchor.X)
	}
	if midAnchor.X+midAnchor.Width > qpPanelWidth {
		t.Fatalf("mid caret anchor overflowed panel width: %+v", midAnchor)
	}

	p.search().Buffer = strings.Repeat("长前缀文本", 10) + " #"
	p.search().Start = len([]rune(p.search().Buffer))
	p.search().End = p.search().Start
	p.update()
	tt.Frame()
	clampedAnchor := p.suggestionAnchorBounds(qpPanelWidth, sw)
	if wantMaxX := qpPanelWidth - sw; clampedAnchor.X != wantMaxX {
		t.Fatalf("long prefix anchor.X = %d, want clamped %d", clampedAnchor.X, wantMaxX)
	}

	// Opening the action menu suppresses the suggestion flyout.
	p.menu = "main"
	if w, h := p.suggestionFlyoutSize(); w != 0 || h != 0 {
		t.Fatalf("expected suggestion flyout hidden while menu is open, got %dx%d", w, h)
	}
}

func TestQuickPanelSuggestionFlyoutDownwardFallbackDirection(t *testing.T) {
	parent := mygo.Rectangle{X: 200, Y: 40, Width: qpPanelWidth, Height: qpPanelHeight}
	anchor := mygo.Rectangle{X: 28, Y: 0, Width: qpSuggestFlyoutWidth, Height: qpSearchRowHeight}
	if suggestionFlyoutPlacedBelow(parent, anchor, mygo.Rectangle{X: 228, Y: 100, Width: qpSuggestFlyoutWidth, Height: 180}) != true {
		t.Fatal("expected flyout below anchor to report placed below")
	}
	if suggestionFlyoutPlacedBelow(mygo.Rectangle{X: 200, Y: 300, Width: qpPanelWidth, Height: qpPanelHeight}, anchor, mygo.Rectangle{X: 228, Y: 112, Width: qpSuggestFlyoutWidth, Height: 180}) != false {
		t.Fatal("expected flyout above anchor to report not placed below")
	}
	// Unpositioned backend (e.g. Wayland reporting 0,0 for both parent and flyout) must not falsely flip.
	if suggestionFlyoutPlacedBelow(mygo.Rectangle{Width: qpPanelWidth, Height: qpPanelHeight}, anchor, mygo.Rectangle{Width: qpSuggestFlyoutWidth, Height: 180}) != false {
		t.Fatal("expected zero-origin flyout not to falsely report placed below")
	}
	if suggestionFlyoutPlacedBelow(parent, anchor, mygo.Rectangle{}) != false {
		t.Fatal("expected empty flyout bounds not to report placed below")
	}

	p := newFixtureQuick(t, "light", "history")
	tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: false})
	tt.Frame()
	tt.Type("#")
	opts := p.Suggestions()
	if len(opts) <= qpSuggestMaxVisible {
		t.Fatalf("expected more than %d suggestions for '#' to exercise overflow note, got %d", qpSuggestMaxVisible, len(opts))
	}

	// Simulate insufficient room above the input so the flyout flips below it.
	p.suggestBelow = true
	w, h := p.suggestionFlyoutSize()
	flyout := ui.NewTesterWith(p.suggestView, float32(w), float32(h), ui.TesterOptions{Dark: false})
	flyout.Frame()

	row0, ok0 := flyout.AccessByRole(ui.RoleButton, p.tr("建议：")+p.filterLabel(opts[0]))
	row1, ok1 := flyout.AccessByRole(ui.RoleButton, p.tr("建议：")+p.filterLabel(opts[1]))
	rowLast, okLast := flyout.AccessByRole(ui.RoleButton, p.tr("建议：")+p.filterLabel(opts[qpSuggestMaxVisible-1]))
	if !ok0 || !ok1 || !okLast {
		t.Fatalf("missing rendered suggestion rows in downward mode (ok0=%v ok1=%v okLast=%v)", ok0, ok1, okLast)
	}
	if row0.Bounds.Y >= row1.Bounds.Y {
		t.Fatalf("expected top-to-bottom order when placed below: row0.Y=%.1f row1.Y=%.1f", row0.Bounds.Y, row1.Bounds.Y)
	}
	moreText := fmt.Sprintf(p.tr("还有 %d 条"), len(opts)-qpSuggestMaxVisible)
	moreRect, okMore := flyout.Find(moreText)
	if !okMore {
		t.Fatalf("expected overflow note %q in downward flyout, texts=%v", moreText, flyout.Texts())
	}
	if moreRect.Y <= rowLast.Bounds.Y {
		t.Fatalf("expected overflow note below last visible row in downward mode: more.Y=%.1f last.Y=%.1f", moreRect.Y, rowLast.Bounds.Y)
	}

	// Keyboard navigation follows visual top-to-bottom order when placed below.
	if p.search().Highlight != 0 {
		t.Fatalf("initial suggestCursor = %d, want 0", p.search().Highlight)
	}
	tt.Key(0, ui.KeyDown)
	if p.search().Highlight != 1 {
		t.Fatalf("Down in downward flyout: suggestCursor = %d, want 1", p.search().Highlight)
	}
	tt.Key(0, ui.KeyUp)
	if p.search().Highlight != 0 {
		t.Fatalf("Up in downward flyout: suggestCursor = %d, want 0", p.search().Highlight)
	}
}

func TestQuickPanelMoveListenerReleasesClosedScene(t *testing.T) {
	var p View
	moves := 0
	// Model the scene held by the satellite animations. The native window
	// can retain its listener until another window is created.
	scene := func() weak.Pointer[ui.Bitmap] {
		image := &ui.Bitmap{}
		p.onUpdate = func() {
			moves++
			runtime.KeepAlive(image)
		}
		return weak.Make(image)
	}()
	move := p.syncNativeWindow
	move()
	if moves != 1 {
		t.Fatal("move did not update the open satellite")
	}
	p.detachWindow()
	runtime.GC()
	move()
	if moves != 1 || scene.Value() != nil {
		t.Fatal("move listener still owns the closed satellite")
	}
}

type fakeFlyoutHandle struct {
	ops           []string
	width, height int
}

func (f *fakeFlyoutHandle) SetAnchor(mygo.Rectangle) { f.ops = append(f.ops, "anchor") }
func (f *fakeFlyoutHandle) Size() (int, int)         { return f.width, f.height }
func (f *fakeFlyoutHandle) SetSize(width, height int) {
	f.width, f.height = width, height
	f.ops = append(f.ops, "size")
}
func (f *fakeFlyoutHandle) Invalidate()   { f.ops = append(f.ops, "invalidate") }
func (f *fakeFlyoutHandle) ShowInactive() { f.ops = append(f.ops, "show") }
func (f *fakeFlyoutHandle) Hide()         { f.ops = append(f.ops, "hide") }
func (f *fakeFlyoutHandle) Destroy()      { f.ops = append(f.ops, "destroy") }

func TestQuickPanelSatelliteWindowsDPI(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows flyout placement")
	}
	const width, height = qpSatellitePreviewWidth, 356
	for _, percent := range []int{75, 100, 175} {
		t.Run(fmt.Sprint(percent), func(t *testing.T) {
			// Model WM_DPICHANGED scaling the already placed window a second time.
			f := &fakeFlyoutHandle{width: width * percent / 100, height: height * percent / 100}
			var host qpSatelliteHost
			sync := func() {
				host.sync(mygo.PlacementRight, mygo.Rectangle{Width: qpPanelWidth, Height: 30},
					width, height, false, func(mygo.Placement, mygo.Rectangle, int, int) qpFlyoutHandle { return f })
			}
			sync()
			if f.width != width || f.height != height {
				t.Fatalf("shown at %dx%d DIP, want %dx%d", f.width, f.height, width, height)
			}
			want := "invalidate,show"
			if percent != 100 {
				want = "size," + want
			}
			if got := strings.Join(f.ops, ","); got != want {
				t.Fatalf("first placement = %s, want %s", got, want)
			}
			f.ops = nil
			sync()
			if got := strings.Join(f.ops, ","); got != "invalidate" {
				t.Fatalf("unchanged placement = %s", got)
			}
			// A parent move can also change DPI mid-animation. Keep the current
			// frame, even when only one native dimension has drifted.
			host.height = 210
			f.ops = nil
			host.restoreVisibleSize()
			host.restoreVisibleSize()
			if f.width != width || f.height != host.height || strings.Join(f.ops, ",") != "size" {
				t.Fatalf("after move = %dx%d, ops %v", f.width, f.height, f.ops)
			}
			host.hide()
			f.width = 700
			f.ops = nil
			host.restoreVisibleSize()
			if len(f.ops) != 0 {
				t.Fatalf("hidden flyout changed on move: %v", f.ops)
			}
			sync()
			if f.width != width || f.height != height {
				t.Fatalf("reopened at %dx%d DIP", f.width, f.height)
			}
		})
	}
}

func TestQuickPanelActionMenuNavigationDoesNotOscillateOrRemapSatellite(t *testing.T) {
	p := newFixtureQuick(t, "light", "history")
	p.menu = "main"
	p.cursor = 0

	var host qpSatelliteHost
	fake := &fakeFlyoutHandle{}
	sync := func() {
		w, h := p.SatelliteSize()
		p.satelliteWidth, p.satelliteHeight = w, h
		b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
		p.satelliteAnchor = b
		host.sync(p.satellitePlacement(), b, w, h, true, func(mygo.Placement, mygo.Rectangle, int, int) qpFlyoutHandle {
			return fake
		})
	}
	p.onUpdate = sync

	// Initial open + first render measures real text metrics and settles size.
	sync()
	sat := ui.NewTesterWith(p.DrawSatellite, float32(p.satelliteWidth), float32(p.satelliteHeight), ui.TesterOptions{Dark: false})
	sat.Frame()
	if p.measureText != nil {
		t.Fatal("expected p.measureText to be nil outside render")
	}

	// Navigating inside the action menu runs outside render (p.measureText == nil).
	// It must reuse the cached measured size and never resize, re-anchor, hide, or reshow.
	fake.ops = nil
	for range 4 {
		p.navigate(true)
		sat.Frame()
	}
	for range 2 {
		p.navigate(false)
		sat.Frame()
	}

	var invalidates int
	for _, op := range fake.ops {
		if op == "invalidate" {
			invalidates++
			continue
		}
		t.Fatalf("unexpected flyout op %q during action menu navigation (all ops=%v)", op, fake.ops)
	}
	if invalidates == 0 {
		t.Fatal("expected at least one invalidate during action menu navigation")
	}
}

func TestQuickPanelWaylandStableSatelliteAvoidsRemapAcrossSelectionMoves(t *testing.T) {
	p := newFixtureQuick(t, "light", "history")
	p.stableSatellite = true
	p.entries = []qpEntry{
		{id: "short", title: "niri", text: "niri", kind: panelmodel.Text, source: "本机", age: "刚刚"},
		{id: "long", title: "long", text: strings.Repeat("line of preview text\n", 14), kind: panelmodel.Text, source: "本机", age: "刚刚"},
		{id: "code", title: "code", text: "func main() {\n\tprintln(\"hi\")\n}", kind: panelmodel.Code, source: "本机", age: "刚刚"},
		{id: "img", title: "shot.png", text: "shot.png", kind: panelmodel.Image, source: "本机", age: "刚刚"},
	}
	p.rows = append([]qpEntry(nil), p.entries...)
	p.previewID = "short"

	var host qpSatelliteHost
	fake := &fakeFlyoutHandle{}
	sync := func() {
		w, h := p.SatelliteSize()
		p.satelliteWidth, p.satelliteHeight = w, h
		b := p.satelliteAnchorBounds(qpPanelWidth, qpPanelHeight)
		p.satelliteAnchor = b
		host.sync(p.satellitePlacement(), b, w, h, true, func(mygo.Placement, mygo.Rectangle, int, int) qpFlyoutHandle {
			return fake
		})
	}
	sync()
	wantAnchor := mygo.Rectangle{X: 0, Y: 0, Width: qpPanelWidth, Height: qpPanelHeight}
	if host.placement != mygo.PlacementRightStart {
		t.Fatalf("Wayland satellite placement = %q, want %q", host.placement, mygo.PlacementRightStart)
	}
	if host.anchor != wantAnchor {
		t.Fatalf("Wayland satellite anchor = %+v, want %+v", host.anchor, wantAnchor)
	}
	if host.width != qpSatellitePreviewWidth || host.height != qpPanelHeight {
		t.Fatalf("Wayland satellite size = %dx%d, want %dx%d", host.width, host.height, qpSatellitePreviewWidth, qpPanelHeight)
	}

	// Moving across rows with different anchor Y and content lengths must not remap.
	fake.ops = nil
	for idx, id := range []string{"long", "code", "img", "short"} {
		p.anchor = ui.Rect{Y: float32(54 + idx*38), W: qpPanelWidth, H: 36}
		p.previewID = id
		sync()
	}
	for _, op := range fake.ops {
		if op != "invalidate" {
			t.Fatalf("unexpected Wayland flyout op %q across row selection moves (all ops=%v)", op, fake.ops)
		}
	}

	// Entering multi-select resizes once to the stable multi-select height, then
	// adding/removing items and cycling separators must never resize or remap.
	p.enterMultiSelect()
	sync()
	if host.width != qpSatellitePreviewWidth || host.height != qpSatelliteMaxHeight {
		t.Fatalf("Wayland multi-select satellite size = %dx%d, want %dx%d", host.width, host.height, qpSatellitePreviewWidth, qpSatelliteMaxHeight)
	}
	fake.ops = nil
	for _, e := range p.entries[:3] {
		p.toggleMultiSelect(e)
		sync()
	}
	p.cycleMergeSeparator()
	sync()
	p.toggleMultiSelect(p.entries[1])
	sync()
	for _, op := range fake.ops {
		if op != "invalidate" {
			t.Fatalf("unexpected Wayland flyout op %q during multi-select edits (all ops=%v)", op, fake.ops)
		}
	}
}

func TestQuickPanelSatelliteHostCoalescesAnchorAndSizeOnWayland(t *testing.T) {
	var host qpSatelliteHost
	fake := &fakeFlyoutHandle{}
	create := func(mygo.Placement, mygo.Rectangle, int, int) qpFlyoutHandle { return fake }

	host.sync(mygo.PlacementRight, mygo.Rectangle{X: 0, Y: 54, Width: 380, Height: 36}, 400, 120, true, create)
	fake.ops = nil

	// Changing both anchor and size while visible with coalesceHide=true hides once before updating both.
	host.sync(mygo.PlacementRight, mygo.Rectangle{X: 0, Y: 92, Width: 380, Height: 36}, 400, 260, true, create)
	want := []string{"hide", "anchor", "size", "invalidate", "show"}
	if len(fake.ops) != len(want) {
		t.Fatalf("coalesced ops = %v, want %v", fake.ops, want)
	}
	for i := range want {
		if fake.ops[i] != want[i] {
			t.Fatalf("coalesced ops = %v, want %v", fake.ops, want)
		}
	}
}
