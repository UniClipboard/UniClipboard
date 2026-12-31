package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

// Failure inventory: a fallback caption row can push the matrix below the
// window top, hide caption actions, or cover the diagnostics and retry actions.
// Startup failure feedback can also duplicate the inline error in a toast.
// The software view proves layout and interaction, not native OS decoration.
func scenarioStartupChrome(t *testing.T) {
	t.Run("session/error", func(t *testing.T) {
		session := &desktopSession{dir: t.TempDir(), settings: config.Static(config.Config{
			Desktop: config.Desktop{Language: "zh-CN"},
		})}
		session.startFailed()
		tt := ui.NewTester(session.view, 920, 600)
		proof.Capture(t, tt)

		if !tt.HasText("无法启动应用。请检查数据目录和后台服务，然后重试。") {
			t.Fatal("startup failure must display the inline error")
		}
		if _, ok := tt.AccessByRole(ui.RoleAlert, ""); ok {
			t.Fatal("startup failure must not duplicate the inline error in a toast")
		}
		if err := tt.Click("分享诊断报告"); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for !tt.HasText("最近 24 小时内没有可分享的诊断记录。") {
			if time.Now().After(deadline) {
				t.Fatal("startup report must work without a daemon")
			}
			time.Sleep(time.Millisecond * 5)
			tt.Frame()
		}
		if tt.HasText("上传报告") {
			t.Fatal("empty snapshot offered an upload")
		}
		session.revision.Set(session.revision.Peek() + 1)
		tt.Advance(400 * time.Millisecond)
		if !tt.HasText("最近 24 小时内没有可分享的诊断记录。") {
			t.Fatal("startup refresh discarded the open report")
		}
		session.message = ""
		session.starting = true
		session.revision.Set(session.revision.Peek() + 1)
		tt.Advance(400 * time.Millisecond)
		if tt.HasText("最近 24 小时内没有可分享的诊断记录。") {
			t.Fatal("retry retained the old report")
		}
	})

	for _, platform := range []string{"windows", "linux", "darwin"} {
		for _, failed := range []bool{false, true} {
			name := platform + "/loading"
			if failed {
				name = platform + "/error"
			}
			t.Run(name, func(t *testing.T) {
				st := &preparingViewState{originAt: time.Now().Add(-2 * time.Second)}
				props := preparingViewProps{Lang: "zh-CN", Phase: "tray_request", StartedAt: time.Now().Add(-time.Second)}
				if failed {
					props.ErrorMessage = "无法启动应用。请检查后台服务，然后重试。"
				}
				var closed, retried, exported, shared int
				props.OnShare = func() { shared++ }
				props.OnRetry = func() { retried++ }
				props.OnExport = func() { exported++ }
				actions := windowchrome.Actions{Close: func() { closed++ }}
				body := func() {
					c := ui.Current()
					k := desktopkit.For(c.Theme().Dark)
					k.UiRoot(func() { renderPreparingView(k, st, props) })
				}
				tt := ui.NewTester(func() {
					switch platform {
					case "windows":
						windowchrome.View(actions, "zh-CN", func() { body() })
					case "linux":
						windowchrome.ViewWithLayout(actions, "zh-CN", []string{"close"}, nil, nil, func() { body() })
					case "darwin":
						windowchrome.NativeView(func() { body() })
					}
				}, 920, 600)
				tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 80})
				proof.Capture(t, tt)
				if st.rootBounds.Y != 0 || st.rootBounds.H != 600 {
					t.Fatalf("preparing matrix must fill the client area: %+v", st.rootBounds)
				}
				if platform != "darwin" {
					if button, ok := tt.AccessByRole(ui.RoleButton, "关闭"); !ok || button.Bounds.Y >= 48 {
						t.Fatalf("caption close action missing from top overlay: %+v", button)
					}
					if err := tt.Click("关闭"); err != nil || closed != 1 {
						t.Fatalf("caption close action: %v, calls=%d", err, closed)
					}
				}
				if failed {
					if err := tt.Click("分享诊断报告"); err != nil || shared != 1 {
						t.Fatalf("share startup report: %v", err)
					}
				}
				if err := tt.Click("导出诊断日志"); err != nil || exported != 1 {
					t.Fatalf("diagnostics action: %v, calls=%d", err, exported)
				}
				if failed {
					if err := tt.Click("重试"); err != nil || retried != 1 {
						t.Fatalf("retry action: %v, calls=%d", err, retried)
					}
				}
			})
		}
	}
}
