package desktopdemo

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestOverlayPreviewRendersSyntheticScenes(t *testing.T) {
	for _, scene := range []struct {
		page    string
		preview func(bool) (int, int, func())
		variant bool
		text    string
	}{
		{"cue", cuePreview, false, "打开链接"},
		{"receive-cue", cuePreview, true, "MacBook Pro"},
		{"stack", stackPreview, false, "下周发布清单"},
		{"stack-cursor", stackPreview, true, "下周发布清单"},
	} {
		t.Run(scene.page, func(t *testing.T) {
			width, height, view := scene.preview(scene.variant)
			tester := ui.NewTester(view, float32(width), float32(height))
			tester.Frame()
			if !tester.HasText(scene.text) {
				t.Fatalf("preview is missing %q", scene.text)
			}
		})
	}
}

func TestStackPreviewNavigationUpdatesSelectedCard(t *testing.T) {
	width, height, view := stackPreview(false)
	tester := ui.NewTester(view, float32(width), float32(height))
	tester.Frame()
	for _, step := range []struct{ button, title string }{
		{"下一张", "项目会议纪要"},
		{"上一张", "下周发布清单"},
		{"上一张", "设计评审待办"},
	} {
		if err := tester.Click(step.button); err != nil {
			t.Fatal(err)
		}
		tester.Advance(40 * time.Millisecond)
		if !tester.HasText(step.title) {
			t.Fatalf("after %q, preview is missing %q", step.button, step.title)
		}
	}
}
