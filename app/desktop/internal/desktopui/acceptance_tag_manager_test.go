package desktopui

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure cases: a checkbox task replaces the management table; context menus
// bypass the in-window menu; builtin tags expose destructive operations; edits
// drift from search/sidebar data; tag deletion removes clipboard history.
// Default content types can lose distinct colors or disappear from the sidebar
// on initial render or a tag-registry refresh.
// A built-in tag can lose either color entry point or gain custom-tag actions.
func scenarioTagManager(t *testing.T) {
	type receipt struct {
		Theme, Scenario string
		Menu            []string
		Entries         int
		RowHeights      []float32
	}
	var results []receipt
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
			if err := os.WriteFile(filepath.Join(dir, "tag-manager.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, theme := range []string{"dark", "light"} {
		for _, scenario := range []string{"builtin", "create", "rename", "color", "sidebar", "delete", "merge", "show", "filter", "protected-delete", "geometry", "cancel", "duplicate", "bulk", "sort"} {
			t.Run(theme+"/"+scenario, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				tt := ui.NewTesterWith((&Desktop{d: d}).View, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
				proof.Capture(t, tt)
				if scenario == "builtin" {
					for _, want := range []struct{ id, name, color string }{
						{"builtin:text", "文本", "blue"},
						{"builtin:image", "图片", "green"},
						{"builtin:files", "文件", "orange"},
					} {
						tag := d.live.Browse.TagByID(want.id)
						if tag == nil || string(tag.Color) != want.color || !tag.Sidebar {
							t.Fatalf("default content tag %s: %+v", want.id, tag)
						}
						label := fmt.Sprintf("%s, %d", want.name, d.history.TagCount(want.id))
						if _, ok := tt.AccessByRole(ui.RoleListItem, label); !ok {
							t.Fatalf("default content tag %s missing from sidebar", want.id)
						}
					}
				}
				if err := tt.Click("管理标签"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(350 * time.Millisecond)
				if _, ok := tt.AccessByRole(ui.RoleList, "标签"); !ok {
					t.Fatal("tag management list missing")
				}
				menu := func(name string) []string {
					t.Helper()
					if err := boarduiTableClick(tt, "标签", name, 0, true); err != nil {
						t.Fatal(err)
					}
					items := boarduiMenuItems(tt)
					if len(items) == 0 {
						t.Fatal("no accessible in-window context menu shown")
					}
					if len(boarduiMenuItems(tt)) == 0 {
						t.Fatal("in-window context popup has no accessible items")
					}
					return items
				}
				choose := func(path ...string) {
					t.Helper()
					if err := boarduiChooseMenu(tt, path...); err != nil {
						t.Fatal(err)
					}
				}
				var items []string
				var heights []float32
				switch scenario {
				case "builtin":
					items = menu("#链接")
					if !slices.Equal(items, []string{"显示条目", "橙色", "蓝色", "绿色", "紫色", "灰色"}) {
						t.Fatalf("builtin menu: %v", items)
					}
					choose("紫色")
					proof.WaitView(t, tt, func() bool { return !d.live.Busy })
					if d.live.Browse.TagColor("builtin:link") != "purple" {
						t.Fatal("builtin context menu did not update the color")
					}
					if err := tt.Click("修改颜色 #链接"); err != nil {
						t.Fatal(err)
					}
					if err := tt.Click("绿色"); err != nil {
						t.Fatal(err)
					}
					proof.WaitView(t, tt, func() bool { return !d.live.Busy && d.live.Browse.TagColor("builtin:link") == "green" })
				case "create", "cancel", "duplicate":
					if err := tt.Click("完成"); err != nil {
						t.Fatal(err)
					}
					tt.Advance(350 * time.Millisecond)
					if err := tt.Click("添加标签"); err != nil {
						t.Fatal(err)
					}
					if scenario == "duplicate" {
						tt.Type("工作")
						if tt.HasText("新建 #工作") {
							t.Fatal("existing tag was offered for creation")
						}
						tt.Key(ui.Cmd, ui.KeyA)
					}
					tt.Type("旅行")
					if scenario == "cancel" {
						tt.Key(0, ui.KeyEscape)
						if d.history.OwnsKeys() || slices.Contains(d.live.Browse.Current().Tags, "旅行") {
							t.Fatal("Escape did not cancel tag creation")
						}
					} else {
						tt.Key(0, ui.KeyEnter)
						proof.WaitView(t, tt, func() bool {
							entry := d.live.Browse.Current()
							return entry != nil && slices.Contains(entry.Tags, "旅行")
						})
					}
				case "rename", "delete", "merge", "bulk":
					items = menu("#工作")
					for _, act := range items {
						if strings.Contains(act, "重命名") || strings.Contains(act, "合并") || strings.Contains(act, "删除") {
							t.Fatalf("unsupported tag action appeared: %q", act)
						}
					}
				case "color":
					items = menu("#工作")
					choose("紫色")
					proof.WaitView(t, tt, func() bool { return !d.live.Busy })
					if d.live.Browse.TagColor("工作") != "purple" {
						t.Fatal("color action did not update the tag")
					}
					menu("#工作")
					choose("显示条目")
					settleFixtureHistory(t, tt, d)
					if strings.Join(d.live.Browse.Search.Tags, ",") != "工作" || len(d.live.Browse.VisibleRows()) != 3 {
						t.Fatal("recolored tag lost its associations")
					}
				case "sidebar":
					if err := tt.Click("在侧边栏显示 #工作"); err != nil {
						t.Fatal(err)
					}
					proof.WaitView(t, tt, func() bool { return !d.live.Browse.TagByID("工作").Sidebar })
					if err := tt.Click("完成"); err != nil {
						t.Fatal(err)
					}
					tt.Advance(350 * time.Millisecond)
					if _, ok := tt.AccessByRole(ui.RoleListItem, "工作"); ok {
						t.Fatal("hidden tag remains in sidebar")
					}
				case "show":
					items = menu("#链接")
					choose("显示条目")
					settleFixtureHistory(t, tt, d)
					if d.history.OwnsKeys() || len(d.live.Browse.VisibleRows()) != 1 || d.live.Browse.VisibleRows()[0].ID != "link" {
						t.Fatal("builtin show-items filter failed")
					}
				case "filter":
					if err := tt.Click("筛选标签"); err != nil {
						t.Fatal(err)
					}
					tt.Type("自定义")
					list, _ := tt.AccessByRole(ui.RoleList, "标签")
					designShown, selfShown := false, false
					for _, a := range tt.AccessAll() {
						if a.Bounds.X < list.Bounds.X || a.Bounds.Y < list.Bounds.Y || a.Bounds.Y >= list.Bounds.Y+list.Bounds.H {
							continue
						}
						if a.Name == "#设计" {
							designShown = true
						}
						if a.Name == "#自定义标签" {
							selfShown = true
						}
					}
					if !selfShown || designShown {
						t.Fatal("tag filter did not narrow list rows")
					}
				case "protected-delete":
					if err := boarduiTableClick(tt, "标签", "#链接", 0, false); err != nil {
						t.Fatal(err)
					}
					if a, ok := tt.AccessByRole(ui.RoleButton, "删除选中标签"); ok && !a.Disabled {
						t.Fatal("builtin selection enables delete")
					}
					if items = menu("#链接"); !slices.Equal(items, []string{"显示条目", "橙色", "蓝色", "绿色", "紫色", "灰色"}) {
						t.Fatalf("builtin context menu exposed destructive actions: %v", items)
					}
				case "geometry":
					list, _ := tt.AccessByRole(ui.RoleList, "标签")
					rows := 0
					for _, a := range tt.AccessAll() {
						if a.Role != ui.RoleListItem || a.Offscreen || a.Bounds.X < list.Bounds.X-.1 || a.Bounds.Y < list.Bounds.Y || a.Bounds.Y >= list.Bounds.Y+list.Bounds.H {
							continue
						}
						rows++
						if a.Bounds.X+a.Bounds.W > list.Bounds.X+list.Bounds.W+.1 || a.Bounds.H <= 0 || a.Bounds.H > 42 {
							t.Errorf("tag row geometry out of bounds: row=%+v list=%+v", a.Bounds, list.Bounds)
						}
						heights = append(heights, a.Bounds.H)
					}
					if rows < 2 {
						t.Fatal("tag row geometry missing")
					}
				case "sort":
					if err := tt.Click("标签排序"); err != nil {
						t.Fatal(err)
					}
					choose("最新")
					// Verify the selected sorting rule through the order presented to the user.
					list, ok := tt.AccessByRole(ui.RoleList, "标签")
					if !ok {
						t.Fatal("tag list missing after sort")
					}
					tt.Scroll(ui.Point{X: list.Bounds.X + list.Bounds.W/2, Y: list.Bounds.Y + list.Bounds.H/2}, 0, -10000)
					first := ""
					y := float32(10000)
					for _, item := range tt.AccessAll() {
						if item.Role != ui.RoleListItem || item.Offscreen || !strings.HasPrefix(item.Name, "#") || item.Bounds.Y >= y {
							continue
						}
						if item.Bounds.X < list.Bounds.X-.1 || item.Bounds.X+item.Bounds.W > list.Bounds.X+list.Bounds.W+.1 || item.Bounds.Y < list.Bounds.Y || item.Bounds.Y >= list.Bounds.Y+list.Bounds.H {
							continue
						}
						y, first = item.Bounds.Y, item.Name
					}
					want := "#" + d.live.Browse.Tags[len(d.live.Browse.Tags)-1].Name
					if first != want {
						t.Fatalf("last registry tag should be the first logical row after sorting: got %q, want %q", first, want)
					}

				}
				results = append(results, receipt{theme, scenario, items, len(d.live.Browse.Rows), heights})
			})
		}
	}
}
