package updatewindow

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func TestUpdateWindowFollowsModelAndReportsActions(t *testing.T) {
	model := ui.NewSignal(Model{Stage: StageChecking})
	var actions []Action
	tt := ui.NewTester(func() {
		render("zh-CN", "Unic", model.Get, func(action Action) {
			actions = append(actions, action)
			if action == ActionToggleAutomaticDownloads {
				current := model.Peek()
				current.AutomaticDownloads = !current.AutomaticDownloads
				model.Set(current)
			}
		})
	}, 600, 430)
	if !tt.HasText("正在检查更新…") {
		t.Fatal("initial check message is missing")
	}
	model.Set(Model{Stage: StageAvailable, Version: "2.0.0", Notes: "Release notes"})
	tt.Frame()
	if !tt.HasText("新版本 2.0.0 可用") || !tt.HasText("Release notes") {
		t.Fatalf("update offer did not appear: %v", tt.Texts())
	}
	if err := tt.Click("后台下载更新"); err != nil {
		t.Fatal(err)
	}
	if !model.Peek().AutomaticDownloads || len(actions) != 1 || actions[0] != ActionToggleAutomaticDownloads {
		t.Fatalf("preference callback did not update the model: actions=%v model=%+v", actions, model.Peek())
	}
	tt.Key(0, ui.KeyEscape)
	if len(actions) != 2 || actions[1] != ActionLater {
		t.Fatalf("Escape did not defer the update: %v", actions)
	}

	model.Set(Model{Stage: StageInstalling})
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if len(actions) != 2 || !tt.HasText("正在安装…") {
		t.Fatalf("installation must keep its window open: actions=%v texts=%v", actions, tt.Texts())
	}
}

func TestUpdateDialogSizesAndIdentity(t *testing.T) {
	for _, lang := range []string{"zh-CN", "en", "ja", "de", "ru", "pt-BR"} {
		for _, dark := range []bool{false, true} {
			model := ui.NewSignal(Model{Stage: StageChecking})
			w, h := model.Peek().ContentSize()
			tt := ui.NewTesterWith(func() {
				render(lang, "Unic", model.Get, func(Action) {})
			}, float32(w), float32(h), ui.TesterOptions{Dark: dark})
			for _, m := range []Model{
				{Stage: StageAvailable, Version: "2.4.0-build.123"},
				{Stage: StageAvailable, Version: "2.4.0-build.123", Notes: strings.Repeat("Release notes\n", 60)},
				{Stage: StageDownloading}, {Stage: StageReady}, {Stage: StageInstalling},
				{Stage: StageFailed}, {Stage: StageCurrent}, {Stage: StageUnavailable},
			} {
				model.Set(m)
				w, h = m.ContentSize()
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
