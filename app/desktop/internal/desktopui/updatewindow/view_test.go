package updatewindow

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestUpdateWindowFollowsModelAndReportsActions(t *testing.T) {
	model := ui.NewSignal(Model{Stage: StageChecking})
	var actions []Action
	tt := ui.NewTester(func() {
		render("zh-CN", model.Get, func(action Action) {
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
