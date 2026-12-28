package desktopui

import (
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func saveEmptyShot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("UNIC_EMPTY_STATE_SHOTS")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tt.Image()); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryEmptyStatesAndToolbar(t *testing.T) {
	t.Run("fresh-empty-light-and-dark", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			data := fixtures.Desktop(theme)
			data.Entries, data.Status.Peers = nil, nil
			d := openFixtureDesktop(t, "history", data).d
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetScale(2)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			if !tt.HasText("还没有剪贴板历史") || !tt.HasText("正在监听本机剪贴板") {
				t.Fatalf("%s: fresh empty copy missing: %v", theme, tt.Texts())
			}
			if tt.HasText("未选择历史") || tt.HasText("没有匹配的历史") {
				t.Fatalf("%s: legacy split/mismatch empty text leaked: %v", theme, tt.Texts())
			}
			saveEmptyShot(t, tt, "01-fresh-empty-"+theme)

			// Clicking "复制示例试试" creates an entry and transitions smoothly out of empty state.
			if err := tt.Click("复制示例试试"); err != nil {
				t.Fatalf("%s: click sample copy: %v", theme, err)
			}
			proof.WaitView(t, tt, func() bool { return len(d.live.Browse.Rows) == 1 })
			if len(d.live.Browse.Rows) != 1 {
				t.Fatalf("%s: expected 1 sample entry, got %d", theme, len(d.live.Browse.Rows))
			}
			if tt.HasText("还没有剪贴板历史") {
				t.Fatalf("%s: empty state did not clear after sample copy", theme)
			}
		}
	})

	t.Run("cleared-empty-with-paired-devices", func(t *testing.T) {
		data := fixtures.Desktop("light")
		data.Entries = nil
		d := openFixtureDesktop(t, "history", data).d
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: false})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

		if !tt.HasText("跨设备同步已就绪") {
			t.Fatalf("expected paired device readiness row, got: %v", tt.Texts())
		}
		if tt.HasText("从旧版导入…") {
			t.Fatalf("import-v1 button should hide when devices are already paired")
		}
		saveEmptyShot(t, tt, "02-cleared-with-devices-light")
	})

	t.Run("scoped-empty-favorites-tag-device", func(t *testing.T) {
		// Favorites empty
		data := fixtures.Desktop("light")
		for i := range data.Entries {
			data.Entries[i].Pinned = false
		}
		data.Tags = append(data.Tags, "归档")
		data.Status.Peers = append(data.Status.Peers, api.PeerStatus{ID: "mba-empty", Name: "MacBook Air"})
		d := openFixtureDesktop(t, "history", data).d
		d.live.Browse.Scope.Value = "pinned"
		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: false})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		settleFixtureHistory(t, tt, d)
		if !tt.HasText("还没有收藏的内容") {
			t.Fatalf("empty favorites heading missing: %v", tt.Texts())
		}
		if tt.HasText("未选择历史") {
			t.Fatalf("detail empty pane should be hidden in empty favorites")
		}
		saveEmptyShot(t, tt, "03-empty-pinned-light")

		// Clicking "返回全部项目 (N)" restores all items.
		var backLabel string
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleButton && strings.HasPrefix(a.Name, "返回全部项目") {
				backLabel = a.Name
				break
			}
		}
		if backLabel == "" {
			t.Fatal("back to all items button missing")
		}
		if err := tt.Click(backLabel); err != nil {
			t.Fatal(err)
		}
		if d.live.Browse.Scope.Value != "all" {
			t.Fatalf("expected nav=all, got %q", d.live.Browse.Scope.Value)
		}

		// Tag empty
		d.live.Browse.Scope.SetValue("tag:归档")
		d.live.Browse.Search.Tags = []string{"归档"}
		d.applyLive()
		tt.SetDark(false)
		settleFixtureHistory(t, tt, d)
		if !tt.HasText("“归档” 标签下还没有内容") {
			t.Fatalf("empty tag heading missing: %v", tt.Texts())
		}
		saveEmptyShot(t, tt, "04-empty-tag-light")

		// Device empty (offline)
		d.live.Browse.Scope.SetValue("device:mba-empty")
		d.live.Browse.Search.Sources = []string{"mba-empty"}
		d.live.Browse.Search.Tags = nil
		d.applyLive()
		tt.SetDark(false)
		settleFixtureHistory(t, tt, d)
		if !tt.HasText("还没有来自 MacBook Air 的历史") {
			t.Fatalf("empty device heading missing: %v", tt.Texts())
		}
		saveEmptyShot(t, tt, "05-empty-device-light")
	})

	t.Run("search-composite-relaxation", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			d := newFixtureDesktop(t, "history", theme)
			d.live.Browse.Search.Query = "周一"
			d.live.Browse.Search.Types = []string{"image"}
			d.live.Browse.Search.TimeRange = "today"
			d.live.Browse.Search.Buffer = d.live.Browse.Search.Query
			d.live.Browse.Search.Last = d.live.Browse.Search.Query
			d.live.Browse.Search.Initialized = true

			tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetScale(2)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

			settleFixtureHistory(t, tt, d)
			proof.WaitView(t, tt, func() bool { return tt.HasText("试试放宽条件") })
			if !tt.HasText("试试放宽条件") {
				t.Fatalf("%s: relaxation card missing: %v", theme, tt.Texts())
			}
			if !tt.HasText("周一") {
				t.Fatalf("%s: query highlight missing", theme)
			}
			saveEmptyShot(t, tt, "06-search-composite-"+theme)

			// Click first relaxation row to recover results.
			relax := d.live.Browse.ActiveRelaxations()
			if len(relax) == 0 {
				t.Fatalf("%s: expected non-empty relaxations", theme)
			}
			if err := tt.Click(relax[0].Label); err != nil {
				t.Fatalf("%s: click relaxation %q: %v", theme, relax[0].Label, err)
			}
			settleFixtureHistory(t, tt, d)
			if len(d.live.Browse.VisibleRows()) == 0 {
				t.Fatalf("%s: clicking relaxation did not recover results", theme)
			}
		}
	})

	t.Run("search-keyword-only-and-escape", func(t *testing.T) {
		d := newFixtureDesktop(t, "history", "dark")
		d.live.Browse.Search.Query = "webpack.config.mjs"
		d.live.Browse.Search.Buffer = d.live.Browse.Search.Query
		d.live.Browse.Search.Last = d.live.Browse.Search.Query
		d.live.Browse.Search.Initialized = true

		tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: true})
		tt.SetScale(2)
		tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})

		settleFixtureHistory(t, tt, d)
		if !tt.HasText("webpack.config.mjs") || !tt.HasText("按条件筛选：") {
			t.Fatalf("keyword-only empty search missing elements: %v", tt.Texts())
		}
		saveEmptyShot(t, tt, "07-search-keyword-dark")

		// Pressing Escape clears the search and restores items.
		if err := tt.Focus("搜索历史"); err != nil {
			t.Fatal(err)
		}
		tt.Key(0, ui.KeyEscape)
		settleFixtureHistory(t, tt, d)
		if d.live.Browse.Search.Query != "" || len(d.live.Browse.VisibleRows()) == 0 {
			t.Fatalf("Escape did not clear empty search: query=%q items=%d", d.live.Browse.Search.Query, len(d.live.Browse.VisibleRows()))
		}
	})

	t.Run("populated-toolbar-visual", func(t *testing.T) {
		for _, theme := range []string{"light", "dark"} {
			d := newFixtureDesktop(t, "history", theme)
			tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: theme == "dark"})
			tt.SetScale(2)
			tt.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
			saveEmptyShot(t, tt, "08-populated-toolbar-"+theme)
		}
	})
}

func TestHistoryPaneOmitsWarningBanner(t *testing.T) {
	d := newFixtureDesktop(t, "history", "light")
	l := newStaticLiveState()
	l.Browse.Loaded = true
	l.Browse.RequestedKey = d.live.Browse.QueryKey()
	l.Browse.DisplayedKey = l.Browse.RequestedKey
	l.Message = "操作未能确认完成。请刷新数据后检查结果。"
	l.Browse.Problem = "无法完成搜索。请稍后重试。"
	d.attachFixture(l)

	tt := ui.NewTesterWith(func() { d.view() }, 1120, 688, ui.TesterOptions{Dark: false})
	if tt.HasText(l.Message) {
		t.Fatalf("unexpected warning banner for live.message in history pane: %v", tt.Texts())
	}
	if tt.HasText(l.Browse.Problem) {
		t.Fatalf("unexpected warning banner for live.readError in history pane: %v", tt.Texts())
	}
}
