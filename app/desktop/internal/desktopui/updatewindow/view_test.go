package updatewindow

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func TestUpdateWindowFollowsModelAndReportsActions(t *testing.T) {
	model := ui.NewSignal(desktopmodel.UpdateState{Stage: desktopmodel.UpdateChecking})
	var actions []desktopmodel.UpdateAction
	tt := ui.NewTester(func() {
		render("zh-CN", "Unic", model.Get, func(action desktopmodel.UpdateAction) {
			actions = append(actions, action)
			if action == desktopmodel.UpdateToggleAutomaticDownloads {
				current := model.Peek()
				current.AutomaticDownloads = !current.AutomaticDownloads
				model.Set(current)
			}
		})
	}, 600, 430)
	if !tt.HasText("正在检查更新…") {
		t.Fatal("initial check message is missing")
	}
	model.Set(desktopmodel.UpdateState{Stage: desktopmodel.UpdateAvailable, Version: "2.0.0", Notes: "Release notes"})
	tt.Frame()
	if !tt.HasText("新版本 2.0.0 可用") || !tt.HasText("Release notes") {
		t.Fatalf("update offer did not appear: %v", tt.Texts())
	}
	if err := tt.Click("后台下载更新"); err != nil {
		t.Fatal(err)
	}
	if !model.Peek().AutomaticDownloads || len(actions) != 1 || actions[0] != desktopmodel.UpdateToggleAutomaticDownloads {
		t.Fatalf("preference callback did not update the model: actions=%v model=%+v", actions, model.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	if len(actions) != 2 || actions[1] != desktopmodel.UpdateLater {
		t.Fatalf("Escape did not defer the update: %v", actions)
	}

	model.Set(desktopmodel.UpdateState{Stage: desktopmodel.UpdateInstalling})
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if len(actions) != 2 || !tt.HasText("正在安装…") {
		t.Fatalf("installation must keep its window open: actions=%v texts=%v", actions, tt.Texts())
	}
}

func TestUpdateDialogSizesAndIdentity(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en", "ja", "de", "ru", "pt-BR"} {
		for _, dark := range []bool{false, true} {
			model := ui.NewSignal(desktopmodel.UpdateState{Stage: desktopmodel.UpdateChecking})
			w, h := ContentSize(model.Peek())
			tt := ui.NewTesterWith(func() {
				render(lang, "Unic", model.Get, func(desktopmodel.UpdateAction) {})
			}, float32(w), float32(h), ui.TesterOptions{Dark: dark})
			for _, m := range []desktopmodel.UpdateState{
				{Stage: desktopmodel.UpdateAvailable, Version: "2.4.0-build.123"},
				{Stage: desktopmodel.UpdateAvailable, Version: "2.4.0-build.123", Notes: strings.Repeat("Release notes\n", 60)},
				{Stage: desktopmodel.UpdateDownloading}, {Stage: desktopmodel.UpdateReady}, {Stage: desktopmodel.UpdateInstalling},
				{Stage: desktopmodel.UpdateFailed}, {Stage: desktopmodel.UpdateCurrent}, {Stage: desktopmodel.UpdateUnavailable},
			} {
				model.Set(m)
				w, h = ContentSize(m)
				tt.Resize(float32(w), float32(h))
				tt.Frame()
				if !tt.HasText("Unic") || !strings.Contains(Title(lang, "Unic"), "Unic") {
					t.Fatalf("%s stage %d missing application name", lang, m.Stage)
				}
				if m.Notes == "" && h > 220 || m.Notes != "" && h < 350 {
					t.Fatalf("stage %d unexpected height %d", m.Stage, h)
				}
				translate := func(s string) string { return i18n.Translate(lang, s) }
				_, buttons := presentation(m, translate)
				for _, b := range buttons {
					r, ok := tt.Find(translate(b.label))
					if !ok || r.X < 0 || r.Y < 0 || r.X+r.W > float32(w) || r.Y+r.H > float32(h) {
						t.Fatalf("%s stage %d button %s outside %dx%d: %+v", lang, m.Stage, b.action, w, h, r)
					}
				}
			}
		}
	}
}

func TestDownloadProgress(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en", "de", "ru", "ja", "pt-BR"} {
		m := desktopmodel.UpdateState{Stage: desktopmodel.UpdateDownloading, Total: 400}
		model := ui.NewSignal(m)
		tt := ui.NewTester(func() { render(lang, "Unic", model.Get, func(desktopmodel.UpdateAction) {}) }, 420, 108)
		label := i18n.Translate(lang, "正在下载更新…")
		var bounds ui.Rect
		for _, percent := range []int64{0, 25, 75, 0, 100} {
			m.Received = 4 * percent
			model.Set(m)
			tt.Frame()
			bar, ok := tt.AccessByRole(ui.RoleProgress, label)
			if !ok || bar.Now != float64(percent)/100 || !tt.HasText(fmt.Sprintf("%s  %d%%", label, percent)) {
				t.Fatalf("%s %d%%: %+v %v", lang, percent, bar, tt.Texts())
			}
			if bounds.W != 0 && bounds != bar.Bounds {
				t.Fatalf("%s progress moved", lang)
			}
			bounds = bar.Bounds
		}
	}
}
