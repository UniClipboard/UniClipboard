package setupui

import (
	"runtime"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/internal/v1migration"
)

func TestWelcomeShowcaseScenes(t *testing.T) {
	fields := Fields{}
	begun := 0
	view := ui.NewTesterWith(func() {
		Render(Model{Stage: "welcome", Found: true}, &fields, Actions{Begin: func() { begun++ }})
	}, 920, 600, ui.TesterOptions{})

	if _, ok := view.AccessByRole(ui.RoleText, "一切就绪"); !ok {
		t.Fatal("welcome ready heading missing")
	}
	// Users must step through the onboarding pages; "开始使用" is absent on page 0.
	if _, ok := view.AccessByRole(ui.RoleButton, "开始使用"); ok {
		t.Fatal("begin button should not be shown on page 0 before finishing onboarding")
	}

	// Step through all 6 core feature pages via "继续".
	expectedTitles := []string{
		"多设备同步，跨网也可用",
		"横跨 6 端，全平台可用",
		"Quick Panel，追求高效",
		"悬浮模式，复制堆叠粘贴出栈",
		"插件系统，定制剪贴板",
		"隐私与透明，清清楚楚",
	}
	for i, want := range expectedTitles {
		if err := view.Click("继续"); err != nil {
			t.Fatalf("advance to page %d: %v", i+1, err)
		}
		view.Frame()
		if _, ok := view.AccessByRole(ui.RoleText, want); !ok {
			t.Fatalf("page %d heading %q missing", i+1, want)
		}
		if i == 1 {
			if err := view.Click("CLI"); err != nil {
				t.Fatalf("click CLI satellite on page 2: %v", err)
			}
			view.Frame()
		}
		if i == 4 {
			if err := view.Click("本地 OCR"); err != nil {
				t.Fatalf("click OCR plugin chip on page 5: %v", err)
			}
			view.Frame()
		}
	}

	// Final page primary CTA dispatches Begin.
	if err := view.Click("开始使用"); err != nil {
		t.Fatalf("click final begin: %v", err)
	}
	if begun != 1 {
		t.Fatalf("final begin action count = %d, want 1", begun)
	}

	// Step back via "上一步".
	if err := view.Click("上一步"); err != nil {
		t.Fatalf("click prev: %v", err)
	}
	view.Frame()
	if _, ok := view.AccessByRole(ui.RoleText, "插件系统，定制剪贴板"); !ok {
		t.Fatal("did not return to plugins page")
	}
}

func TestWelcomeMigrationPromptModal(t *testing.T) {
	fields := Fields{}
	confirmed, skipped := 0, 0
	view := ui.NewTesterWith(func() {
		Render(Model{Stage: "welcome", Found: true, Source: "/synthetic/v1", MigrationPromptOpen: true}, &fields, Actions{
			ConfirmMigration: func() { confirmed++ },
			SkipMigration:    func() { skipped++ },
		})
	}, 920, 600, ui.TesterOptions{})

	if !view.HasText("检测到 Unic v1 数据") {
		t.Fatalf("v1 migration prompt title missing: %v", view.Texts())
	}
	if err := view.Click("迁移旧数据"); err != nil {
		t.Fatalf("click confirm migration: %v", err)
	}
	if confirmed != 1 {
		t.Fatalf("confirmed = %d, want 1", confirmed)
	}

	viewSkip := ui.NewTesterWith(func() {
		Render(Model{Stage: "welcome", Found: true, Source: "/synthetic/v1", MigrationPromptOpen: true}, &fields, Actions{
			ConfirmMigration: func() { confirmed++ },
			SkipMigration:    func() { skipped++ },
		})
	}, 920, 600, ui.TesterOptions{})

	if err := viewSkip.Click("暂不迁移，直接进入"); err != nil {
		t.Fatalf("click skip migration: %v", err)
	}
	if skipped != 1 {
		t.Fatalf("skipped = %d, want 1", skipped)
	}
}

func TestScreenBeginPromptsBeforeMigration(t *testing.T) {
	entered := 0
	discarded := false
	s := &Screen{
		model: Model{Stage: "welcome", Found: true, Source: "/synthetic/v1"},
		enter: func(discard bool) {
			entered++
			discarded = discard
		},
	}

	// Found v1 -> opens confirmation modal instead of jumping straight into migration.
	s.begin()
	if !s.model.MigrationPromptOpen {
		t.Fatal("expected MigrationPromptOpen=true when v1 data is found")
	}
	if s.model.Stage != "welcome" || entered != 0 {
		t.Fatalf("stage=%q entered=%d, want welcome and 0", s.model.Stage, entered)
	}

	// Choosing "skip" closes modal and enters the main app directly.
	s.skipMigration()
	if s.model.MigrationPromptOpen {
		t.Fatal("expected MigrationPromptOpen=false after skipMigration")
	}
	if entered != 1 || !discarded {
		t.Fatalf("entered=%d discarded=%v, want 1 and true", entered, discarded)
	}

	// When no v1 data is found, begin enters the app directly without prompting.
	sNoV1 := &Screen{
		model: Model{Stage: "welcome", Found: false},
		enter: func(bool) { entered++ },
	}
	sNoV1.begin()
	if sNoV1.model.MigrationPromptOpen || entered != 2 {
		t.Fatalf("prompt=%v entered=%d, want false and 2", sNoV1.model.MigrationPromptOpen, entered)
	}
}

func TestMigrationScopeAndResponsiveLayouts(t *testing.T) {
	for _, size := range [][2]int{{780, 540}, {640, 560}} {
		for _, dark := range []bool{false, true} {
			fields := Fields{Passphrase: "secret"}
			started, unlocked, picked := 0, 0, 0
			actions := Actions{
				Begin:    func() {},
				Redetect: func() {},
				Pick:     func() { picked++ },
				Start:    func() { started++ },
				Unlock:   func() { unlocked++ },
				Stop:     func() {},
				Enter:    func() {},
			}

			confirm := ui.NewTesterWith(func() {
				Render(Model{Stage: "confirm", Source: "/synthetic/v1", Found: true}, &fields, actions)
			}, float32(size[0]), float32(size[1]), ui.TesterOptions{Dark: dark})
			for _, label := range []string{"收藏", "兼容的设置", "设备身份", "其他设备需升级到 v2 后重新配对"} {
				if _, ok := confirm.AccessByRole(ui.RoleText, label); !ok {
					t.Fatalf("size=%v dark=%v missing confirm scope text %q", size, dark, label)
				}
			}
			if err := confirm.Click("开始迁移"); err != nil {
				t.Fatalf("click start at %v: %v", size, err)
			}
			if started != 1 {
				t.Fatalf("start count = %d, want 1", started)
			}

			pass := ui.NewTesterWith(func() {
				Render(Model{Stage: "password", Source: "/synthetic/v1", Error: "无法解锁旧数据。请核对 v1 口令后重试。"}, &fields, actions)
			}, float32(size[0]), float32(size[1]), ui.TesterOptions{Dark: dark})
			if _, ok := pass.AccessByRole(ui.RoleAlert, "无法解锁旧数据。请核对 v1 口令后重试。"); !ok {
				t.Fatalf("size=%v dark=%v missing passphrase alert", size, dark)
			}
			if err := pass.Click("重试系统凭据"); err != nil {
				t.Fatalf("click retry credentials: %v", err)
			}
			if started != 2 {
				t.Fatalf("retry credentials did not call Start")
			}
			if err := pass.Click("解锁并继续"); err != nil {
				t.Fatalf("click unlock: %v", err)
			}
			if unlocked != 1 {
				t.Fatalf("unlock count = %d, want 1", unlocked)
			}

			failed := ui.NewTesterWith(func() {
				Render(Model{Stage: "failed", Source: "/synthetic/v1", Report: v1migration.Report{Status: "failed", Imported: 2}}, &fields, actions)
			}, float32(size[0]), float32(size[1]), ui.TesterOptions{Dark: dark})
			if err := failed.Click("选择其他目录"); err != nil {
				t.Fatalf("click pick from failed: %v", err)
			}
			if picked != 1 {
				t.Fatalf("pick count = %d, want 1", picked)
			}
		}
	}
}

func TestMacIntegratedCaptionClearance(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS-integrated traffic-light band applies on darwin only")
	}
	for _, size := range [][2]int{{780, 540}, {640, 560}} {
		fields := Fields{}
		confirm := ui.NewTesterWith(func() {
			Render(Model{Stage: "confirm", Source: "/synthetic/v1", Found: true}, &fields, Actions{Start: func() {}, Enter: func() {}, Pick: func() {}})
		}, float32(size[0]), float32(size[1]), ui.TesterOptions{})
		confirm.SetTitleBar(ui.TitleBar{Height: 52, Left: 80})
		confirm.Frame()

		checkLabel := "从 v1 迁移历史"
		if size[0] < int(compactBreakpoint) {
			checkLabel = "确认目录与范围"
		}
		node, ok := confirm.AccessByRole(ui.RoleText, checkLabel)
		if !ok {
			t.Fatalf("size=%v missing %q", size, checkLabel)
		}
		if node.Bounds.Y < 42 {
			t.Fatalf("size=%v %q overlaps macOS traffic-light band: %+v", size, checkLabel, node.Bounds)
		}
	}
}

func TestWelcomeAnimationPreservesFocusedPlatform(t *testing.T) {
	view := ui.NewTesterWith(func() {
		Render(Model{Stage: "welcome"}, &Fields{}, Actions{})
	}, 920, 600, ui.TesterOptions{})
	defer view.Close()

	view.KeyPress(0, ui.Key3)
	if err := view.Click("CLI"); err != nil {
		t.Fatalf("activate CLI example: %v", err)
	}
	if !view.Focused("CLI") {
		t.Fatal("CLI control did not take focus")
	}
	view.Advance(1600 * time.Millisecond)
	if !view.Focused("CLI") {
		t.Fatal("the constellation animation lost focus")
	}
	view.Resize(650, 600)
	if !view.HasText("横跨 6 端，全平台可用") {
		t.Fatal("resizing lost the current welcome page")
	}
}

func TestMountedScreenReceivesDetection(t *testing.T) {
	s := &Screen{
		model:      Model{Stage: "confirm", Detecting: true},
		detections: make(chan detection, 1),
	}
	view := ui.NewTesterWith(func() { s.View(nil) }, 780, 540, ui.TesterOptions{})
	defer view.Close()
	if view.HasText("/synthetic/v1") {
		t.Fatal("the source path appeared before detection")
	}

	posted := make(chan struct{})
	go func() {
		s.detections <- detection{source: "/synthetic/v1", found: true}
		s.wake()
		close(posted)
	}()
	<-posted
	view.Frame()
	if !view.HasText("/synthetic/v1") || s.model.Detecting {
		t.Fatal("the mounted screen did not consume the posted detection")
	}
}
