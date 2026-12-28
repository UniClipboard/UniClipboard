package desktopui

import (
	"encoding/json"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	proof "github.com/uniclipboard/unic/app/desktop/internal/e2eproof"
)

// Failure cases: an idle thumb missing near the edge; an indicator
// never appearing during movement; a thumb fading under the pointer; nested
// scrollers sharing activity; capture lost during preview refresh, a pause or
// lateral movement; thumb shifting or growing on press; scrolling after release; a skin bypassing the policy. Drive the
// complete fixture view and its real scroll input. Inspect indicator pixels in
// the reserved edge, without opening a native window or exporting screenshots.
func scenarioUnifiedScrollbars(t *testing.T) {
	type result struct {
		Skin, Theme, Area                 string
		Hover, Moving, Idle, ParentMoving int
		Near, Waiting, Pressed            int
		Width, PressedWidth, WheelWidth   int
		ThumbY                            []float32 `json:",omitempty"`
	}
	var results []result
	defer func() {
		if dir := os.Getenv("UNIC_DESKTOP_E2E_CASE_ARTIFACTS"); dir != "" {
			if err := os.MkdirAll(dir, 0755); err != nil {
				t.Error(err)
				return
			}
			b, err := json.MarshalIndent(results, "", "  ")
			if err != nil {
				t.Error(err)
				return
			}
			if err := os.WriteFile(filepath.Join(dir, "scrollbar-policy.json"), append(b, '\n'), 0644); err != nil {
				t.Error(err)
			}
		}
	}()
	for _, skin := range []string{"boardui"} {
		for _, theme := range []string{"dark", "light"} {
			for _, area := range []string{"history", "grid", "detail", "preview"} {
				t.Run(skin+"/"+theme+"/"+area, func(t *testing.T) {
					data := fixtures.Desktop(theme)
					data.Status.Pending = nil
					if area == "grid" {
						data.Layout = "grid"
					}
					data.Entries[0].Text = strings.Repeat("长文本预览，用于验证独立滚动。\n", 80)
					if area == "detail" {
						// Wrap tags so the outer pane overflows even without a delivery card.
						data.Entries[0].Tags = strings.Fields("产品需求 设计评审 进度跟踪 会议纪要 项目计划 版本管理 质量检查 用户反馈 测试记录 开发文档 发布准备 验收结果")
					}
					d := openFixtureDesktop(t, "history", data).d
					height := 720
					if area == "detail" {
						height = 520
					}
					tt := ui.NewTesterWith(func() { d.view() }, 1100, float32(height), ui.TesterOptions{Dark: theme == "dark"})
					proof.WaitView(t, tt, func() bool {
						return !d.live.Browse.DetailBusy && strings.HasPrefix(d.live.Browse.Current().Text, "长文本预览")
					})
					// History preview completions can replace the scroll container
					// after the selected entry is ready. Take bounds from the settled view.
					waitFixtureHistoryPreviews(t, tt, d)
					proof.Capture(t, tt)
					var box, parentBox ui.Rect
					if area == "history" || area == "grid" {
						label := "历史条目"
						if area == "grid" {
							label = "历史网格"
						}
						list, ok := tt.AccessByRole(ui.RoleList, label)
						if !ok {
							t.Fatal("history list missing")
						}
						box = list.Bounds
					} else {
						detail, ok := tt.AccessByRole(ui.RoleRegion, "历史详情")
						if !ok {
							t.Fatal("detail pane missing")
						}
						var scrolls []ui.Rect
						for _, a := range tt.AccessAll() {
							if a.Role == ui.RoleScroll && a.Bounds.X >= detail.Bounds.X && a.Bounds.W > 100 && a.Bounds.H > 100 {
								scrolls = append(scrolls, a.Bounds)
							}
						}
						slices.SortFunc(scrolls, func(a, b ui.Rect) int {
							if a.H > b.H {
								return -1
							}
							if a.H < b.H {
								return 1
							}
							return 0
						})
						if len(scrolls) < 2 {
							t.Fatalf("nested detail scrollers missing: %v", scrolls)
						}
						box = scrolls[0]
						if area == "preview" {
							parentBox = scrolls[0]
							box = scrolls[1]
						}
					}
					const lane = 12
					edge := func(box ui.Rect) []color.RGBA {
						im := tt.Image()
						var pixels []color.RGBA
						for y := int(box.Y) + 12; y < int(box.Y+box.H)-12; y++ {
							for x := int(box.X+box.W) - lane; x < int(box.X+box.W); x++ {
								pixels = append(pixels, im.RGBAAt(x, y))
							}
						}
						return pixels
					}
					base := edge(box)
					parentBase := edge(parentBox)
					difference := func(box ui.Rect, base []color.RGBA) int {
						n := 0
						for i, v := range edge(box) {
							if v != base[i] {
								n++
							}
						}
						return n
					}
					inside := ui.Point{X: box.X + box.W - 40, Y: box.Y + box.H/2}
					if area == "detail" {
						inside.X = box.X + 6
					}
					tt.MoveTo(inside)
					r := result{Skin: skin, Theme: theme, Area: area, Hover: difference(box, base)}
					// Approach an idle scrollbar without first scrolling.
					tt.MoveTo(ui.Point{X: box.X + box.W - 14, Y: inside.Y})
					tt.Advance(48 * time.Millisecond)
					approaching := edge(box)
					r.Near = difference(box, base)
					tt.Advance(800 * time.Millisecond)
					r.Waiting = difference(box, base)
					if r.Near == 0 || r.Waiting == 0 {
						t.Errorf("edge hover must reveal and retain the scrollbar: %+v", r)
					}
					if slices.Equal(approaching, edge(box)) {
						t.Error("no transition on approach")
					}
					if area == "preview" && difference(parentBox, parentBase) != 0 {
						t.Error("preview hover revealed parent bar")
					}
					// Measure the widest scanline in the reserved lane.
					width := func(pixels []color.RGBA) int {
						widest := 0
						for i := 0; i < len(pixels); i += lane {
							n := 0
							for j := i; j < i+lane; j++ {
								if pixels[j] != base[j] {
									n++
								}
							}
							widest = max(widest, n)
						}
						return widest
					}
					if area == "history" || area == "grid" {
						// The reserved lane contains only the moving thumb.
						thumbY := func() float32 {
							var center float32
							n := 0
							for i, pixel := range edge(box) {
								if pixel != base[i] {
									center += float32(int(box.Y) + 12 + i/lane)
									n++
								}
							}
							if n == 0 {
								t.Fatal("thumb disappeared during drag")
							}
							return center / float32(n)
						}
						p := ui.Point{X: box.X + box.W - 11, Y: thumbY()}
						// Grab both sides of the reserved lane, outside the painted thumb.
						if theme == "light" {
							p.X = box.X + box.W - 2
						}
						tt.MoveTo(p)
						tt.Advance(800 * time.Millisecond)
						hovered := edge(box)
						r.Width = width(hovered)
						tt.PressButton(p, 0, 1)
						pressed := edge(box)
						r.Pressed = difference(box, base)
						r.PressedWidth = width(pressed)
						if r.Width != 6 || r.PressedWidth != 6 || slices.Equal(pressed, hovered) {
							t.Errorf("expected color feedback at fixed 6 DIP width, got %d -> %d", r.Width, r.PressedWidth)
						}
						for i, v := range hovered {
							if (v != base[i]) != (pressed[i] != base[i]) {
								t.Error("thumb outline moved on press")
								break
							}
						}
						r.ThumbY = append(r.ThumbY, p.Y)
						// Virtual row measurements can shift the thumb center by
						// several pixels. Check each signed step, including reversal.
						previous := p.Y
						for i, step := range []float32{24, 24, 48, 48, -48, -48} {
							p.Y += step
							tt.MoveTo(p)
							waitFixtureHistoryPreviews(t, tt, d)
							y := thumbY()
							r.ThumbY = append(r.ThumbY, y)
							if ratio := (y - previous) / step; ratio < 0.75 || ratio > 1.25 {
								t.Fatalf("pointer moved %g but thumb moved %g", step, y-previous)
							}
							previous = y
							if i == 3 {
								tt.Advance(800 * time.Millisecond)
								p.X -= 32
							}
						}
						if area == "history" {
							p.X = box.X + box.W + 20 // Release over the adjacent pane.
						}
						// A final move and release can share one frame while a preview
						// refresh is pending. Retain the final position on remount.
						d.live.Browse.ContentRevision++
						d.publishView()
						tt.Frame()
						last := thumbY()
						p.Y += 48
						tt.ReleaseButton(p, 0)
						waitFixtureHistoryPreviews(t, tt, d)
						tt.Advance(160 * time.Millisecond)
						released := thumbY()
						if delta := released - last; delta < 36 || delta > 60 {
							t.Errorf("lost final drag displacement at release: moved %g for 48 DIP", delta)
						}
						p.Y += 60
						tt.MoveTo(p)
						if y := thumbY(); y != released {
							t.Fatalf("thumb moved after release: %g to %g", released, y)
						}
					}
					tt.MoveTo(inside)
					tt.Advance(800 * time.Millisecond)
					if n := difference(box, base); n != 0 {
						t.Errorf("scrollbar remained after leaving the edge: %d", n)
					}
					tt.Scroll(inside, 0, 120)
					tt.Advance(160 * time.Millisecond)
					r.Moving = difference(box, base)
					if area == "preview" {
						r.ParentMoving = difference(parentBox, parentBase)
					}
					if area == "history" || area == "grid" {
						wheel := edge(box)
						r.WheelWidth = width(wheel)
						if r.WheelWidth != 4 {
							t.Errorf("wheel thumb width = %d", r.WheelWidth)
						}
						// A preview can arrive after the wheel stops. Rebuild the
						// rows at the same offset without restarting the idle period.
						d.live.Browse.ContentRevision++
						d.publishView()
						tt.Advance(400 * time.Millisecond)
						if !slices.Equal(wheel, edge(box)) {
							t.Error("wheel indicator faded before 600ms")
						}
						// Advance finishes with one additional 16ms frame. These
						// samples land at 592ms and 648ms after the wheel frame.
						tt.Advance(40 * time.Millisecond)
						fading := edge(box)
						if slices.Equal(wheel, fading) || slices.Equal(base, fading) {
							t.Errorf("missing intermediate fade frame (unchanged=%t, hidden=%t)", slices.Equal(wheel, fading), slices.Equal(base, fading))
						}
					}
					tt.Advance(800 * time.Millisecond)
					r.Idle = difference(box, base)
					results = append(results, r)
					if r.Hover != 0 {
						t.Errorf("hover displayed the scrollbar: %d edge pixels", r.Hover)
					}
					if r.Moving == 0 {
						t.Error("scrolling did not display the scrollbar")
					}
					if r.Idle != 0 {
						t.Errorf("idle scrollbar remained visible: %d edge pixels", r.Idle)
					}
					if r.ParentMoving != 0 {
						t.Errorf("scrolling the preview displayed the idle parent scrollbar: %d edge pixels", r.ParentMoving)
					}
				})
			}
		}
	}
}
