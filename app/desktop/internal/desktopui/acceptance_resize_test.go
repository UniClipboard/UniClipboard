package desktopui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

type previewSample struct {
	Viewport, Workspace, Content            float32
	Media, Selector, Action                 ui.Rect
	TypesY                                  float32
	Docked, Stacked, Focused, FilesSelected bool
}

func readPreview(t *testing.T, view *ui.Tester, desktop *viewState, width float32) previewSample {
	t.Helper()
	nodes := designspec.LayoutBounds(t, view, view.AccessAll())
	find := func(role ui.AccessRole, name string) ui.AccessInfo {
		t.Helper()
		for _, node := range nodes {
			if node.Role == role && node.Name == desktop.tr(name) {
				return node
			}
		}
		t.Fatalf("missing %s at %.0f", name, width)
		return ui.AccessInfo{}
	}
	pane := find(ui.RoleRegion, "复制反馈").Bounds
	group := find(ui.RoleGroup, "展示方式").Bounds
	media := find(ui.RoleImage, "复制反馈").Bounds
	start := find(ui.RoleToggleButton, "文本").Bounds
	files := find(ui.RoleToggleButton, "文件")
	if !files.Checked || desktop.settings.Section() != "copyFeedback" || !view.HasText(desktop.tr("跟随光标")) {
		t.Errorf("lost Files or Follow pointer selection at %.0f", width)
	}
	return previewSample{
		Viewport: width, Workspace: pane.W, Content: group.W,
		Media: media, Selector: start, Action: find(ui.RoleButton, "体验效果").Bounds,
		TypesY: find(ui.RoleSwitch, "文本").Bounds.Y,
		Docked: pane.X > 100, Stacked: start.Y >= media.Y+media.H, Focused: files.Focused, FilesSelected: files.Checked,
	}
}

func sweepFeedbackPreview(t *testing.T) {
	desktop := newDesignSpecDesktopFixture(t, "settings:copyFeedback", "light", "zh-CN")
	desktop.nativeSettings.PreviewCopy = func(context.Context, desktopmodel.FeedbackSample) error { return nil }
	view := ui.NewTesterWith(func() { desktop.view() }, 1000, 720, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(view.Close)
	proof.Capture(t, view)
	files, ok := view.AccessByRole(ui.RoleToggleButton, "文件")
	if !ok || !view.HasText("跟随光标") {
		t.Fatal("expected Follow pointer and a Files selector")
	}
	view.ClickAt(files.Bounds.Center())
	if err := view.Focus("文件"); err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS")
	if dir == "" {
		t.Fatal("resize evidence requires a case artifact directory")
	}
	var samples []previewSample
	defer func() {
		data, err := json.MarshalIndent(samples, "", "  ")
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, "resize.json"), data, 0o644)
		}
		if err != nil {
			t.Error(err)
		}
	}()
	record := func(width float32) {
		t.Helper()
		view.Resize(width, 720)
		next := readPreview(t, view, desktop, width)
		if !next.Focused || next.Docked != (width >= 918) || next.Stacked != (width < 722) {
			t.Errorf("unexpected shell or preview state %+v", next)
		}
		if len(samples) > 0 {
			prev := samples[len(samples)-1]
			if next.Stacked != prev.Stacked && next.Stacked != (width < prev.Viewport) {
				t.Errorf("SPEC-RESIZE-REFLOW: reversal %+v -> %+v", prev, next)
			}
			if next.Stacked == prev.Stacked && (next.TypesY != prev.TypesY || next.Action.Y != prev.Action.Y) {
				t.Errorf("vertical shift without a wrap at %.0f: %+v -> %+v", width, prev, next)
			}
		}
		samples = append(samples, next)
		designspec.SaveShot(t, dir, fmt.Sprintf("resize-%03d.png", len(samples)), view.Image())
	}
	widths := []float32{1000, 960, 930, 920, 919, 918, 917, 916, 910, 901, 900, 899, 898, 850, 760, 724, 723, 722, 721, 720, 680, 600}
	for _, width := range widths {
		record(width)
	}
	if first, last := samples[0], samples[len(samples)-1]; first.Stacked || !first.Docked || !first.Focused || !last.Stacked || last.Docked {
		t.Errorf("unexpected endpoints %+v -> %+v", first, last)
	}
	for index := len(widths) - 2; index >= 0; index-- {
		record(widths[index])
	}
	for _, width := range []float32{600, 1000, 917, 918, 917, 919, 721, 722, 721, 723} {
		record(width)
	}
	view.Resize(600, 480)
	beforeScroll := readPreview(t, view, desktop, 600)
	designspec.SaveShot(t, dir, "minimum.png", view.Image())
	view.Scroll(ui.Point{X: 380, Y: 365}, 0, 160)
	view.Advance(350 * time.Millisecond)
	action, ok := view.AccessByRole(ui.RoleButton, "体验效果")
	if !ok || action.Offscreen || action.Disabled || action.Bounds.H < 28 || action.Bounds.W < 28 {
		t.Errorf("preview action unreachable at minimum size: %+v", action)
	}
	if action.Bounds.Y >= beforeScroll.Action.Y-1 {
		t.Errorf("no scroll movement at minimum size: %+v -> %+v", beforeScroll.Action, action.Bounds)
	}
	designspec.SaveShot(t, dir, "minimum-scrolled.png", view.Image())
	for _, width := range []float32{680, 920, 917, 600} {
		view.Resize(width, 480)
		current := readPreview(t, view, desktop, width)
		if width == 600 && (math.Abs(float64(current.Action.Y-action.Bounds.Y)) > 1 || !current.Focused) {
			t.Errorf("lost scroll position or focus: %+v -> %+v", action.Bounds, current)
		}
	}
	view.Resize(960, 720)
	toggle := func() {
		t.Helper()
		if err := view.Click("切换设置侧栏"); err != nil {
			t.Fatal(err)
		}
		view.Advance(350 * time.Millisecond)
	}
	toggle()
	if readPreview(t, view, desktop, 960).Docked {
		t.Fatal("manual hide did not release workspace width")
	}
	view.Resize(917, 720)
	toggle()
	if desktop.sidebarHidden || !desktop.compact || !view.HasText("通用") {
		t.Fatal("could not reopen the Settings drawer")
	}
	designspec.SaveShot(t, dir, "manual-drawer.png", view.Image())
	view.Key(0, ui.KeyEscape)
	view.Advance(350 * time.Millisecond)
	if !desktop.sidebarHidden || !desktop.compact || view.HasText("通用") {
		t.Fatal("Escape did not dismiss the temporary drawer")
	}
	view.Resize(960, 720)
	if !desktop.sidebarHidden || readPreview(t, view, desktop, 960).Docked {
		t.Fatal("automatic docking overrode manual hide")
	}
	toggle()
	if !readPreview(t, view, desktop, 960).Docked {
		t.Fatal("manual reopen did not restore docked sidebar")
	}
}
