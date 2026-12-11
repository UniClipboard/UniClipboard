package desktopkit

import (
	"bytes"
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
		for i := 0; i < n; i++ {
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
