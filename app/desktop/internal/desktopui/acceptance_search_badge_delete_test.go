package desktopui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure cases: Backspace restores badge text instead of deleting it; deleting
// a multi-tag badge only removes its last tag; deleting one badge clears others;
// two badges and the clear button leave insufficient room to edit the query.
func scenarioSearchBadgeDelete(t *testing.T) {
	type result struct{ Skin, Action, Query, Tags, Source, Type string }
	var results []result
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
			if err := os.WriteFile(filepath.Join(dir, "search-badge-delete.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, skin := range []string{"boardui"} {
		for _, action := range []string{"backspace", "remove"} {
			t.Run(skin+"/"+action, func(t *testing.T) {
				data := fixtures.Desktop("dark")
				const longTag = "DesignReviewAndInterfaceSpecification"
				data.SetTags([]fixtures.TagSeed{{ID: longTag, Sidebar: true}, {ID: "工作", Sidebar: true}})
				d := openFixtureDesktop(t, "history", data).d
				tt := ui.NewTesterWith(func() { d.view() }, 1000, 720, ui.TesterOptions{Dark: true})
				proof.Capture(t, tt)
				if err := tt.Click("搜索历史"); err != nil {
					t.Fatal(err)
				}
				tt.Advance(400 * time.Millisecond)
				for _, word := range []string{"/file", "#" + longTag, "#工作"} {
					tt.Type(word)
					tt.Key(0, ui.KeyEnter)
				}
				if len(d.live.Browse.Search.Tags) != 2 || d.live.Browse.Search.KindLabel() != "文件" {
					t.Fatal("badge setup failed")
				}
				if action == "backspace" {
					tt.Key(0, ui.KeyBackspace)
				} else {
					if _, ok := tt.AccessByRole(ui.RoleButton, "移除标签条件"); !ok {
						if err := tt.Click("筛选条件"); err != nil {
							t.Fatal(err)
						}
					}
					if err := tt.Click("移除标签条件"); err != nil {
						t.Fatal(err)
					}
				}
				if len(d.live.Browse.Search.Tags) != 0 || d.live.Browse.Search.KindLabel() != "文件" || d.live.Browse.Search.Buffer != "" || d.live.Browse.Search.Query != "" {
					t.Fatalf("badge was not deleted whole: tags=%q type=%q buffer=%q query=%q", strings.Join(d.live.Browse.Search.Tags, ","), d.live.Browse.Search.KindLabel(), d.live.Browse.Search.Buffer, d.live.Browse.Search.Query)
				}
				tt.Type("界面规范")
				settleFixtureHistory(t, tt, d)
				if d.live.Browse.Search.Buffer != "界面规范" || len(d.live.Browse.VisibleRows()) != 1 {
					t.Fatal("badge deletion lost input focus or the remaining condition")
				}
				results = append(results, result{skin, action, d.live.Browse.Search.Query, strings.Join(d.live.Browse.Search.Tags, ","), d.live.Browse.Search.SourceID(), d.live.Browse.Search.KindLabel()})
			})
		}
	}
	t.Run("preserve-query-space", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "dark")
		attachWindowsControls(d)
		tt := ui.NewTesterWith(func() { d.view() }, 1080, 600, ui.TesterOptions{Dark: true})
		if err := tt.Click("搜索历史"); err != nil {
			t.Fatal(err)
		}
		for _, word := range []string{"#设计", "@gzz"} {
			tt.Type(word)
			tt.Key(0, ui.KeyTab)
		}
		if len(d.live.Browse.Search.Tags) == 0 || d.live.Browse.Search.SourceID() == "" {
			t.Fatalf("badge setup failed: tag=%q source=%q", strings.Join(d.live.Browse.Search.Tags, ","), d.live.Browse.Search.SourceID())
		}
		tt.Type("界面规范")
		for _, width := range []int{1420, 1080, 620, 1080} {
			tt.Resize(float32(width), 600)
			tt.Advance(350 * time.Millisecond)
			proof.Capture(t, tt)
			field, ok := tt.AccessByRole(ui.RoleComboBox, "搜索历史")
			if !ok || field.Bounds.W < 120 || d.live.Browse.Search.Query != "界面规范" {
				t.Fatalf("at window width %d: editor=%+v query=%q", width, field.Bounds, d.live.Browse.Search.Query)
			}
			if active, _ := tt.TextInputActive(); !active {
				t.Fatalf("editor lost focus at window width %d", width)
			}
		}
	})

}
