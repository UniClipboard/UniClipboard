package desktopkit

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func scenarioCompositionActionBar(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		n := 0
		view := func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				k.ActionBar(ActionBarProps{
					Floating: true,
				}, func() {
					k.ActionDockPrimary("Copy", IconCopy, "↩").OnClick(func() {
						n++
					})
					k.ActionDockSeparator()
					k.ActionDockMenu(MenuProps{
						Label: "Send to…",
						Icon:  IconSend,
						Items: []MenuEntry{{ID: "all", Label: "All Devices"}},
					})
				})
			})
		}
		tt := compositionTester(t, view, 600, 300)
		if !tt.HasText("↩") || !tt.HasText("Send to…") {
			t.Fatal("floating dock controls missing")
		}
		if err := tt.Click("Copy"); err != nil || n != 1 {
			t.Fatalf("click: %v %d", err, n)
		}
	})
}

func TestActionDockAdaptive1DAnd2D(t *testing.T) {
	makeTargets := func(n int) []ActionDockTarget {
		out := make([]ActionDockTarget, 0, n)
		for i := range n {
			out = append(out, ActionDockTarget{
				ID:      string(rune('a' + i)),
				Name:    "Device-" + string(rune('A'+i)),
				Online:  i%2 == 0,
				LinkTag: "P2P",
			})
		}
		return out
	}

	t.Run("1d-inline-picker-and-quick-send", func(t *testing.T) {
		k := Kit{Dark: true}
		var sent string
		copied := ui.NewSignal(false)
		pinned := ui.NewSignal(false)
		pickerOpen := ui.NewSignal(false)
		view := func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				k.ActionDock(ActionDockProps{
					Floating:      true,
					CopyLabel:     "复制",
					CopiedLabel:   "已复制",
					CopyShortcut:  "↩",
					ReadCopied:    copied.Get,
					SendMenuLabel: "发送到…",
					QuickSendPref: "发给 ",
					AllLabel:      "所有设备",
					Targets:       makeTargets(3),
					PickerOpen:    pickerOpen,
					ShowPin:       true,
					ReadPinned:    pinned.Get,
					PinLabel:      "收藏",
					OnAction: func(res ActionDockResult) {
						if res.Copied {
							copied.Set(true)
						}
						if res.SendTargetID != "" {
							sent = res.SendTargetID
						}
						if res.PinToggled {
							pinned.Set(!pinned.Peek())
						}
					},
				})
			})
		}
		tt := ui.NewTesterWith(view, 700, 400, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		if err := tt.Click("复制"); err != nil || !copied.Peek() {
			t.Fatalf("copy click failed: err=%v copied=%v", err, copied.Peek())
		}
		if !tt.HasText("已复制") {
			t.Fatal("expected in-place copied label")
		}
		if err := tt.Click("收藏"); err != nil || !pinned.Peek() {
			t.Fatalf("pin click failed: err=%v pinned=%v", err, pinned.Peek())
		}
		// Open 1D inline picker via RoleMenuButton.
		trig, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
		if !ok {
			t.Fatal("send picker trigger missing")
		}
		tt.ClickAt(trig.Bounds.Center())
		if !pickerOpen.Peek() {
			t.Fatal("expected pickerOpen=true")
		}
		// Should not show search input for <= 3 targets.
		if tt.HasText("在线设备") {
			t.Fatal("unexpected 2D sheet group header for 3 targets")
		}
		opt, ok := tt.AccessByRole(ui.RoleListItem, "Device-B")
		if !ok {
			t.Fatal("expected inline Device-B option")
		}
		tt.ClickAt(opt.Bounds.Center())
		if sent != "b" || pickerOpen.Peek() {
			t.Fatalf("expected sent=b and picker closed, got sent=%q open=%v", sent, pickerOpen.Peek())
		}
	})

	t.Run("2d-searchable-sheet-for-10-devices", func(t *testing.T) {
		k := Kit{Dark: true}
		var sent string
		pickerOpen := ui.NewSignal(false)
		view := func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				k.ActionDock(ActionDockProps{
					Floating:      true,
					CopyLabel:     "复制",
					SendMenuLabel: "发送到…",
					QuickSendPref: "发给 ",
					AllLabel:      "所有设备",
					OnlineGroup:   "在线设备",
					OfflineGroup:  "离线设备",
					Targets:       makeTargets(10),
					PickerOpen:    pickerOpen,
					OnAction: func(res ActionDockResult) {
						if res.SendTargetID != "" {
							sent = res.SendTargetID
						}
					},
				})
			})
		}
		tt := ui.NewTesterWith(view, 700, 480, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		if !tt.HasText("10") {
			t.Fatal("expected device count badge 10 on send chevron")
		}
		trig, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
		if !ok {
			t.Fatal("send picker trigger missing")
		}
		tt.ClickAt(trig.Bounds.Center())
		if !pickerOpen.Peek() {
			t.Fatal("expected 2D sheet to open")
		}
		if !tt.HasText("在线设备") || !tt.HasText("离线设备") {
			t.Fatal("expected online/offline groups in 10-device 2D sheet")
		}
		// Choosing broadcast option closes sheet and reports "all".
		allOpt, ok := tt.AccessByRole(ui.RoleListItem, "所有设备")
		if !ok {
			t.Fatal("missing all-devices footer option")
		}
		tt.ClickAt(allOpt.Bounds.Center())
		if sent != "all" || pickerOpen.Peek() {
			t.Fatalf("expected sent=all and closed, got sent=%q open=%v", sent, pickerOpen.Peek())
		}
	})

	t.Run("inline-sending-cancel-and-failed-retry", func(t *testing.T) {
		k := Kit{Dark: true}
		pct := 62.0
		tr := ui.NewSignal(ActionDockTransfer{
			Active:      true,
			Label:       "发往 iPhone",
			Percent:     &pct,
			CanCancel:   true,
			CancelLabel: "取消",
		})
		canceled, retried := false, false
		view := func() {
			k.Apply()
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				k.ActionDock(ActionDockProps{
					Floating:     true,
					ReadTransfer: tr.Get,
					OnAction: func(res ActionDockResult) {
						canceled = canceled || res.Canceled
						retried = retried || res.Retried
					},
				})
			})
		}
		tt := ui.NewTesterWith(view, 600, 300, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		if !tt.HasText("62%") {
			t.Fatal("expected progress percentage")
		}
		if err := tt.Click("取消"); err != nil || !canceled {
			t.Fatalf("cancel failed: err=%v canceled=%v", err, canceled)
		}
		tr.Set(ActionDockTransfer{
			FailedLabel: "连接超时",
			RetryLabel:  "重试",
			FailedSeq:   1,
		})
		tt.Frame()
		if err := tt.Click("重试"); err != nil || !retried {
			t.Fatalf("retry failed: err=%v retried=%v", err, retried)
		}
	})
}

func TestActionDockIdleMountHasNoPhantomSpringAndPickerMorphs(t *testing.T) {
	k := Kit{Dark: false}
	pickerOpen := ui.NewSignal(false)
	builds := 0
	targets := []ActionDockTarget{
		{ID: "a", Name: "MacBook Pro", Online: true, LinkTag: "P2P"},
		{ID: "b", Name: "iPhone", Online: true, LinkTag: "P2P"},
		{ID: "c", Name: "iPad", Online: false, LinkTag: "中转待取"},
		{ID: "d", Name: "Windows", Online: true, LinkTag: "P2P"},
	}
	view := func() {
		builds++
		k.Apply()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			k.ActionDock(ActionDockProps{
				Floating:      true,
				CopyLabel:     "复制",
				CopiedLabel:   "已复制",
				CopyShortcut:  "↩",
				SendMenuLabel: "发送到…",
				QuickSendPref: "发给 ",
				AllLabel:      "所有设备",
				OnlineGroup:   "在线设备",
				OfflineGroup:  "离线设备",
				Targets:       targets,
				PickerOpen:    pickerOpen,
				ShowPin:       true,
				PinLabel:      "收藏",
			})
		})
	}

	// Motion enabled: mounting in idle must not trigger a phantom spring rebuild loop.
	tt := ui.NewTesterWith(view, 700, 480, ui.TesterOptions{})
	buildsAfterMount := builds
	tt.Advance(500 * time.Millisecond)
	if builds != buildsAfterMount {
		t.Fatalf("expected 0 phantom spring view builds on idle mount, got %d extra builds", builds-buildsAfterMount)
	}

	// Opening the 2D picker should morph smoothly and then settle cleanly.
	trig, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
	if !ok {
		t.Fatal("send picker trigger missing")
	}
	tt.ClickAt(trig.Bounds.Center())
	if !pickerOpen.Peek() {
		t.Fatal("expected pickerOpen=true")
	}
	tt.Advance(60 * time.Millisecond)
	if !tt.FrameRequested() {
		t.Fatal("expected picker morph to schedule another animation frame")
	}
	during := tt.Image()
	tt.Advance(800 * time.Millisecond)
	settled := tt.Image()
	if bytes.Equal(during.Pix, settled.Pix) {
		t.Fatal("expected visible motion while expanding the picker")
	}
	tt.Advance(500 * time.Millisecond)
	if tt.FrameRequested() {
		t.Fatal("expected settled picker to stop scheduling frames")
	}
	if builds != buildsAfterMount {
		t.Fatalf("picker morph rebuilt the window %d times", builds-buildsAfterMount)
	}
}

func TestActionDockExpandCloseAlignedAndDoubleClickSafe(t *testing.T) {
	makeTargets := func(n int) []ActionDockTarget {
		names := []string{"MARKEA46", "LNG-8XN9C54", "23127PN0CC", "M02 Physical", "iPhone", "iPad", "Linux Box", "Windows"}
		out := make([]ActionDockTarget, 0, n)
		for i := range n {
			name := names[i%len(names)]
			online := i < 3
			tag := "中转待取"
			if online {
				tag = "在线"
			}
			out = append(out, ActionDockTarget{
				ID:      string(rune('a' + i)),
				Name:    name,
				Online:  online,
				LinkTag: tag,
			})
		}
		return out
	}

	for _, tc := range []struct {
		name    string
		targets int
		dark    bool
	}{
		{name: "1d-3-devices-dark", targets: 3, dark: true},
		{name: "2d-8-devices-dark", targets: 8, dark: true},
		{name: "2d-8-devices-light", targets: 8, dark: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := Kit{Dark: tc.dark}
			var sent []string
			pickerOpen := ui.NewSignal(false)
			view := func() {
				k.Apply()
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(k.Color("background-primary-default"))).Children(func() {
					k.ActionDock(ActionDockProps{
						Floating:      true,
						CopyLabel:     "复制",
						CopiedLabel:   "已复制",
						CopyShortcut:  "↩",
						SendMenuLabel: "发送到…",
						QuickSendPref: "发给 ",
						AllLabel:      "所有设备",
						OnlineGroup:   "在线设备",
						OfflineGroup:  "离线设备",
						CloseLabel:    "关闭",
						Targets:       makeTargets(tc.targets),
						PickerOpen:    pickerOpen,
						ShowPin:       true,
						PinLabel:      "收藏",
						MoreLabel:     "更多动作",
						MoreItems:     []MenuEntry{{ID: "delete", Label: "删除", Destructive: true}},
						OnAction: func(res ActionDockResult) {
							if res.SendTargetID != "" {
								sent = append(sent, res.SendTargetID)
							}
						},
					})
				})
			}

			tt := ui.NewTesterWith(view, 520, 480, ui.TesterOptions{Dark: tc.dark})
			idleImg := tt.Image()
			maybeDumpActionDockShot(t, tc.name+"-01-idle.png", idleImg)

			expandBtn, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
			if !ok {
				t.Fatal("expand button missing")
			}
			copyBefore, ok := tt.AccessByRole(ui.RoleButton, "复制")
			if !ok {
				t.Fatal("copy button missing")
			}
			dockBefore, ok := tt.AccessByRole(ui.RoleToolbar, "")
			if !ok {
				t.Fatal("dock toolbar missing")
			}
			clickPt := expandBtn.Bounds.Center()

			// 1. Click expand -> picker opens above dock.
			tt.ClickAt(clickPt)
			if !pickerOpen.Peek() {
				t.Fatal("expected pickerOpen=true after first click")
			}
			tt.Advance(40 * time.Millisecond)
			maybeDumpActionDockShot(t, tc.name+"-02-open-40ms.png", tt.Image())
			tt.Advance(40 * time.Millisecond)
			maybeDumpActionDockShot(t, tc.name+"-03-open-80ms.png", tt.Image())
			tt.Advance(600 * time.Millisecond)
			maybeDumpActionDockShot(t, tc.name+"-04-open-settled.png", tt.Image())

			// 2. Close button must share the exact same horizontal level (Y) and X coordinate as expand.
			closeBtn, ok := tt.AccessByRole(ui.RoleMenuButton, "关闭")
			if !ok {
				t.Fatal("close button missing while picker is open")
			}
			if math.Abs(float64(closeBtn.Bounds.Y-expandBtn.Bounds.Y)) > 0.5 ||
				math.Abs(float64(closeBtn.Bounds.X-expandBtn.Bounds.X)) > 0.5 ||
				math.Abs(float64(closeBtn.Bounds.W-expandBtn.Bounds.W)) > 0.5 ||
				math.Abs(float64(closeBtn.Bounds.H-expandBtn.Bounds.H)) > 0.5 {
				t.Fatalf("close button bounds=%+v must align with expand button bounds=%+v", closeBtn.Bounds, expandBtn.Bounds)
			}

			// 3. Bottom dock controls must stay stationary while picker is open.
			copyAfter, ok := tt.AccessByRole(ui.RoleButton, "复制")
			if !ok || copyAfter.Bounds != copyBefore.Bounds {
				t.Fatalf("copy button shifted when picker opened: before=%+v after=%+v", copyBefore.Bounds, copyAfter.Bounds)
			}

			// 4. "All devices" must sit strictly above the bottom dock and never under the expand/close point.
			allOpt, ok := tt.AccessByRole(ui.RoleListItem, "所有设备")
			if !ok {
				t.Fatal("all-devices option missing")
			}
			if allOpt.Bounds.Y+allOpt.Bounds.H >= dockBefore.Bounds.Y {
				t.Fatalf("all-devices option %+v must stay strictly above dock %+v", allOpt.Bounds, dockBefore.Bounds)
			}
			if clickPt.X >= allOpt.Bounds.X && clickPt.X <= allOpt.Bounds.X+allOpt.Bounds.W &&
				clickPt.Y >= allOpt.Bounds.Y && clickPt.Y <= allOpt.Bounds.Y+allOpt.Bounds.H {
				t.Fatalf("expand click point %+v falls inside all-devices option %+v", clickPt, allOpt.Bounds)
			}

			// 5. Clicking again at the exact same point must close the picker without sending anything.
			tt.ClickAt(clickPt)
			if pickerOpen.Peek() {
				t.Fatal("expected second click at expand coordinate to close picker")
			}
			if len(sent) != 0 {
				t.Fatalf("double-clicking expand coordinate triggered unintended sends: %v", sent)
			}

			// 6. Close animation must stay strictly above the bottom dock (no drop-off-screen artifact).
			for _, step := range []struct {
				label string
				dt    time.Duration
			}{
				{label: "05-close-40ms.png", dt: 40 * time.Millisecond},
				{label: "06-close-80ms.png", dt: 40 * time.Millisecond},
			} {
				tt.Advance(step.dt)
				frame := tt.Image()
				maybeDumpActionDockShot(t, tc.name+"-"+step.label, frame)
				belowY := int(math.Ceil(float64(dockBefore.Bounds.Y + dockBefore.Bounds.H + 2)))
				if diffs := countPixelDiffsBelowY(idleImg, frame, belowY); diffs > 0 {
					t.Fatalf("closing animation %s leaked %d changed pixels below dock (y>=%d)", step.label, diffs, belowY)
				}
			}

			tt.Advance(500 * time.Millisecond)
			tt.MoveTo(ui.Point{X: 1, Y: 1})
			tt.Frame()
			closedImg := tt.Image()
			maybeDumpActionDockShot(t, tc.name+"-07-closed-settled.png", closedImg)
			if tt.FrameRequested() {
				t.Fatal("expected settled close animation to stop requesting frames")
			}
			if !bytes.Equal(idleImg.Pix, closedImg.Pix) {
				t.Fatal("closed settled frame did not restore exact idle pixels")
			}

			// 7. Rapid double-click (second click mid-animation) also stays 100% safe.
			tt.ClickAt(clickPt)
			tt.Advance(25 * time.Millisecond)
			tt.ClickAt(clickPt)
			if pickerOpen.Peek() {
				t.Fatal("expected rapid mid-flight second click to close picker")
			}
			if len(sent) != 0 {
				t.Fatalf("rapid double-click triggered unintended sends: %v", sent)
			}
		})
	}
}

func countPixelDiffsBelowY(a, b *image.RGBA, minY int) int {
	if minY < a.Rect.Min.Y {
		minY = a.Rect.Min.Y
	}
	diffs := 0
	for y := minY; y < a.Rect.Max.Y; y++ {
		for x := a.Rect.Min.X; x < a.Rect.Max.X; x++ {
			if a.RGBAAt(x, y) != b.RGBAAt(x, y) {
				diffs++
			}
		}
	}
	return diffs
}

func maybeDumpActionDockShot(t *testing.T, name string, img *image.RGBA) {
	t.Helper()
	dir := os.Getenv("UNIC_ACTIONDOCK_SHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir shot dir: %v", err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), buf.Bytes(), 0o600); err != nil {
		t.Fatalf("write shot: %v", err)
	}
}
