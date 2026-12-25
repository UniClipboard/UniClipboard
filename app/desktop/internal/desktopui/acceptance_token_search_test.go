package desktopui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure cases: syntax is sent as literal text; candidate selection loses
// surrounding text or focus; counts ignore other conditions; chips drift from
// filter controls; Backspace deletes instead of editing; Escape leaves the
// candidate menu, query or conditions active. Updating a count during a
// press must not detach the sidebar row before release.
// Drive the full demo with real typing, pointer and keyboard events. No native
// application is launched; this verifies the event/layout/rendering boundary.
func scenarioTokenSearch(t *testing.T) {
	type sample struct {
		Skin, Theme, Scenario, Query, Source, Tags, Type, Time string
		Results                                                int
	}
	var results []sample
	defer func() {
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Error(err)
				return
			}
			b, err := json.MarshalIndent(results, "", "  ")
			if err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(filepath.Join(dir, "token-search.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, skin := range []string{"boardui"} {
		for _, theme := range []string{"dark", "light"} {
			for _, scenario := range []string{"device", "tags", "type", "time", "extension", "middle", "literal", "paste", "pointer", "quote", "filters", "keyboard", "escape", "zero", "scope-count"} {
				t.Run(skin+"/"+theme+"/"+scenario, func(t *testing.T) {
					d := newFixtureDesktop(t, "history", theme)
					tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
					proof.Capture(t, tt)
					if err := tt.Click("搜索历史"); err != nil {
						t.Fatal(err)
					}
					tt.Advance(400 * time.Millisecond)
					suggestion := func(label string) (ui.AccessInfo, bool) {
						for _, option := range boarduiPopupEntries(tt) {
							if option.Role == ui.RoleListItem && option.Name == label {
								return option, true
							}
						}
						return ui.AccessInfo{}, false
					}
					choose := func(label string) {
						t.Helper()
						if _, ok := suggestion(label); !ok {
							t.Fatalf("candidate missing: %s", label)
						}
						tt.Key(0, ui.KeyEnter)
						settleFixtureHistory(t, tt, d)
					}
					switch scenario {
					case "scope-count":
						// A favorite write can update the scope label between press and
						// release. Drive that order without depending on IPC latency.
						var count uint64
						var scope ui.AccessInfo
						proof.WaitView(t, tt, func() bool {
							var ok bool
							count, ok = d.live.Browse.History.ScopeCount("pinned")
							if !ok {
								return false
							}
							scope, ok = tt.AccessByRole(ui.RoleListItem, fmt.Sprintf("已收藏, %d", count))
							return ok
						})
						point := ui.Point{X: scope.Bounds.X + scope.Bounds.W/2, Y: scope.Bounds.Y + scope.Bounds.H/2}
						tt.Press(point, 0)
						for _, row := range d.live.Browse.Rows {
							if !row.Pinned {
								d.live.ToggleFavorites([]string{row.ID})
								break
							}
						}
						proof.WaitView(t, tt, func() bool {
							_, ok := tt.AccessByRole(ui.RoleListItem, fmt.Sprintf("已收藏, %d", count+1))
							return ok
						})
						tt.Release(point)
						settleFixtureHistory(t, tt, d)
						if d.live.Browse.Scope.Value != "pinned" || uint64(len(d.live.Browse.Rows)) != count+1 {
							t.Fatalf("favorite scope lost click during count refresh: scope=%q hits=%d want=%d", d.live.Browse.Scope.Value, len(d.live.Browse.Rows), count+1)
						}
					case "device":
						tt.Type("@Linux")
						choose("Linux 工作站")
						if d.live.Browse.Search.SourceID() != "linux" || d.live.Browse.Search.Query != "" || len(d.live.Browse.VisibleRows()) != 2 {
							t.Fatal("device condition not applied")
						}
						tt.Key(0, ui.KeyBackspace)
						if d.live.Browse.Search.SourceID() != "" || d.live.Browse.Search.Buffer != "" {
							t.Fatal("Backspace did not delete the whole condition")
						}
						tt.Type("@Linux")
						tt.Key(0, ui.KeyTab)
						if d.live.Browse.Search.SourceID() != "linux" {
							t.Fatal("Tab did not complete device")
						}
					case "tags":
						tt.Type("#设计")
						choose("设计")
						if len(d.live.Browse.VisibleRows()) != 2 {
							t.Fatal("tag filter not applied")
						}
						tt.Type("#工作")
						proof.WaitView(t, tt, func() bool { return tt.HasText("1 项") })
						choose("工作")
						if len(d.live.Browse.VisibleRows()) != 1 || d.live.Browse.VisibleRows()[0].ID != "files" {
							t.Fatal("tag intersection not applied")
						}
						tt.Key(0, ui.KeyBackspace)
						if len(d.live.Browse.Search.Tags) != 0 || d.live.Browse.Search.Buffer != "" {
							t.Fatal("Backspace did not delete the whole tag badge")
						}
					case "type":
						tt.Type("/image")
						choose("图片")
						if d.live.Browse.Search.KindLabel() != "图片" || len(d.live.Browse.VisibleRows()) != 1 {
							t.Fatal("type condition not applied")
						}
						if err := tt.Click("移除类型条件"); err != nil {
							t.Fatal(err)
						}
						settleFixtureHistory(t, tt, d)
						if len(d.live.Browse.VisibleRows()) != 22 {
							t.Fatal("removing type chip did not reset filter")
						}
					case "time":
						tt.Type("on:yesterday")
						choose("昨天")
						if d.live.Browse.Search.TimeRange != "yesterday" || len(d.live.Browse.VisibleRows()) != 14 {
							t.Fatal("time condition not applied")
						}
					case "extension":
						tt.Type("ext:png")
						choose(".png")
						if len(d.live.Browse.VisibleRows()) != 2 {
							t.Fatal("extension condition not applied")
						}
						if err := tt.Click("清除搜索"); err != nil {
							t.Fatal(err)
						}
						settleFixtureHistory(t, tt, d)
						if len(d.live.Browse.VisibleRows()) != 22 {
							t.Fatal("clear did not reset extension")
						}
					case "middle":
						tt.Type("HTTP @Lin 服务示例")
						for i := 0; i < utf8.RuneCountInString(" 服务示例"); i++ {
							tt.Key(0, ui.KeyLeft)
						}
						if _, ok := suggestion("Linux 工作站"); !ok {
							t.Fatal("caret did not activate middle condition")
						}
						tt.Key(0, ui.KeyTab)
						settleFixtureHistory(t, tt, d)
						if strings.Join(strings.Fields(d.live.Browse.Search.Query), " ") != "HTTP 服务示例" || d.live.Browse.Search.SourceID() != "linux" || len(d.live.Browse.VisibleRows()) != 1 {
							t.Fatal("completion lost surrounding text")
						}
						tt.Type("X")
						if d.live.Browse.Search.Buffer != "HTTP X 服务示例" {
							t.Fatalf("completion lost caret position: %q", d.live.Browse.Search.Buffer)
						}
					case "literal":
						tt.Type("/tmp/example @nobody")
						tt.Key(0, ui.KeyEnter)
						if d.live.Browse.Search.Query != "/tmp/example @nobody" || d.live.Browse.Search.SourceID() != "" || d.live.Browse.Search.KindLabel() != "" {
							t.Fatal("unknown syntax did not remain literal")
						}
					case "paste":
						tt.Type("/image #设计 ext:png ")
						settleFixtureHistory(t, tt, d)
						if d.live.Browse.Search.KindLabel() != "图片" || strings.Join(d.live.Browse.Search.Tags, ",") != "设计" || len(d.live.Browse.VisibleRows()) != 1 {
							t.Fatal("completed pasted conditions were not applied")
						}
					case "pointer":
						tt.Type("@Linux")
						option, ok := suggestion("Linux 工作站")
						if !ok {
							t.Fatal("source option missing")
						}
						tt.ClickAt(option.Bounds.Center())
						if active, _ := tt.TextInputActive(); !active || d.live.Browse.Search.Buffer != "" {
							t.Fatalf("completion did not retain the cleared editor: active=%v buffer=%q", active, d.live.Browse.Search.Buffer)
						}
						tt.Type("HTTP 服务示例")
						settleFixtureHistory(t, tt, d)
						if d.live.Browse.Search.SourceID() != "linux" || d.live.Browse.Search.Query != "HTTP 服务示例" || len(d.live.Browse.VisibleRows()) != 1 {
							t.Fatalf("pointer completion: source=%q query=%q buffer=%q results=%d", d.live.Browse.Search.SourceID(), d.live.Browse.Search.Query, d.live.Browse.Search.Buffer, len(d.live.Browse.VisibleRows()))
						}
					case "quote":
						text := `"@Linux" "/image" \#设计 `
						tt.Type(text)
						tt.Key(0, ui.KeyEnter)
						if d.live.Browse.Search.Query != text || d.live.Browse.Search.SourceID() != "" || d.live.Browse.Search.KindLabel() != "" || len(d.live.Browse.Search.Tags) != 0 {
							t.Fatal("quoted or escaped words became conditions")
						}
					case "filters":
						tt.Key(0, ui.KeyEscape)
						if err := tt.Click("筛选条件"); err != nil {
							t.Fatal(err)
						}
						chip, ok := tt.AccessByRole(ui.RoleButton, "Linux 工作站")
						if !ok || chip.Offscreen || chip.Disabled {
							t.Fatal("source filter chip missing")
						}
						tt.ClickAt(chip.Bounds.Center())
						settleFixtureHistory(t, tt, d)
						if d.live.Browse.Search.SourceID() != "linux" || len(d.live.Browse.VisibleRows()) != 2 {
							t.Fatal("source filter did not apply")
						}
						// Close the filter popover and remove the token chip directly from the omnibar.
						if err := tt.Click("筛选条件"); err != nil {
							t.Fatal(err)
						}
						if err := tt.Click("移除设备条件"); err != nil {
							t.Fatal(err)
						}
						settleFixtureHistory(t, tt, d)
						if d.live.Browse.Search.SourceID() != "" || len(d.live.Browse.VisibleRows()) != 22 {
							t.Fatal("chip and filter control drifted")
						}
					case "keyboard":
						tt.Type("@")
						lastSource := d.live.Browse.Search.Options[len(d.live.Browse.Search.Options)-1].Value
						tt.Key(0, ui.KeyUp)
						tt.Key(0, ui.KeyTab)
						if d.live.Browse.Search.SourceID() != lastSource {
							t.Fatalf("Up did not wrap to the last candidate: source=%q want=%q", d.live.Browse.Search.SourceID(), lastSource)
						}
						if err := tt.Click("清除搜索"); err != nil {
							t.Fatal(err)
						}
						active, _ := tt.TextInputActive()
						if !active {
							t.Fatal("clearing conditions lost input focus")
						}
						tt.Type("@")
						next := (d.live.Browse.Search.Highlight + 1) % len(d.live.Browse.Search.Options)
						want := d.live.Browse.Search.Options[next].Value
						tt.Key(0, ui.KeyDown)
						tt.Key(0, ui.KeyEnter)
						if d.live.Browse.Search.SourceID() != want {
							t.Fatalf("Down choice: source=%q buffer=%q highlight=%d", d.live.Browse.Search.SourceID(), d.live.Browse.Search.Buffer, d.live.Browse.Search.Highlight)
						}
					case "escape":
						d.live.Browse.Tags = append(d.live.Browse.Tags, browse.Tag{ID: "file-tag", Name: "文件"})
						tt.Type("#文件")
						if _, ok := suggestion("文件"); !ok {
							t.Fatal("file tag candidate missing before Escape")
						}
						tt.Key(0, ui.KeyEscape)
						if _, ok := suggestion("文件"); ok || d.live.Browse.Search.Open || d.live.Browse.Search.Buffer != "" || d.live.Browse.Search.Query != "" || len(d.live.Browse.VisibleRows()) != 22 {
							t.Fatalf("Escape did not exit file tag search: candidates=%v input=%q query=%q results=%d", d.live.Browse.Search.Open, d.live.Browse.Search.Buffer, d.live.Browse.Search.Query, len(d.live.Browse.VisibleRows()))
						}
						tt.Type("#设计")
						choose("设计")
						tt.Type("@Lin")
						tt.Key(0, ui.KeyEscape)
						settleFixtureHistory(t, tt, d)
						if d.live.Browse.Search.Open || d.live.Browse.Search.Query != "" || len(d.live.Browse.Search.Tags) != 0 || len(d.live.Browse.VisibleRows()) != 22 {
							t.Fatal("Escape did not clear the query and applied conditions")
						}

					case "zero":
						tt.Type("/richtext")
						choose("富文本")
						if d.live.Browse.Search.KindLabel() != "富文本" || len(d.live.Browse.VisibleRows()) != 0 {
							t.Fatal("zero-count candidate did not apply")
						}
						if err := tt.Click("清除搜索"); err != nil {
							t.Fatal(err)
						}
						settleFixtureHistory(t, tt, d)
						if len(d.live.Browse.VisibleRows()) != 22 {
							t.Fatal("zero-result search could not be cleared")
						}
					}
					results = append(results, sample{skin, theme, scenario, d.live.Browse.Search.Query, d.live.Browse.Search.SourceID(), strings.Join(d.live.Browse.Search.Tags, ","), d.live.Browse.Search.KindLabel(), d.live.Browse.Search.TimeRange, len(d.live.Browse.VisibleRows())})
				})
			}
		}
	}
}
