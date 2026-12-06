package setupui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/setupflow"
)

func TestAccessibilityStagePendingAndGranted(t *testing.T) {
	for _, size := range [][2]int{{780, 540}, {640, 560}} {
		for _, dark := range []bool{false, true} {
			fields := Fields{}
			opened, skipped, entered := 0, 0, 0
			actions := Actions{
				StartAccessibilityGuide: func() { opened++ },
				SkipAccessibility:       func() { skipped++ },
				Enter:                   func() { entered++ },
			}

			pending := ui.NewTesterWith(func(c *ui.Context) {
				Render(c, Model{Stage: "accessibility"}, &fields, actions)
			}, size[0], size[1], ui.TesterOptions{Dark: dark})

			if _, ok := pending.AccessByRole(ui.RoleText, "开启自动粘贴"); !ok {
				t.Fatalf("size=%v dark=%v missing pending heading", size, dark)
			}
			if _, ok := pending.AccessByRole(ui.RoleText, "一步完成开启"); !ok {
				t.Fatalf("size=%v dark=%v missing left drag diagram card", size, dark)
			}
			if err := pending.Click("去开启"); err != nil {
				t.Fatalf("size=%v dark=%v click open: %v", size, dark, err)
			}
			if opened != 1 {
				t.Fatalf("opened = %d, want 1", opened)
			}
			if err := pending.Click("以后再说"); err != nil {
				t.Fatalf("size=%v dark=%v click skip: %v", size, dark, err)
			}
			if skipped != 1 {
				t.Fatalf("skipped = %d, want 1", skipped)
			}

			granted := ui.NewTesterWith(func(c *ui.Context) {
				Render(c, Model{Stage: "accessibility", AccessibilityGranted: true}, &fields, actions)
			}, size[0], size[1], ui.TesterOptions{Dark: dark})

			if _, ok := granted.AccessByRole(ui.RoleText, "已准备就绪"); !ok {
				t.Fatalf("size=%v dark=%v missing granted heading", size, dark)
			}
			if _, ok := granted.AccessByRole(ui.RoleText, "辅助功能已开启"); !ok {
				t.Fatalf("size=%v dark=%v missing granted card", size, dark)
			}
			if err := granted.Click("开始使用"); err != nil {
				t.Fatalf("size=%v dark=%v click enter: %v", size, dark, err)
			}
			if entered != 1 {
				t.Fatalf("entered = %d, want 1", entered)
			}

			entering := ui.NewTesterWith(func(c *ui.Context) {
				Render(c, Model{Stage: "accessibility", Entering: true}, &fields, actions)
			}, size[0], size[1], ui.TesterOptions{Dark: dark})
			if _, ok := entering.AccessByRole(ui.RoleText, "正在启动应用…"); !ok {
				t.Fatalf("size=%v dark=%v missing starting feedback while entering", size, dark)
			}
		}
	}
}

func TestFloatingGuideHUDRenderAndActions(t *testing.T) {
	for _, dark := range []bool{false, true} {
		closed, skipped, returned := 0, 0, 0
		actions := GuideActions{
			Close:  func() { closed++ },
			Skip:   func() { skipped++ },
			Return: func() { returned++ },
		}

		rightView := ui.NewTesterWith(func(c *ui.Context) {
			RenderAccessibilityGuide(c, GuideModel{
				DockSide: GuideDockRight,
				AppPath:  "/Applications/Unic.app",
			}, actions)
		}, guidePanelWidth, guidePanelHeight, ui.TesterOptions{Dark: dark})

		if _, ok := rightView.AccessByRole(ui.RoleText, "拖入左侧列表"); !ok {
			t.Fatalf("dark=%v missing right-dock title", dark)
		}
		if _, ok := rightView.AccessByRole(ui.RoleText, "按住拖进左侧"); !ok {
			t.Fatalf("dark=%v missing right-dock hint", dark)
		}
		if err := rightView.Click("跳过"); err != nil {
			t.Fatalf("dark=%v click skip: %v", dark, err)
		}
		if skipped != 1 {
			t.Fatalf("skipped = %d, want 1", skipped)
		}
		if err := rightView.Click("关闭"); err != nil {
			t.Fatalf("dark=%v click close: %v", dark, err)
		}
		if closed != 1 {
			t.Fatalf("closed = %d, want 1", closed)
		}

		leftView := ui.NewTesterWith(func(c *ui.Context) {
			RenderAccessibilityGuide(c, GuideModel{
				DockSide: GuideDockLeft,
				AppPath:  "/Applications/Unic.app",
			}, actions)
		}, guidePanelWidth, guidePanelHeight, ui.TesterOptions{Dark: dark})

		if _, ok := leftView.AccessByRole(ui.RoleText, "拖入右侧列表"); !ok {
			t.Fatalf("dark=%v missing left-dock title", dark)
		}

		grantedView := ui.NewTesterWith(func(c *ui.Context) {
			RenderAccessibilityGuide(c, GuideModel{
				DockSide: GuideDockRight,
				Granted:  true,
			}, actions)
		}, guidePanelWidth, guidePanelHeight, ui.TesterOptions{Dark: dark})

		if _, ok := grantedView.AccessByRole(ui.RoleText, "已开启"); !ok {
			t.Fatalf("dark=%v missing granted HUD title", dark)
		}
		if err := grantedView.Click("返回 Unic"); err != nil {
			t.Fatalf("dark=%v click return: %v", dark, err)
		}
		if returned != 1 {
			t.Fatalf("returned = %d, want 1", returned)
		}
	}
}

func TestComputeGuidePlacementDockAndFlip(t *testing.T) {
	workArea := GuideRect{X: 0, Y: 28, W: 1440, H: 872}

	// Centered System Settings → docks to the right with 14px gap.
	centered := GuideRect{X: 280, Y: 180, W: 620, H: 468}
	p := computeGuidePlacement(centered, workArea, guidePanelWidth, guidePanelHeight)
	if p.DockSide != GuideDockRight {
		t.Fatalf("centered DockSide = %q, want %q", p.DockSide, GuideDockRight)
	}
	if wantX := centered.X + centered.W + guidePanelGap; p.X != wantX {
		t.Fatalf("centered X = %d, want %d", p.X, wantX)
	}
	if wantY := centered.Y + (centered.H-guidePanelHeight)/2; p.Y != wantY {
		t.Fatalf("centered Y = %d, want %d", p.Y, wantY)
	}

	// System Settings pushed near right screen edge → auto-flips to the left.
	nearRight := GuideRect{X: 780, Y: 180, W: 620, H: 468}
	flipped := computeGuidePlacement(nearRight, workArea, guidePanelWidth, guidePanelHeight)
	if flipped.DockSide != GuideDockLeft {
		t.Fatalf("nearRight DockSide = %q, want %q", flipped.DockSide, GuideDockLeft)
	}
	if wantX := nearRight.X - guidePanelWidth - guidePanelGap; flipped.X != wantX {
		t.Fatalf("nearRight X = %d, want %d", flipped.X, wantX)
	}
}

func TestScreenAccessibilityStepFlow(t *testing.T) {
	flow, err := setupflow.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open setupflow: %v", err)
	}

	entered := 0
	var lastDiscard bool
	screen := New(flow, "zh-CN", false, func(discard bool) {
		entered++
		lastDiscard = discard
	})
	// Simulate detection finished with no v1 data.
	screen.model.Detecting = false
	screen.model.Found = false

	granted := false
	focused := 0
	closedGuide := 0
	var fireGranted func()
	screen.SetAccessibilityHooks(AccessibilityHooks{
		Check: func() bool { return granted },
		OpenGuide: func(_ string, _ *boardui.ColorTheme, onGranted, _ func()) (func(), error) {
			fireGranted = onGranted
			return func() { closedGuide++ }, nil
		},
		FocusHost: func() { focused++ },
	})

	// Beginning from Welcome with Accessibility not yet granted enters the optional stage.
	screen.begin()
	if screen.model.Stage != "accessibility" {
		t.Fatalf("stage after begin = %q, want accessibility", screen.model.Stage)
	}
	if entered != 0 {
		t.Fatalf("entered = %d before accessibility step, want 0", entered)
	}

	// Starting the guide opens the companion window; granting transitions to ready and focuses host.
	screen.startAccessibilityGuide()
	if !screen.model.AccessibilityGuiding {
		t.Fatal("expected AccessibilityGuiding = true")
	}
	granted = true
	fireGranted()
	screen.poll()
	if !screen.model.AccessibilityGranted {
		t.Fatal("expected AccessibilityGranted = true after grant event")
	}
	if focused != 1 {
		t.Fatalf("focused = %d, want 1", focused)
	}

	// Completing from granted stage dismisses guide and enters the app.
	screen.finishEnter(screen.pendingDiscard)
	if entered != 1 || lastDiscard {
		t.Fatalf("entered=%d discard=%v, want entered=1 discard=false", entered, lastDiscard)
	}
	if closedGuide != 1 {
		t.Fatalf("closedGuide = %d, want 1", closedGuide)
	}
}

func TestScreenAccessibilityDismissedAllowsRetry(t *testing.T) {
	flow, err := setupflow.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open setupflow: %v", err)
	}
	screen := New(flow, "zh-CN", false, func(bool) {})
	screen.model.Detecting = false
	screen.model.Found = false

	opens := 0
	var fireClosed func()
	screen.SetAccessibilityHooks(AccessibilityHooks{
		Check: func() bool { return false },
		OpenGuide: func(_ string, _ *boardui.ColorTheme, _, onClosed func()) (func(), error) {
			opens++
			fireClosed = onClosed
			return func() {}, nil
		},
	})

	screen.begin()
	screen.startAccessibilityGuide()
	if opens != 1 {
		t.Fatalf("opens = %d, want 1", opens)
	}

	// Closing the floating guide without granting marks it not enabled and allows retry.
	fireClosed()
	screen.poll()
	if screen.model.AccessibilityGuiding {
		t.Fatal("expected AccessibilityGuiding = false after close")
	}
	if !screen.model.AccessibilityDismissed {
		t.Fatal("expected AccessibilityDismissed = true after close without grant")
	}

	fields := Fields{}
	retried := 0
	view := ui.NewTesterWith(func(c *ui.Context) {
		Render(c, screen.model, &fields, Actions{StartAccessibilityGuide: func() { retried++ }, SkipAccessibility: func() {}})
	}, 780, 540, ui.TesterOptions{})
	if _, ok := view.AccessByRole(ui.RoleText, "未开启"); !ok {
		t.Fatal("expected 未开启 status pill after closing guide without grant")
	}
	if err := view.Click("重新开启"); err != nil {
		t.Fatalf("click retry button: %v", err)
	}
	if retried != 1 {
		t.Fatalf("retried = %d, want 1", retried)
	}

	// Calling startAccessibilityGuide again opens a fresh guide session.
	screen.startAccessibilityGuide()
	if opens != 2 || screen.model.AccessibilityDismissed {
		t.Fatalf("opens=%d dismissed=%v, want opens=2 dismissed=false", opens, screen.model.AccessibilityDismissed)
	}
}

func TestScreenAccessibilityStepSkippedWhenAlreadyGranted(t *testing.T) {
	flow, err := setupflow.Open(t.TempDir())
	if err != nil {
		t.Fatalf("open setupflow: %v", err)
	}
	entered := 0
	screen := New(flow, "zh-CN", false, func(bool) { entered++ })
	screen.model.Detecting = false
	screen.model.Found = false
	screen.SetAccessibilityHooks(AccessibilityHooks{
		Check: func() bool { return true },
	})

	screen.begin()
	if entered != 1 {
		t.Fatalf("entered = %d when already granted, want 1", entered)
	}
}
