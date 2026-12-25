package desktopui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure inventory is specified before implementation in the tag-color-parity plan.
// Exercise the complete history view, shared registry, Kit popover and Sheet menu.
func scenarioTagEditor(t *testing.T) {
	for _, skin := range []string{"boardui"} {
		for _, theme := range []string{"light", "dark"} {
			t.Run(skin+"/"+theme, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				tt := ui.NewTesterWith((&Desktop{d: d}).View, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
				proof.Capture(t, tt)
				mustClick := func(name string) {
					t.Helper()
					if err := tt.Click(name); err != nil {
						t.Fatal(err)
					}
				}
				original := d.live.Browse.Selected
				originalCount := len(d.live.Browse.Rows)
				mustClick("添加标签")
				tt.Advance(100 * time.Millisecond)
				if _, ok := tt.AccessByRole(ui.RoleComboBox, "标签名"); !ok {
					t.Fatal("inline tag ComboField missing")
				}
				if _, ok := tt.AccessByRole(ui.RoleDialog, "添加标签"); ok {
					t.Fatal("assignment still opens checkbox Sheet")
				}
				tt.Type("旅行")
				if _, ok := tt.AccessByRole(ui.RoleRadioGroup, "颜色"); !ok {
					t.Fatal("create row lacks color group")
				}
				for _, color := range []string{"orange", "blue", "green", "purple", "gray"} {
					if _, ok := tt.AccessByRole(ui.RoleRadio, color); !ok {
						t.Fatal("missing swatch", color)
					}
				}
				mustClick("purple")
				if _, ok := tt.AccessByRole(ui.RoleComboBox, "标签名"); !ok {
					t.Fatal("swatch stole editor")
				}
				if d.live.Browse.TagByID("旅行") != nil {
					t.Fatal("color choice created a tag")
				}
				tt.Key(0, ui.KeyEnter)
				proof.WaitView(t, tt, func() bool {
					return slices.Contains(d.live.Browse.Current().Tags, "旅行") && d.live.Browse.TagColor("旅行") == "purple"
				})
				if d.live.Browse.Selected != original || len(d.live.Browse.Rows) != originalCount {
					t.Fatal("tag action changed history or selection")
				}
				mustClick("移除 #旅行")
				proof.WaitView(t, tt, func() bool { return !slices.Contains(d.live.Browse.Current().Tags, "旅行") })
				mustClick("添加标签")
				tt.Type("设计")
				if _, ok := tt.AccessByRole(ui.RoleRadioGroup, "颜色"); ok {
					t.Fatal("existing tag offered duplicate creation")
				}
				tt.Key(0, ui.KeyEnter)
				proof.WaitView(t, tt, func() bool { return slices.Contains(d.live.Browse.Current().Tags, "设计") })
				mustClick("移除 #设计")
				proof.WaitView(t, tt, func() bool {
					return !slices.Contains(d.live.Browse.Current().Tags, "设计") && d.live.Browse.TagByID("设计") != nil
				})
				mustClick("添加标签")
				tt.Type("键盘")
				tt.Key(0, ui.KeyTab)
				tt.Key(0, ui.KeyEnter)
				proof.WaitView(t, tt, func() bool { return d.live.Browse.TagColor("键盘") == "blue" })
				mustClick("添加标签")
				tt.Type("取消")
				tt.Key(ui.Shift, ui.KeyTab)
				if gray, ok := tt.AccessByRole(ui.RoleRadio, "gray"); !ok || !gray.Selected {
					t.Fatal("Shift-Tab did not wrap colors")
				}
				tt.Key(0, ui.KeyEscape)
				if d.live.Browse.TagByID("取消") != nil {
					t.Fatal("Escape created tag")
				}
				mustClick("添加标签")
				tt.Type("不应创建")
				tt.ClickAt(ui.Point{X: 1090, Y: 710})
				tt.Advance(100 * time.Millisecond)
				if d.history.OwnsKeys() || d.live.Browse.TagByID("不应创建") != nil {
					t.Fatal("click-away did not cancel the editor")
				}
				mustClick("添加标签")
				tt.Type("另一条目")
				mustClick("HTTP 服务示例")
				if d.history.OwnsKeys() || d.live.Browse.TagByID("另一条目") != nil {
					t.Fatal("selection change retained tag intent")
				}
				mustClick("管理标签")
				tt.Advance(350 * time.Millisecond)
				if err := boarduiTableClick(tt, "标签", "#设计", 0, true); err != nil {
					t.Fatal(err)
				}
				if err := boarduiChooseMenu(tt, "绿色"); err != nil {
					t.Fatal(err)
				}
				proof.WaitView(t, tt, func() bool { return d.live.Browse.TagColor("设计") == "green" })
				mustClick("完成")
				// Wait through the fixed source 300ms modal exit.
				tt.Advance(350 * time.Millisecond)
				mustClick("添加标签")
				tt.Type("截图标签")
				mustClick("blue")
				if _, ok := tt.AccessByRole(ui.RoleListItem, "新建 #截图标签"); !ok {
					t.Fatal("create row label missing")
				}
			})
		}
	}
}
