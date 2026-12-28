package desktopui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure cases: opening a popup performs an action; cancellation changes a
// filter; the view delegates to a legacy system menu; a choice loses its value
// or command. Exercise real in-window options in the complete history view.
func scenarioBoardUIMenus(t *testing.T) {
	type receipt struct {
		Theme, Trigger, Choice string
		Items                  []string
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
			if err := os.WriteFile(filepath.Join(dir, "boardui-menus.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, theme := range []string{"dark", "light"} {
		for _, tc := range []struct {
			trigger, choice string
			value           func(*viewState) string
			want            string
		}{
			{"内容类型", "文本", func(d *viewState) string { return d.live.Browse.Search.KindLabel() }, "文本"},
			{"来源设备", "Linux 工作站", func(d *viewState) string { return d.live.Browse.Search.SourceID() }, "linux"},
			{"标签筛选", "设计", func(d *viewState) string { return strings.Join(d.live.Browse.Search.Tags, ",") }, "设计"},
			{"时间范围", "今天", func(d *viewState) string { return d.live.Browse.Search.TimeRange }, "today"},
			{"更多动作", "管理标签", func(d *viewState) string {
				if d.history.OwnsKeys() {
					return "open"
				}
				return "closed"
			}, "open"},
		} {
			t.Run(theme+"/"+tc.trigger, func(t *testing.T) {
				d := newFixtureDesktop(t, "history", theme)
				tt := ui.NewTesterWith(func() { d.view() }, 1100, 720, ui.TesterOptions{Dark: theme == "dark"})
				proof.Capture(t, tt)
				before := tc.value(d)
				filter := slices.Contains([]string{"内容类型", "来源设备", "标签筛选", "时间范围"}, tc.trigger)
				trigger := tc.trigger
				if filter {
					trigger = "筛选条件"
				}
				open := func() {
					t.Helper()
					role := ui.RoleMenuButton
					if filter {
						role = ui.RoleButton
					}
					info, ok := tt.AccessByRole(role, trigger)
					if filter && !ok {
						search, collapsed := tt.AccessByRole(ui.RoleButton, "搜索历史")
						if !collapsed {
							t.Fatal("collapsed search trigger missing")
						}
						tt.ClickAt(search.Bounds.Center())
						info, ok = tt.AccessByRole(role, trigger)
					}
					if !ok {
						t.Fatal("popup trigger missing", trigger)
					}
					tt.ClickAt(info.Bounds.Center())
				}
				// Read and operate the actual chip buttons in the unified filter
				// popover, or the actual entries in an action menu.
				open()
				items := boarduiMenuItems(tt)
				if filter {
					if !historyFilterVisible(tt) {
						t.Fatal("unified filter popover did not open")
					}
					for _, node := range tt.AccessAll() {
						if node.Role == ui.RoleButton && !node.Offscreen {
							items = append(items, node.Name)
						}
					}
				}
				if !slices.Contains(items, tc.choice) {
					t.Fatalf("BoardUI popup choice missing: %v", items)
				}
				tt.Key(0, ui.KeyEscape)
				if tc.value(d) != before || historyFilterVisible(tt) || boarduiMenuItems(tt) != nil {
					t.Fatal("cancellation failed or changed application state")
				}
				open()
				if filter {
					chip, ok := tt.AccessByRole(ui.RoleButton, tc.choice)
					if !ok || chip.Disabled || chip.Offscreen {
						t.Fatal("visible enabled filter chip missing", tc.choice)
					}
					tt.ClickAt(chip.Bounds.Center())
				} else if err := boarduiChooseMenu(tt, tc.choice); err != nil {
					t.Fatal(err)
				}
				if got := tc.value(d); got != tc.want {
					t.Fatalf("choice returned %q, want %q", got, tc.want)
				}
				if filter {
					// Chips apply immediately and keep the popover open for more choices.
					if !historyFilterVisible(tt) {
						t.Fatal("filter chip unexpectedly dismissed the popover")
					}
					tt.Key(0, ui.KeyEscape)
					if historyFilterVisible(tt) || tc.value(d) != tc.want {
						t.Fatal("filter dismissal lost the selected value")
					}
				} else if boarduiMenuItems(tt) != nil {
					t.Fatal("BoardUI menu did not close")
				}
				results = append(results, receipt{theme, tc.trigger, tc.choice, items})
			})
		}
	}
}
