package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
)

// Failure inventory: a fallback caption row can push the matrix below the
// window top, hide caption actions, or cover the diagnostics and retry actions.
// The software view proves layout and interaction, not native OS decoration.
func scenarioStartupChrome(t *testing.T) {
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
				var closed, retried, exported int
				props.OnRetry = func() { retried++ }
				props.OnExport = func() { exported++ }
				actions := windowchrome.Actions{Close: func() { closed++ }}
				body := func(c *ui.Context) {
					k := desktopkit.For(c.Theme().Dark)
					k.UiRoot(c, func() { renderPreparingView(c, k, st, props) })
				}
				tt := ui.NewTester(func(c *ui.Context) {
					switch platform {
					case "windows":
						windowchrome.View(c, actions, "zh-CN", func() { body(c) })
					case "linux":
						windowchrome.ViewWithLayout(c, actions, "zh-CN", []string{"close"}, nil, nil, func() { body(c) })
					case "darwin":
						windowchrome.NativeView(c, func() { body(c) })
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
