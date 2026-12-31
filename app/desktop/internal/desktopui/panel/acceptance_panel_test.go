package panel

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"

	"github.com/egoist/mygo/ui"

	historyapp "github.com/uniclipboard/unic/app/desktop/internal/desktopapp/history"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/keycap"
	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
	"github.com/uniclipboard/unic/internal/desktopkeys"
)

// Failure inventory (written before implementation):
// - the compact panel inherits the desktop's title bar, filters or detail pane;
// - search steals navigation, accepts a suggestion implicitly or applies stale results;
// - Escape skips the suggestion/filter/close layers; empty Backspace edits plain text;
// - pasted filters duplicate, quoted prefixes become filters or completion loses surrounding runes;
// - multiple filters in a long locale hide the editor or push fixed actions outside the window;
// - an IME or typing Space selects a row or triggers paste, or an edit bypasses the debounce;
// - selection wraps, pointer hover changes keyboard selection, or preview races selection;
// - the satellite root paints an opaque rectangle behind the rounded preview;
// - menu replaces history, loses input focus, includes disabled rows or sends Escape to the history;
// - settings accept a collision, stale hints remain or disabled, replaced or partial chords still apply history;
// - paste modifiers, numbered rows and copy-with-selected-text run the wrong action;
// - double-click ignores the current preference, pastes twice or bypasses target checks;
// - selecting, Shift-clicking or toggling a multi-selection runs a double-click action;
// - image navigation uses list geometry or numbering ignores the visible grid page;
// - preview limits mark readable text lost, lost payloads paste, or deletion removes the wrong row;
// - lock, empty and disconnected views expose unavailable actions;
// - an empty panel shows a fixed opening shortcut after adding or clearing a hold;
// - fixtures call real clipboard, host, network or persistence APIs.
// These scenarios drive the complete mygo views. They do not launch a native window.
func scenarioQuickPanel(t *testing.T) {
	receipt := map[string]any{"reference": quickPanelReference, "native_window_acceptance": "NOT RUN", "scenarios": []string{}}
	record := func(s string) { receipt["scenarios"] = append(receipt["scenarios"].([]string), s) }
	defer func() {
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Error(err)
				return
			}
			receipt["passed"] = !t.Failed()
			b, err := json.MarshalIndent(receipt, "", "  ")
			if err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(filepath.Join(dir, "quick-panel-e2e.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	create := func(t *testing.T) (*View, *ui.Tester, *stubQuickPanelClipboard) {
		p, clipboard := newFixtureQuickWithClipboard(t, "dark", "history")
		return p, ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true}), clipboard
	}
	click := func(tt *ui.Tester, name string) {
		t.Helper()
		if err := tt.Click(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("custom-shortcuts", func(t *testing.T) {
		// The Settings scenario records and reopens this sequence through the service.
		keys := map[string][]string{desktopkeys.PanelCopy: {"mod+j mod+c"}}
		keys["quickPanel.preview"] = []string{}
		keys["quickPanel.next"] = []string{"f6"}
		keys["quickPanel.select"] = []string{"alt+m"}
		keys["quickPanel.result1"] = []string{"mod+g"}
		data := fixtures.Desktop("dark")
		data.Config.Desktop.Shortcuts = keys
		p := &View{theme: "dark", visible: true, hovered: -1, keyboard: true}
		clipboard := openFixtureQuick(t, p, "history", data)
		panel := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
		panel.Key(ui.Ctrl, ui.KeySpace)
		panel.Key(0, ui.KeyDown)
		panel.Key(ui.Cmd, ui.KeyC)
		panel.Key(ui.Cmd, ui.Key1)
		if p.selected != 0 || p.expanded || !p.visible || p.live.system.IsBusy() {
			t.Fatal("a disabled or replaced shortcut still ran")
		}
		panel.Key(0, ui.KeyF6)
		if p.selected != 1 {
			t.Fatal("custom navigation did not move selection")
		}
		panel.Key(ui.Alt, ui.KeyM)
		if !p.inMultiSelect() {
			t.Fatal("alternate multi-select shortcut was ignored")
		}
		panel.Key(0, ui.KeyEscape)
		panel.Key(0, ui.KeyEscape)
		if p.inMultiSelect() || !p.visible {
			t.Fatal("multi-select dismissal changed")
		}
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			proof.SavePNG(t, filepath.Join(dir, "view-shortcut-panel.png"), panel.Image())
		}
		if runtime.GOOS == "darwin" {
			if !panel.HasExactText("⌘G") || panel.HasExactText("⌘1") {
				t.Fatal("missing remapped shortcut before Command")
			}
			panel.HoldModifiers(ui.Cmd)
			if !panel.HasExactText("⌘G") || panel.HasExactText("⌘1") {
				t.Fatal("result hint ignored custom Command+G")
			}
			if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
				proof.SavePNG(t, filepath.Join(dir, "result-remapped.png"), panel.Image())
			}
			panel.HoldModifiers(0)
		}
		panel.Key(ui.Cmd, ui.KeyK)
		width, height := p.SatelliteSize()
		menu := ui.NewTesterWith(p.DrawSatellite, float32(width), float32(height), ui.TesterOptions{Dark: true})
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			proof.SavePNG(t, filepath.Join(dir, "view-shortcut-menu.png"), menu.Image())
		}
		if runtime.GOOS == "darwin" {
			texts := menu.Texts()
			at := slices.Index(texts, "J")
			if at < 1 || at+4 > len(texts) || !slices.Equal(texts[at-1:at+4], []string{"⌘", "J", "→", "⌘", "C"}) {
				t.Fatalf("expected separate keys in both copy strokes: %q", texts)
			}
		} else if !slices.Contains(menu.Texts(), keycap.Bindings(keys["quickPanel.copy"])) {
			t.Fatal("copy hint does not show recorded sequence")
		}
		panel.Key(0, ui.KeyEscape)
		want := p.active().id
		panel.Key(ui.Cmd, ui.KeyJ)
		if p.live.system.IsBusy() || !p.visible {
			t.Fatal("sequence prefix applied history")
		}
		panel.Key(ui.Cmd, ui.KeyC)
		waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
		if applied, _ := fixtureClipboardResult(clipboard); applied != want || p.visible || p.live.system.(*quickpanel.Controller).Sent {
			t.Fatal("custom copy did not apply exactly the selected item without paste")
		}
		// A saved panel binding can already occupy a newly exposed default.
		legacy := &View{theme: "light", visible: true, hovered: -1, keyboard: true}
		data = fixtures.Desktop("light")
		data.Config.Desktop.Shortcuts = map[string][]string{desktopkeys.PanelActions: {"ctrl+space"}}
		openFixtureQuick(t, legacy, "history", data)
		view := ui.NewTester(legacy.Draw, qpPanelWidth, qpPanelHeight)
		view.Key(ui.Ctrl, ui.KeySpace)
		wantPreview := "Alt+Space"
		if runtime.GOOS == "darwin" {
			wantPreview = "⌥+Space"
		}
		if got := legacy.hint("quickPanel.preview"); legacy.menu != "main" || got != wantPreview {
			t.Fatalf("existing binding opened menu %q with preview hint %q, want main and %q", legacy.menu, got, wantPreview)
		}
		record("custom-shortcuts")
	})
	t.Run("geometry-and-preview", func(t *testing.T) {
		p, tt, _ := create(t)
		receipt["initial_accessibility"] = tt.AccessAll()
		search, ok := tt.AccessByRole(ui.RoleTextField, "搜索快捷面板")
		if !ok {
			t.Fatal("search missing")
		}
		if search.Bounds.Y < 0 || search.Bounds.Y+search.Bounds.H > qpSearchRowHeight {
			t.Fatal("header geometry differs")
		}
		row, ok := tt.AccessByRole(ui.RoleButton, "历史：周一产品讨论")
		if !ok || row.Bounds.H != 30 {
			t.Fatalf("row geometry: %+v", row)
		}
		if p.previewID != "" {
			t.Fatal("preview opened before 500 ms")
		}
		tt.Advance(510 * time.Millisecond)
		if p.previewID != p.rows[0].id {
			t.Fatal("first preview missing")
		}
		width, height := p.SatelliteSize()
		preview := ui.NewTesterWith(p.DrawSatellite, float32(width), float32(height), ui.TesterOptions{Dark: true}).Image()
		bounds := preview.Bounds()
		cornerAlpha := [4]uint32{}
		_, _, _, cornerAlpha[0] = preview.At(bounds.Min.X, bounds.Min.Y).RGBA()
		_, _, _, cornerAlpha[1] = preview.At(bounds.Max.X-1, bounds.Min.Y).RGBA()
		_, _, _, cornerAlpha[2] = preview.At(bounds.Max.X-1, bounds.Max.Y-1).RGBA()
		_, _, _, cornerAlpha[3] = preview.At(bounds.Min.X, bounds.Max.Y-1).RGBA()
		_, _, _, centerAlpha := preview.At(bounds.Min.X+bounds.Dx()/2, bounds.Min.Y+bounds.Dy()/2).RGBA()
		receipt["satellite_corner_alpha"] = cornerAlpha
		receipt["satellite_center_alpha"] = centerAlpha
		if cornerAlpha != ([4]uint32{}) || centerAlpha != 0xffff {
			t.Fatalf("expected transparent satellite corners and an opaque center, got %v and %d", cornerAlpha, centerAlpha)
		}
		tt.Key(0, ui.KeyDown)
		if p.selected != 1 {
			t.Fatal("down did not move selection")
		}
		tt.Advance(125 * time.Millisecond)
		if p.previewID != p.rows[1].id {
			t.Fatal("preview did not follow selection")
		}
		tt.Key(0, ui.KeyUp)
		tt.Key(0, ui.KeyUp)
		if p.selected != 0 {
			t.Fatal("list selection wrapped")
		}
		record("geometry-and-preview")
	})
	t.Run("search-suggestions-and-escape", func(t *testing.T) {
		p, tt, _ := create(t)
		tt.Type("/图片")
		if p.search().KindLabel() != "" {
			t.Fatal("typing accepted suggestion")
		}
		tt.Key(0, ui.KeyTab)
		if p.search().KindLabel() != "图片" || p.search().Buffer != "" {
			t.Fatal("Tab did not accept image suggestion")
		}
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return len(p.rows) >= 10 })
		tt.Key(0, ui.KeyRight)
		tt.Key(0, ui.KeyDown)
		if p.selected != 4 {
			t.Fatalf("grid selected %d", p.selected)
		}
		tt.Key(0, ui.KeyEscape)
		if p.search().KindLabel() != "" || !p.visible {
			t.Fatal("Escape did not clear filters first")
		}
		tt.Key(0, ui.KeyEscape)
		if p.visible {
			t.Fatal("empty Escape did not close")
		}
		record("search-suggestions-and-escape")
	})
	t.Run("tag-suggestion-highlight", func(t *testing.T) {
		for _, theme := range []string{"dark", "light"} {
			t.Run(theme, func(t *testing.T) {
				dark := theme == "dark"
				p := newFixtureQuick(t, theme, "history")
				tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: dark})
				tt.Type("#")
				options := p.Suggestions()
				if len(options) < 2 || options[1].Dimension != "tag" {
					t.Fatal("expected a favorite suggestion followed by a tag suggestion")
				}
				// Suggestions live in their own upward flyout and must not squeeze the history list.
				if _, ok := tt.AccessByRole(ui.RoleButton, p.tr("建议：")+p.filterLabel(options[0])); ok {
					t.Fatal("suggestion rendered inline inside history panel instead of independent flyout")
				}
				sw, sh := p.suggestionFlyoutSize()
				if sw != qpSuggestFlyoutWidth || sh <= 0 {
					t.Fatalf("unexpected suggestion flyout size %dx%d", sw, sh)
				}
				flyout := ui.NewTesterWith(p.suggestView, float32(sw), float32(sh), ui.TesterOptions{Dark: dark})
				assertHighlight := func(t *testing.T, active int) {
					flyout.Frame()
					proof.Capture(t, flyout)
					img := flyout.Image()
					var rowY [2]float32
					for i, option := range options[:2] {
						label := p.tr("建议：") + p.filterLabel(option)
						row, ok := flyout.AccessByRole(ui.RoleButton, label)
						if !ok {
							t.Fatalf("missing suggestion %q", label)
						}
						rowY[i] = row.Bounds.Y
						token := "background-primary-default"
						if i == active {
							token = "accent-600"
						}
						c := p.colors.Color(dark, token)
						want := color.RGBA{R: c.R, G: c.G, B: c.B, A: c.A}
						got := img.RGBAAt(int(row.Bounds.X)+4, int(row.Bounds.Y+row.Bounds.H/2))
						if got != want {
							t.Errorf("suggestion %q fill = %v, want %v (%s)", label, got, want, token)
						}
					}
					if rowY[0] <= rowY[1] {
						t.Errorf("expected bottom-up order (option 0 closer to input): row0.Y=%.1f row1.Y=%.1f", rowY[0], rowY[1])
					}
				}
				if !t.Run("initial", func(t *testing.T) { assertHighlight(t, 0) }) {
					return
				}
				tt.Key(0, ui.KeyUp)
				t.Run("after-up", func(t *testing.T) { assertHighlight(t, 1) })
				tt.Key(0, ui.KeyEnter)
				if len(p.filterChips()) != 1 || p.filterChips()[0].Value != options[1].Value {
					t.Fatal("Enter did not accept the highlighted tag")
				}
			})
		}
		record("tag-suggestion-highlight")
	})
	t.Run("search-controls-at-panel-width", func(t *testing.T) {
		for _, locale := range []string{"zh-CN", "ru"} {
			p := localizedHistoryPanel(t, "dark", locale)
			tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
			t.Cleanup(tt.Close)
			tt.Type("/image /text #工作 on:last_30d Hi 你好")
			tt.Advance(310 * time.Millisecond)
			proof.WaitView(t, tt, func() bool { return !p.live.binding.Browse.Loading && p.queryDue.IsZero() })
			if p.live.binding.Browse.CurrentLanguage() != locale || len(p.filterChips()) != 4 {
				t.Fatalf("%s: expected four filters in the selected language", locale)
			}
			if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
				proof.SavePNG(t, filepath.Join(dir, "filters-"+locale+".png"), tt.Image())
			}
			input, ok := tt.AccessByRole(ui.RoleTextField, p.tr("搜索快捷面板"))
			if !ok || input.Bounds.W < 60 {
				t.Errorf("%s: search field too narrow with four filters (width %.0f)", locale, input.Bounds.W)
			}
			for _, label := range []string{"切换类型", "仅看已收藏", "清空"} {
				button, ok := tt.AccessByRole(ui.RoleButton, p.tr(label))
				if !ok || button.Bounds.W <= 0 || button.Bounds.X+button.Bounds.W > qpPanelWidth {
					t.Errorf("%s: search action outside panel (x %.0f width %.0f)", locale, button.Bounds.X, button.Bounds.W)
				}
			}
		}
		record("search-controls-at-panel-width")
	})
	t.Run("shared-search-editor", func(t *testing.T) {
		p, tt, _ := create(t)
		tt.Type("/image /text /image #工作 #工作 ")
		tt.Advance(310 * time.Millisecond)
		q := p.live.binding.Browse.Query()
		if len(q.Types) != 2 || q.Types[0] != "image" || q.Types[1] != "text" || !slices.Equal(q.Tags, []string{"工作"}) || len(q.TextTerms) != 0 {
			t.Fatal("pasted filters were not committed once each in input order")
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Advance(310 * time.Millisecond)
		q = p.live.binding.Browse.Query()
		if len(q.Types) != 2 || len(q.Tags) != 0 {
			t.Fatal("Backspace must remove just the last panel filter")
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Advance(310 * time.Millisecond)
		q = p.live.binding.Browse.Query()
		if len(q.Types) != 1 || q.Types[0] != "image" {
			t.Fatal("removing one type must keep the other")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Type("好🙂 /ima 后")
		tt.Key(0, ui.KeyLeft)
		tt.Key(0, ui.KeyLeft)
		tt.Key(0, ui.KeyTab)
		tt.Type("X")
		tt.Advance(310 * time.Millisecond)
		q = p.live.binding.Browse.Query()
		if len(q.Types) != 1 || q.Types[0] != "image" || !slices.Equal(q.TextTerms, []string{"好🙂", "X", "后"}) {
			t.Fatal("completion in the middle must preserve surrounding runes and restore the caret")
		}
		tt.Key(0, ui.KeyEscape)
		tt.Compose("ni", 2)
		tt.Key(0, ui.KeySpace)
		tt.Type("你好")
		tt.Key(0, ui.KeySpace)
		tt.Type(" Hi \"/image\" @missing /tmp/file")
		if p.inMultiSelect() || !p.visible || p.composing || p.queryDue.IsZero() {
			t.Fatal("IME or typing Space intercepted a query or skipped debounce")
		}
		tt.Advance(310 * time.Millisecond)
		q = p.live.binding.Browse.Query()
		if !slices.Equal(q.TextTerms, []string{"你好", "Hi", "/image", "@missing", "/tmp/file"}) || len(q.Types)+len(q.Sources) != 0 {
			t.Fatal("quoted and unknown prefixes must remain searchable text")
		}
		record("shared-search-editor")
	})
	t.Run("literal-search-and-backspace", func(t *testing.T) {
		p, tt, _ := create(t)
		tt.Type("#工作")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		if len(p.filterChips()) != 1 {
			t.Fatal("tag not accepted")
		}
		tt.Key(0, ui.KeyBackspace)
		tt.Advance(310 * time.Millisecond)
		if len(p.filterChips()) != 0 {
			t.Fatal("empty Backspace did not remove chip")
		}
		tt.Type("does-not-exist")
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool {
			_, empty := tt.AccessByRole(ui.RoleHeading, "没有匹配“does-not-exist”的内容")
			return empty && len(p.rows) == 0
		})
		tt.Key(0, ui.KeyEscape)
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return p.search().Buffer == "" && len(p.rows) > 0 && p.visible })
		record("literal-search-and-backspace")
	})
	t.Run("action-menu", func(t *testing.T) {
		p, tt, _ := create(t)
		tt.Key(ui.Cmd, ui.KeyK)
		if p.menu != "main" {
			t.Fatal("menu missing")
		}
		satellite := ui.NewTesterWith(p.DrawSatellite, qpPanelWidth, 400, ui.TesterOptions{Dark: true})
		proof.Capture(t, satellite)
		receipt["actions_accessibility"] = satellite.AccessAll()
		cursor := p.cursor
		tt.Key(0, ui.KeyDown)
		if p.cursor == cursor || !p.actions()[p.cursor].enabled {
			t.Fatal("Down did not select the next enabled action")
		}
		tt.Key(0, ui.KeyUp)
		if p.cursor != cursor {
			t.Fatal("Up did not return to the previous enabled action")
		}
		tt.Key(0, ui.KeyEscape)
		if p.menu != "" || !p.visible {
			t.Fatal("Escape closed history")
		}
		tt.Key(ui.Cmd, ui.KeyK)
		satellite.Frame()
		click(satellite, "收藏")
		waitFixtureQuick(t, p, func() bool {
			e := p.active()
			return e != nil && e.favorite
		})
		record("action-menu")
	})
	openWithAction := func(t *testing.T, action string) (*View, *ui.Tester, *stubQuickPanelClipboard) {
		t.Helper()
		data := fixtures.Desktop("dark")
		data.Config.Desktop.QuickPanelDoubleClick = action
		p := &View{theme: "dark", visible: true, hovered: -1, keyboard: true}
		clipboard := openFixtureQuick(t, p, "history", data)
		return p, ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true}), clipboard
	}
	checkDoubleClick := func(t *testing.T, action string, paste, reopen bool) {
		t.Helper()
		for _, label := range []string{"历史：", "图片："} {
			p, tt, clipboard := openWithAction(t, action)
			if label == "图片：" {
				tt.Type("/图片")
				tt.Key(0, ui.KeyTab)
				tt.Advance(310 * time.Millisecond)
				proof.WaitView(t, tt, func() bool { return p.search().KindLabel() == "图片" && len(p.rows) >= 2 })
			}
			entry := p.rows[1]
			row, ok := tt.AccessByRole(ui.RoleButton, label+entry.title)
			if !ok {
				t.Fatalf("%s missing second result", label)
			}
			point := row.Bounds.Center()
			if label == "图片：" {
				first, ok := tt.AccessByRole(ui.RoleButton, label+p.rows[0].title)
				if !ok {
					t.Fatal("missing first image")
				}
				tt.ClickCount(first.Bounds.Center(), 1)
				tt.ClickCount(point, 1)
				tt.Advance(time.Second)
			}
			tt.ClickCount(point, 1)
			if p.selected != 1 || !p.visible || p.live.system.IsBusy() || p.live.system.(*quickpanel.Controller).Sent {
				t.Fatalf("%s single click should only select", label)
			}
			tt.PressButton(point, 0, 2)
			// A source app update can arrive while the second press is held.
			for i := range p.live.binding.Browse.Rows {
				if p.live.binding.Browse.Rows[i].ID == entry.id {
					p.live.binding.Browse.Rows[i].SourceAppName = "Fixture Editor"
				}
			}
			p.live.binding.Browse.ContentRevision++
			p.update()
			tt.Frame()
			if p.rows[1].sourceAppName != "Fixture Editor" {
				t.Fatal("source app refresh did not reach the pressed result")
			}
			tt.ReleaseButton(point, 0)
			waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
			if id, plain := fixtureClipboardResult(clipboard); id != entry.id || plain || len(clipboard.applied) != 1 || p.visible != reopen || p.live.system.(*quickpanel.Controller).Sent != paste {
				t.Fatalf("%s double click action %q failed (same=%t plain=%t writes=%d visible=%t sent=%t selected=%d)", label, action, id == entry.id, plain, len(clipboard.applied), p.visible, p.live.system.(*quickpanel.Controller).Sent, p.selected)
			}
		}
	}
	t.Run("double-click-copy", func(t *testing.T) {
		checkDoubleClick(t, "", false, false)
		checkDoubleClick(t, "copy", false, false)
		record("double-click-copy")
	})
	t.Run("double-click-paste", func(t *testing.T) {
		checkDoubleClick(t, "paste", true, false)
		checkDoubleClick(t, "paste_reopen", true, true)
		record("double-click-paste")
	})
	t.Run("double-click-guards", func(t *testing.T) {
		for _, mode := range []string{"no-target", "shift", "multi"} {
			p, tt, clipboard := openWithAction(t, "paste_reopen")
			entry := p.rows[0]
			row, ok := tt.AccessByRole(ui.RoleButton, "历史："+entry.title)
			if !ok {
				t.Fatal("missing first history result")
			}
			point := row.Bounds.Center()
			switch mode {
			case "no-target":
				p.live.system.(*quickpanel.Controller).CanPaste = false
				tt.ClickCount(point, 1)
				tt.ClickCount(point, 2)
				// An open panel must resolve the active Copy only preference before rejecting the target.
				waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
			case "shift":
				tt.Press(point, ui.Shift)
				tt.Release(point)
				waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
				if id, plain := fixtureClipboardResult(clipboard); id != entry.id || !plain || len(clipboard.applied) != 1 || !p.live.system.(*quickpanel.Controller).Sent || p.visible {
					t.Fatal("Shift-click did not paste plain text once and close")
				}
				continue
			case "multi":
				tt.Key(ui.Shift, ui.KeySpace)
				if !slices.Equal(p.queue.IDs(), []string{entry.id}) {
					t.Fatal("failed to select the first result")
				}
				tt.ClickCount(point, 2)
				if !p.inMultiSelect() || len(p.queue.IDs()) != 0 {
					t.Fatal("double-click did not toggle the multi-selection")
				}
			}
			if !p.visible || p.live.system.IsBusy() || p.live.system.(*quickpanel.Controller).Sent || len(clipboard.applied) != 0 {
				t.Fatalf("%s unexpectedly applied a result or closed the panel", mode)
			}
		}
		record("double-click-guards")
	})
	t.Run("restore-modifiers-and-numbering", func(t *testing.T) {
		for _, item := range []struct {
			mods        ui.Modifiers
			plain, keep bool
		}{{0, false, false}, {ui.Shift, true, false}, {ui.Cmd, false, true}} {
			p, tt, clipboard := create(t)
			tt.Key(item.mods, ui.KeyEnter)
			waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
			if id, plain := fixtureClipboardResult(clipboard); id == "" || plain != item.plain || p.visible != item.keep {
				t.Fatalf("restore mismatch: id=%q plain=%v visible=%v", id, plain, p.visible)
			}
		}
		p, tt, clipboard := create(t)
		id := p.rows[8].id
		tt.Key(ui.Cmd, ui.Key9)
		waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
		if applied, _ := fixtureClipboardResult(clipboard); applied != id {
			t.Fatal("numbered restore mismatch")
		}
		receipt["numbered_restore_id"] = id
		record("restore-modifiers-and-numbering")
	})
	t.Run("text-over-preview-limit", func(t *testing.T) {
		p := &View{queue: fixtureQueue(), theme: "dark", visible: true, hovered: -1, keyboard: true}
		p.entries = []qpEntry{{id: "large", title: "large.mp4", text: strings.Repeat("x", 1<<20+1), kind: panelmodel.Text}}
		clipboard := bindFixtureQuick(t, p)
		tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
		proof.WaitView(t, tt, func() bool {
			return len(p.rows) == 1 && p.live.binding.Browse.Details.(*historyapp.Details).Content["large"].Problem != history.ContentOK
		})
		if p.rows[0].lost {
			t.Fatal("preview limit marked readable text lost")
		}
		tt.Key(0, ui.KeyEnter)
		waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
		if id, _ := fixtureClipboardResult(clipboard); id != "large" || p.visible || len(clipboard.applied) != 1 {
			t.Fatal("text over the preview limit must paste once and dismiss the panel")
		}
		record("text-over-preview-limit")
	})
	t.Run("lost-delete-and-hover", func(t *testing.T) {
		p, tt, clipboard := create(t)
		tt.Type("丢失的文件")
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return len(p.rows) == 1 && p.rows[0].id == "lost" && p.rows[0].lost })
		tt.Key(0, ui.KeyEnter)
		waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
		if applied, _ := fixtureClipboardResult(clipboard); applied != "" || !p.visible {
			t.Fatal("lost payload restored")
		}
		tt.Frame()
		if p.live.system.FailureMessage() == "" {
			t.Fatal("missing controller failure for unavailable history content")
		}
		if alert, ok := tt.AccessByRole(ui.RoleAlert, ""); ok {
			t.Fatalf("Quick Panel must not render inline error alert: %+v", alert)
		}
		tt.Key(ui.Cmd, ui.KeyK)
		satellite := ui.NewTesterWith(p.DrawSatellite, qpPanelWidth, 400, ui.TesterOptions{Dark: true})
		click(satellite, "删除")
		proof.WaitView(t, tt, func() bool { return !p.live.binding.Busy && len(p.rows) == 0 })
		p, tt, _ = create(t)
		row, _ := tt.AccessByRole(ui.RoleButton, "历史：HTTP 服务示例")
		tt.MoveTo(ui.Point{X: row.Bounds.X + 20, Y: row.Bounds.Y + 15})
		tt.Advance(510 * time.Millisecond)
		if p.selected != 0 || p.previewID != "code" {
			t.Fatalf("hover changed keyboard selection or did not preview: %d %s", p.selected, p.previewID)
		}
		tt.Key(0, ui.KeyDown)
		tt.Advance(125 * time.Millisecond)
		if p.selected != 1 || p.previewID != "code" {
			t.Fatal("keyboard did not retake preview")
		}
		record("lost-delete-and-hover")
	})
	t.Run("delete-selection", func(t *testing.T) {
		p := &View{queue: fixtureQueue(), theme: "dark", visible: true, hovered: -1, keyboard: true}
		for _, id := range []string{"first", "second", "third", "fourth", "fifth"} {
			p.entries = append(p.entries, qpEntry{id: id, title: id, text: id, kind: panelmodel.Text})
		}
		bindFixtureQuick(t, p)
		tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: true})
		command := ui.Cmd
		if runtime.GOOS != "darwin" {
			command = ui.Ctrl
		}
		assertSelected := func(want string) {
			t.Helper()
			if active := p.active(); active == nil || active.id != want || p.rows[p.selected].id != want {
				t.Fatalf("selected index %d, active %v; want %s", p.selected, active, want)
			}
			row, ok := tt.AccessByRole(ui.RoleButton, "历史："+want)
			if !ok {
				t.Fatalf("selected row %s is missing", want)
			}
			accent := p.colors.Color(true, "accent-500")
			fill := tt.Image().RGBAAt(int(row.Bounds.X)+4, int(row.Bounds.Y+row.Bounds.H/2))
			if fill != (color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: accent.A}) {
				t.Fatalf("selected row %s has fill %v, want accent-500", want, fill)
			}
		}
		deleteRow := func(id string) {
			t.Helper()
			count := len(p.rows)
			tt.Key(command|ui.Shift, ui.KeyBackspace)
			proof.WaitView(t, tt, func() bool { return !p.live.binding.Busy && len(p.rows) == count-1 })
			if slices.ContainsFunc(p.rows, func(row qpEntry) bool { return row.id == id }) {
				t.Fatalf("deleted row %s still exists", id)
			}
		}

		tt.Key(0, ui.KeyDown)
		assertSelected("second")
		deleteRow("second")
		assertSelected("third")
		proof.Capture(t, tt)
		tt.Key(0, ui.KeyDown)
		assertSelected("fourth")
		tt.Key(0, ui.KeyUp)
		assertSelected("third")

		row, ok := tt.AccessByRole(ui.RoleButton, "历史：fifth")
		if !ok {
			t.Fatal("row to hover is missing")
		}
		tt.MoveTo(ui.Point{X: row.Bounds.X + 20, Y: row.Bounds.Y + row.Bounds.H/2})
		if active := p.active(); active == nil || active.id != "fifth" {
			t.Fatal("hover did not activate the last row")
		}
		deleteRow("fifth")
		assertSelected("fourth")
		deleteRow("fourth")
		assertSelected("third")
		deleteRow("third")
		assertSelected("first")
		deleteRow("first")
		if p.active() != nil {
			t.Fatal("empty panel still has an active row")
		}
		record("delete-selection")
	})
	// Browsing must not invoke either clipboard apply path, including after
	// delayed preview work completes or the panel reopens.
	t.Run("image-echo-browse-only", func(t *testing.T) {
		p, tt, clipboard := create(t)
		t.Cleanup(tt.Close)
		for cycle := range 3 {
			if cycle > 0 {
				click(tt, "重新唤起")
				proof.WaitView(t, tt, func() bool { return p.visible && len(p.rows) > 0 })
			}
			tt.Type("/图片")
			tt.Key(0, ui.KeyTab)
			tt.Advance(310 * time.Millisecond)
			proof.WaitView(t, tt, func() bool { return p.search().KindLabel() == "图片" && len(p.rows) >= 10 })
			top := p.gridTop
			tt.Scroll(ui.Point{X: 180, Y: 150}, 0, 30)
			tt.Advance(550 * time.Millisecond)
			if p.gridTop == top {
				t.Fatal("image grid did not scroll")
			}
			proof.Capture(t, tt)
			tt.Key(0, ui.KeyEscape)
			tt.Advance(310 * time.Millisecond)
			tt.Key(0, ui.KeyEscape)
			tt.Advance(600 * time.Millisecond)
			if id, _ := fixtureClipboardResult(clipboard); id != "" || p.visible || p.live.system.IsBusy() {
				t.Fatalf("browse cycle %d applied a row or did not close", cycle+1)
			}
		}
		record("image-echo-browse-only")
	})
	t.Run("grid-scroll-and-satellite-image", func(t *testing.T) {
		p, tt, clipboard := create(t)
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return p.search().KindLabel() == "图片" && len(p.rows) >= 10 })
		tt.Scroll(ui.Point{X: 180, Y: 150}, 0, 30)
		if p.gridTop != 1 {
			t.Fatalf("grid wheel page: %d", p.gridTop)
		}
		tt.Key(ui.Cmd, ui.Key1)
		waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
		if applied, _ := fixtureClipboardResult(clipboard); applied != p.rows[3].id {
			t.Fatal("grid number ignored visible page")
		}
		p, tt, _ = create(t)
		tt.Type("/图片")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return p.active() != nil && p.quickImageAvailable(*p.active()) })
		tt.Advance(510 * time.Millisecond)
		satellite := ui.NewTesterWith(p.DrawSatellite, float32(400), float32(300), ui.TesterOptions{Dark: true})
		proof.Capture(t, satellite)
		satellite.MoveTo(ui.Point{X: 200, Y: 150})
		satellite.Advance(150 * time.Millisecond)
		click(satellite, "原始尺寸")
		if !p.actualSize {
			t.Fatal("image zoom did not toggle")
		}
		tt.Frame()
		satellite.Frame()
		click(satellite, "完整显示")
		if p.actualSize {
			t.Fatal("image fit did not restore")
		}
		record("grid-scroll-and-satellite-image")
	})
	t.Run("multiple-types-and-relaxation", func(t *testing.T) {
		p, tt, _ := create(t)
		tt.Type("/文本")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		tt.Type("/文件")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool {
			return slices.ContainsFunc(p.rows, func(e qpEntry) bool { return e.kind == panelmodel.Text }) &&
				slices.ContainsFunc(p.rows, func(e qpEntry) bool { return e.kind == panelmodel.File })
		})
		tt.Key(0, ui.KeyEscape)
		tt.Advance(310 * time.Millisecond)
		tt.Type("/图片")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		tt.Type("#工作")
		tt.Key(0, ui.KeyTab)
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return len(p.rows) == 0 && len(p.Relaxations()) > 0 })
		tt.Key(0, ui.KeyEnter)
		tt.Advance(310 * time.Millisecond)
		proof.WaitView(t, tt, func() bool { return len(p.rows) > 0 })
		record("multiple-types-and-relaxation")
	})
	t.Run("copy-query-selection", func(t *testing.T) {
		_, tt, clipboard := create(t)
		tt.Type("周一")
		tt.Advance(310 * time.Millisecond)
		tt.Key(ui.Cmd, ui.KeyA)
		tt.Key(ui.Cmd, ui.KeyC)
		if applied, _ := fixtureClipboardResult(clipboard); applied != "" || tt.Clipboard() != "周一" {
			t.Fatal("copying selected query restored an entry or lost selection")
		}
		record("copy-query-selection")
	})
	t.Run("themes-and-platform-modifiers", func(t *testing.T) {
		for _, skin := range []string{"boardui"} {
			for _, theme := range []string{"light", "dark"} {
				p, clipboard := newFixtureQuickWithClipboard(t, theme, "history")
				tt := ui.NewTesterWith(p.Draw, qpPanelWidth, qpPanelHeight, ui.TesterOptions{Dark: theme == "dark"})
				proof.Capture(t, tt)
				if _, ok := tt.AccessByRole(ui.RoleTextField, "搜索快捷面板"); !ok {
					t.Fatal("search missing")
				}
				command := ui.Cmd
				if runtime.GOOS != "darwin" {
					command = ui.Ctrl
				}
				click(tt, "操作")
				tt.Key(0, ui.KeyDown)
				if p.menu != "main" || p.cursor != 1 {
					t.Fatal("footer menu did not retain keyboard navigation")
				}
				tt.Key(0, ui.KeyEscape)
				tt.Key(command, ui.KeyEnter)
				waitFixtureQuick(t, p, func() bool { return !p.live.system.IsBusy() })
				if applied, _ := fixtureClipboardResult(clipboard); applied == "" || !p.visible {
					t.Fatalf("platform shortcut mismatch: %s/%s", skin, theme)
				}
			}
		}
		record("themes-and-platform-modifiers")
	})
	t.Run("empty-opening-shortcuts", func(t *testing.T) {
		wantChord, ctrl := "Ctrl+Alt+V", "Ctrl"
		if runtime.GOOS == "darwin" {
			wantChord, ctrl = "⌃+⌥+V", "⌃"
		}
		for _, tc := range []struct {
			keys []string
			want string
		}{
			{nil, wantChord},
			{[]string{"hold:ctrl:500ms"}, "长按 " + ctrl + " 0.5 秒"},
			{[]string{"hold:ctrl:2s"}, "长按 " + ctrl + " 2 秒"},
			{[]string{"ctrl+alt+v", "hold:shift:750ms"}, wantChord + " / 长按 Shift 0.75 秒"},
			{[]string{}, ""},
		} {
			data := fixtures.Desktop("light")
			data.Config.Desktop.QuickPanelShortcut = "Ctrl+Alt+V"
			if tc.keys != nil {
				data.Config.Desktop.Shortcuts = map[string][]string{desktopkeys.TogglePanel: tc.keys}
			}
			p := &View{theme: "light", visible: true, hovered: -1, keyboard: true}
			openFixtureQuick(t, p, "empty", data)
			tt := ui.NewTester(p.Draw, qpPanelWidth, qpPanelHeight)
			shown := tt.HasExactText("随时唤起  " + tc.want)
			if runtime.GOOS == "darwin" && tc.want != "" {
				shown = tt.HasExactText("随时唤起") && p.hint(desktopkeys.TogglePanel) == tc.want
				if strings.Contains(tc.want, "⌥") {
					shown = shown && tt.HasExactText("⌃") && tt.HasExactText("⌥") && tt.HasExactText("V")
				}
			}
			if tc.want == "" && tt.HasText("随时唤起") || tc.want != "" && !shown {
				t.Fatalf("unexpected empty panel shortcuts for %v: %v", tc.keys, tt.Texts())
			}
			proof.Capture(t, tt)
		}
		record("empty-opening-shortcuts")
	})
	t.Run("disconnected-empty", func(t *testing.T) {
		for _, mode := range []string{"disconnected", "empty"} {
			p := newFixtureQuick(t, "light", mode)
			tt := ui.NewTester(p.Draw, qpPanelWidth, qpPanelHeight)
			proof.Capture(t, tt)
			tt.Key(ui.Cmd, ui.KeyK)
			if p.menu != "" {
				t.Fatal("unavailable menu opened")
			}
			if mode == "disconnected" && p.live.binding.Browse.Problem == "" {
				t.Fatal("disconnected service did not reach the view")
			}
			host := newFixtureQuick(t, "light", mode)
			var command string
			host.live.root = func(action string) { command = action }
			hostView := ui.NewTester(host.Draw, qpPanelWidth, qpPanelHeight)
			proof.Capture(t, hostView)
			hostView.Key(ui.Cmd|ui.Shift, ui.KeyO)
			if command != "main" || host.visible {
				t.Fatal("host command unavailable without a selected entry")
			}

		}
		record("disconnected-empty")
	})
}
