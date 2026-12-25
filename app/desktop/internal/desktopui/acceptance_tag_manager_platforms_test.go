package desktopui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

func scenarioTagManagerPlatforms(t *testing.T) {
	for _, skin := range []string{"boardui"} {
		for _, theme := range []string{"dark", "light"} {
			t.Run(skin+"/"+theme, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				tt := ui.NewTesterWith((&Desktop{d: d}).View, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
				proof.Capture(t, tt)
				if err := tt.Click("管理标签"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(350 * time.Millisecond)
				list, ok := tt.AccessByRole(ui.RoleList, "标签")
				if !ok {
					t.Fatal("management list missing")
				}
				// Scroll the real list before accessing the Links menu.
				r := list.Bounds
				tt.Scroll(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}, 0, r.H)
				if err := boarduiTableClick(tt, "标签", "#链接", 0, true); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(boarduiMenuItems(tt), []string{"显示条目", "橙色", "蓝色", "绿色", "紫色", "灰色"}) {
					t.Fatal("builtin operations are not protected")
				}
				tt.Key(0, ui.KeyEscape)
				if err := tt.Click("完成"); err != nil {
					t.Fatal(err)
				}
				// Source Sheet exit retains the modal scope for 300ms.
				tt.Advance(350 * time.Millisecond)
				if err := tt.Click("添加标签"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(350 * time.Millisecond)
				_, managing := tt.AccessByRole(ui.RoleDialog, "管理标签")
				if _, ok := tt.AccessByRole(ui.RoleComboBox, "标签名"); !ok || managing {
					t.Fatal("entry assignment did not open inline ComboField")
				}
				tt.Type("自定义标签")
				tt.Key(0, ui.KeyEnter)
				proof.WaitView(t, tt, func() bool {
					return d.history.TagCount("自定义标签") == 1 && len(d.live.Browse.Rows) == 22
				})
			})
		}
	}
}
