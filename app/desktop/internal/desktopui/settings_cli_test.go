package desktopui

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cliinstall"
	engineapi "github.com/uniclipboard/unic/engine/api"
	config "github.com/uniclipboard/unic/internal/localconfig"
)

func newCLIInstallTestDesktop(t *testing.T, lang string) (*Desktop, *viewState, context.CancelFunc) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	d := newFixtureDesktop(t, "settings", "light")
	d.pending = nil
	cfg := config.Default()
	cfg.Desktop.Language = lang
	d.live = &liveState{
		ctx:           ctx,
		loaded:        true,
		loading:       true,
		key:           d.liveQueryKey(),
		config:        config.State{Config: cfg},
		results:       make(chan func(), 16),
		catalogueBase: map[string][]engineapi.HistorySearchCandidate{},
	}
	screen := &Desktop{d: d}
	screen.OpenFromPanel("settings:general")
	return screen, d, cancel
}

func TestCLIInstallSettingsStabilityAndStates(t *testing.T) {
	type reply struct {
		status cliinstall.Status
		err    error
	}
	for _, tc := range []struct {
		language string
		width    int
	}{
		{language: "zh-CN", width: 1100},
		{language: "en", width: 640},
	} {
		t.Run(tc.language, func(t *testing.T) {
			screen, d, cancel := newCLIInstallTestDesktop(t, tc.language)
			defer cancel()

			readGate := make(chan reply, 1)
			installGate := make(chan reply, 1)
			removeGate := make(chan reply, 1)
			var readCalls, installCalls, removeCalls atomic.Int32
			var copied string
			d.about.copyText = func(text string) error {
				copied = text
				return nil
			}

			screen.SetCLIInstallActions(
				func(ctx context.Context) (cliinstall.Status, error) {
					readCalls.Add(1)
					select {
					case r := <-readGate:
						return r.status, r.err
					case <-ctx.Done():
						return cliinstall.Status{}, ctx.Err()
					}
				},
				func(ctx context.Context) (cliinstall.Status, error) {
					installCalls.Add(1)
					select {
					case r := <-installGate:
						return r.status, r.err
					case <-ctx.Done():
						return cliinstall.Status{}, ctx.Err()
					}
				},
				func(ctx context.Context) (cliinstall.Status, error) {
					removeCalls.Add(1)
					select {
					case r := <-removeGate:
						return r.status, r.err
					case <-ctx.Done():
						return cliinstall.Status{}, ctx.Err()
					}
				},
			)

			view := ui.NewTesterWith(screen.View, float32(tc.width), 760, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
			defer view.Close()
			// Initial fast load must not flash unknown status below 120ms.
			if view.HasText(d.tr("状态未知")) {
				t.Fatalf("initial pending read flashed unknown status below 120ms: %v", view.Texts())
			}

			wait := func(cond func() bool) {
				t.Helper()
				deadline := time.Now().Add(2 * time.Second)
				for !cond() {
					if time.Now().After(deadline) {
						t.Fatal("timed out waiting for cliinstall worker")
					}
					time.Sleep(time.Millisecond)
				}
			}
			waitForCLIUpdate := func() {
				t.Helper()
				// The worker queues a result before posting the UI wake. Wait
				// until a frame has applied the CLI operation's result.
				wait(func() bool {
					if view.FrameRequested() {
						view.Frame()
					}
					return !d.cli.loading && !d.cli.mutating
				})
			}
			button := func(name string) ui.AccessInfo {
				t.Helper()
				node, ok := view.AccessByRole(ui.RoleButton, name)
				if !ok || node.Offscreen || node.Bounds.W <= 0 || node.Bounds.H <= 0 {
					t.Fatalf("button %q not visible: %+v", name, node)
				}
				return node
			}
			clickButton := func(name string) {
				t.Helper()
				b := button(name).Bounds
				view.ClickAt(ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2})
			}
			regionHash := func(rects ...ui.Rect) [32]byte {
				img := view.Image()
				h := sha256.New()
				for _, rect := range rects {
					x0, x1 := int(rect.X)+1, int(rect.X+rect.W)-1
					for y := int(rect.Y) + 1; y < int(rect.Y+rect.H)-1; y++ {
						start := img.PixOffset(x0, y)
						_, _ = h.Write(img.Pix[start : start+(x1-x0)*4])
					}
				}
				var out [32]byte
				copy(out[:], h.Sum(nil))
				return out
			}

			wait(func() bool { return readCalls.Load() == 1 })
			readGate <- reply{status: cliinstall.Status{Bin: "/tmp/user/.local/bin"}}
			waitForCLIUpdate()
			if !view.HasText(d.tr("未安装")) {
				t.Fatalf("expected not-installed pill, got %v", view.Texts())
			}

			refreshName := d.tr("刷新命令行状态")
			installName := d.tr("安装 unic 到本机 bin 目录")
			removeName := d.tr("移除")
			refreshBounds := button(refreshName).Bounds
			refreshPixels := regionHash(refreshBounds)

			// 1. Entry guard blocks activation while l.busy is true.
			d.live.busy = true
			clickButton(installName)
			if installCalls.Load() != 0 {
				t.Fatalf("install bypassed l.busy entry guard: %d", installCalls.Load())
			}
			d.live.busy = false

			// 2. Slow install obeys 120ms busy threshold, absorbs repeat clicks, and does not flicker refresh button.
			clickButton(installName)
			wait(func() bool { return installCalls.Load() == 1 })
			// ClickAt and Advance each render a 16 ms frame around the elapsed interval.
			view.Advance((119 - 2*16) * time.Millisecond)
			if node := button(installName); node.Disabled || node.Busy {
				t.Fatalf("install button flashed disabled=%v busy=%v below 120ms", node.Disabled, node.Busy)
			}
			if node := button(refreshName); node.Disabled || node.Busy || node.Bounds != refreshBounds || regionHash(refreshBounds) != refreshPixels {
				t.Fatal("unrelated refresh button flickered during <120ms install")
			}
			clickButton(installName) // Absorbed by entry guard.
			view.Advance(time.Millisecond)
			if node := button(installName); !node.Disabled || !node.Busy {
				t.Fatalf("expected busy+disabled install button at 120ms, got disabled=%v busy=%v", node.Disabled, node.Busy)
			}
			if installCalls.Load() != 1 {
				t.Fatalf("duplicate install click bypassed guard: %d", installCalls.Load())
			}

			installGate <- reply{status: cliinstall.Status{Bin: "/tmp/user/.local/bin", Installed: true, Complete: true}}
			waitForCLIUpdate()
			if !view.HasText(d.tr("已安装")) {
				t.Fatalf("expected installed pill after install, got %v", view.Texts())
			}
			if _, ok := view.AccessByRole(ui.RoleButton, removeName); !ok {
				t.Fatalf("expected remove button after complete install")
			}

			// 3. Transient refresh failure retains last known installed status.
			clickButton(refreshName)
			wait(func() bool { return readCalls.Load() == 2 })
			readGate <- reply{err: errors.New("temporary read failure")}
			waitForCLIUpdate()
			if !view.HasText(d.tr("已安装")) || !view.HasText(d.tr("命令行状态读取失败，请重试。")) {
				t.Fatalf("failed refresh did not retain status or show toast: %v", view.Texts())
			}

			// 4. Remove transitions cleanly back to 未安装 and 安装.
			clickButton(removeName)
			wait(func() bool { return removeCalls.Load() == 1 })
			// ClickAt and Advance each render a 16 ms frame around the elapsed interval.
			view.Advance((119 - 2*16) * time.Millisecond)
			if node := button(removeName); node.Disabled || node.Busy {
				t.Fatalf("remove button flashed disabled=%v busy=%v below 120ms", node.Disabled, node.Busy)
			}
			removeGate <- reply{status: cliinstall.Status{Bin: "/tmp/user/.local/bin"}}
			waitForCLIUpdate()
			if !view.HasText(d.tr("未安装")) {
				t.Fatalf("expected not-installed pill after remove, got %v", view.Texts())
			}

			// 5. Write/PATH failure shows persistent inline hint and npm CLI fallback.
			clickButton(installName)
			wait(func() bool { return installCalls.Load() == 2 })
			installGate <- reply{status: cliinstall.Status{Bin: "/tmp/user/.local/bin"}, err: errors.New("permission denied")}
			waitForCLIUpdate()
			if !view.HasText(d.tr("无法写入用户命令行目录或 PATH，请检查目录权限后重试，或改用 npm 全局安装：")) {
				t.Fatalf("expected persistent write failure guidance, got %v", view.Texts())
			}
			if !view.HasText("npm install -g @uniclipboard/cli") {
				t.Fatalf("expected npm fallback command after write failure, got %v", view.Texts())
			}

			// 6. Missing bundle with Installed==true keeps Remove enabled while disabling Install.
			clickButton(refreshName)
			wait(func() bool { return readCalls.Load() == 3 })
			readGate <- reply{
				status: cliinstall.Status{Bin: "/tmp/user/.local/bin", Installed: true},
				err:    &cliinstall.Problem{Kind: cliinstall.ErrMissingBundle, Detail: "/app/unic"},
			}
			waitForCLIUpdate()
			if !button(installName).Disabled {
				t.Fatal("install button must be disabled when bundle is missing")
			}
			if button(removeName).Disabled {
				t.Fatal("remove button must stay enabled when existing links are installed even if bundle is missing")
			}
			clickButton(removeName)
			wait(func() bool { return removeCalls.Load() == 2 })
			removeGate <- reply{status: cliinstall.Status{Bin: "/tmp/user/.local/bin"}}
			waitForCLIUpdate()

			// 7. Conflict displays conflicting path.
			clickButton(refreshName)
			wait(func() bool { return readCalls.Load() == 4 })
			readGate <- reply{
				status: cliinstall.Status{Bin: "/tmp/user/.local/bin"},
				err:    &cliinstall.Problem{Kind: cliinstall.ErrConflict, Detail: "/usr/local/bin/unic"},
			}
			waitForCLIUpdate()
			if !view.HasText(d.tr("检测到命令冲突")) {
				t.Fatalf("expected conflict pill, got %v", view.Texts())
			}
			if !hasSubstring(view.Texts(), "/usr/local/bin/unic") {
				t.Fatalf("expected conflict path in view texts, got %v", view.Texts())
			}

			// 8. Sandboxed package shows npm fallback and disables install.
			clickButton(refreshName)
			wait(func() bool { return readCalls.Load() == 5 })
			readGate <- reply{err: &cliinstall.Problem{Kind: cliinstall.ErrManagedPackage, Detail: "Flatpak"}}
			waitForCLIUpdate()
			if !view.HasText(d.tr("不支持自动安装")) || !button(installName).Disabled {
				t.Fatalf("expected disabled install for Flatpak: texts=%v", view.Texts())
			}
			if !view.HasText("npm install -g @uniclipboard/cli") {
				t.Fatalf("expected npm fallback command, got %v", view.Texts())
			}
			// The preceding removal toast covers Copy on the narrow layout.
			if err := view.Click(d.tr("关闭提示")); err != nil {
				t.Fatalf("dismiss CLI removal toast: %v", err)
			}
			if err := view.Click(d.tr("复制命令")); err != nil {
				t.Fatalf("click fallback copy button: %v", err)
			}
			if copied != "npm install -g @uniclipboard/cli" {
				t.Fatalf("copied fallback command = %q", copied)
			}

			// 9. macOS temporary mount prompts moving app to Applications.
			clickButton(refreshName)
			wait(func() bool { return readCalls.Load() == 6 })
			readGate <- reply{err: &cliinstall.Problem{Kind: cliinstall.ErrManagedPackage, Detail: "macOS"}}
			waitForCLIUpdate()
			if !view.HasText(d.tr("需移至应用程序")) || !button(installName).Disabled {
				t.Fatalf("expected macOS Applications prompt and disabled install: %v", view.Texts())
			}
			if !view.HasText(d.tr("当前正在临时磁盘映像或系统隔离位置运行 Unic。请先将 Unic 移动到“应用程序”文件夹后再安装命令行工具。")) {
				t.Fatalf("missing macOS Applications guidance: %v", view.Texts())
			}
		})
	}

	t.Run("unbound-host", func(t *testing.T) {
		screen, d, cancel := newCLIInstallTestDesktop(t, "zh-CN")
		defer cancel()
		view := ui.NewTesterWith(screen.View, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
		if view.HasText(d.tr("命令行工具")) {
			t.Fatalf("unbound host should not render disabled cli-install group: %v", view.Texts())
		}
	})
}

func hasSubstring(texts []string, sub string) bool {
	for _, s := range texts {
		if len(s) >= len(sub) {
			for i := 0; i <= len(s)-len(sub); i++ {
				if s[i:i+len(sub)] == sub {
					return true
				}
			}
		}
	}
	return false
}
