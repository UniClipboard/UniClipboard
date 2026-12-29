package main

import (
	"runtime"
	"strings"
	"testing"

	"github.com/uniclipboard/unic/internal/desktopkeys"
	config "github.com/uniclipboard/unic/internal/localconfig"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/setupui"
)

// Failure inventory: see docs/exec/0026-first-install-setup.md. This exercises
// the actual renderer with semantic controls, without native windows or secrets.
func scenarioSetupPages(t *testing.T) {
	eachGUITheme(t, func(t *testing.T, dark bool) {
		t.Run("welcome-resize", func(t *testing.T) {
			view := ui.NewTesterWith(func() {
				setupui.Render(setupui.Model{Stage: "welcome"}, &setupui.Fields{}, setupui.Actions{})
			}, 780, 540, ui.TesterOptions{Dark: dark, ReduceMotion: true})
			t.Cleanup(view.Close)
			proof.Capture(t, view)
			checkPage := func(title string) {
				t.Helper()
				view.Frame()
				if !view.HasExactText(title) {
					t.Fatalf("expected welcome page %q, got %q", title, view.Texts())
				}
			}
			view.Resize(600, 480)
			guiClick(t, view, "继续")
			checkPage("多设备同步，跨网也可用")
			view.Resize(780, 540)
			checkPage("多设备同步，跨网也可用")
			guiClick(t, view, "上一步")
			checkPage("一切就绪")
			guiClick(t, view, "继续")
			checkPage("多设备同步，跨网也可用")
		})
		if runtime.GOOS == "darwin" {
			for _, tc := range []struct {
				name string
				keys []string
				want string
			}{
				{"default", nil, "⌃⌘V"}, {"custom", []string{"alt+f8"}, "⌥F8"}, {"disabled", []string{}, ""}, {"hold", []string{"hold:alt:2s"}, "长按 ⌥ 2 秒"},
			} {
				t.Run("accessibility-"+tc.name, func(t *testing.T) {
					cfg := config.Default().Desktop
					if tc.keys != nil {
						cfg.Shortcuts = map[string][]string{desktopkeys.TogglePanel: tc.keys}
					}
					m := setupui.Model{Stage: "accessibility", AccessibilityGranted: true, Language: "zh-CN", Shortcuts: setupui.HintsFor(cfg, "zh-CN")}
					fields := setupui.Fields{}
					view := ui.NewTesterWith(func() { setupui.Render(m, &fields, setupui.Actions{}) }, 640, 560, ui.TesterOptions{Dark: dark})
					proof.Capture(t, view)
					if m.Shortcuts.Panel != tc.want || (tc.want != "" && !view.HasExactText(tc.want)) || (tc.want == "" && view.HasExactText("打开快捷面板")) {
						t.Fatalf("unexpected setup hint for %s: %q", tc.name, view.Texts())
					}
				})
			}
		}
		for _, stage := range []string{"welcome", "welcome-detecting", "welcome-none", "welcome-error", "confirm", "invalid", "password", "conflict", "credentials", "import", "verify", "stopping", "complete", "complete-retry", "partial", "cancelled", "failed"} {
			t.Run(stage, func(t *testing.T) {
				fields := setupui.Fields{}
				count := 0
				action := func() { count++ }
				model := setupui.Model{Stage: stage, Source: "/synthetic/v1", Found: true, Progress: desktopmodel.MigrationProgress{Stage: stage, Processed: 3, Total: 5}, Report: desktopmodel.MigrationReport{Imported: 2, Skipped: 1, Failed: 1, MissingParts: 2, Verified: 3, VerificationFailed: 1}}
				if runtime.GOOS == "darwin" {
					model.Shortcuts = setupui.HintsFor(config.Default().Desktop, "zh-CN")
				}
				if strings.HasPrefix(stage, "welcome-") {
					model.Stage = "welcome"
				}
				if stage == "welcome-detecting" {
					model.Detecting = true
				}
				if stage == "welcome-none" {
					model.Found = false
				}
				if stage == "welcome-error" {
					model.Error = "无法检查 v1 数据。请重试或手动选择目录。"
				}
				if stage == "complete-retry" {
					model.Stage = "complete"
					model.Report.Imported = 0
					model.Report.Skipped = 5
					model.Report.Verified = 5
				}
				if stage != "partial" {
					model.Report.Failed, model.Report.MissingParts, model.Report.VerificationFailed = 0, 0, 0
				}
				if stage == "invalid" {
					model.Error = "这个目录不是受支持的 v1 数据目录。请选择其他目录。"
				}
				if stage == "password" {
					model.Error = "口令不正确。请重试。"
					fields.Passphrase = "synthetic-password"
				}
				actions := setupui.Actions{Begin: action, Redetect: action, Pick: action, Start: action, Unlock: action, Stop: action, Enter: action}
				view := ui.NewTesterWith(func() { setupui.Render(model, &fields, actions) }, 780, 540, ui.TesterOptions{Dark: dark})
				proof.Capture(t, view)
				expected := map[string]string{"welcome": "开始使用", "confirm": "开始迁移", "invalid": "暂不迁移", "password": "解锁并继续", "conflict": "重试", "credentials": "停止迁移", "import": "停止迁移", "verify": "停止迁移", "complete": "开始使用", "partial": "不再迁移，进入应用", "cancelled": "继续迁移", "failed": "重试"}[stage]
				if strings.HasPrefix(stage, "welcome-") {
					expected = "开始使用"
				}
				if stage == "complete-retry" {
					expected = "开始使用"
				}
				if expected != "" {
					if model.Stage == "welcome" {
						for range 6 {
							guiClick(t, view, "继续")
							view.Frame()
						}
					}
					guiClick(t, view, expected)
					if count != 1 {
						t.Fatal("action not dispatched")
					}
				}
				if stage == "stopping" {
					if _, ok := view.AccessByRole(ui.RoleButton, "不再迁移，进入应用"); ok {
						t.Fatal("can enter before safe stop")
					}
				}
				if stage == "partial" {
					if _, ok := view.AccessByRole(ui.RoleButton, "开始使用"); ok {
						t.Fatal("partial shown as complete")
					}
				}
			})
		}
	})
}
