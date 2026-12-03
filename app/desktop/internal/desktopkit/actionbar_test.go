package desktopkit

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func scenarioCompositionActionBar(t *testing.T) {
	eachKit(t, func(t *testing.T, k Kit) {
		n := 0
		status := ""
		view := func(c *ui.Context) {
			k.Apply(c)
			ui.Column(c).Fill().Children(func() {
				k.ActionBar(c, ActionBarProps{
					Status:   status,
					Floating: true,
				}, func() {
					if k.ActionDockPrimary(c.Key("copy"), "Copy", IconCopy, "↩").Clicked() {
						n++
						status = "Copied"
					}
					k.ActionDockSeparator(c.Key("sep"))
					_, chosen := k.ActionDockMenu(c.Key("send"), MenuProps{
						Label: "Send to…",
						Icon:  IconSend,
						Items: []MenuEntry{{ID: "all", Label: "All Devices"}},
					})
					if chosen != "" {
						status = "Sent"
					}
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
		if !tt.HasText("Copied") {
			t.Fatal("status toast missing")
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
		copied := false
		pinned := false
		pickerOpen := false
		view := func(c *ui.Context) {
			k.Apply(c)
			ui.Column(c).Fill().Children(func() {
				res := k.ActionDock(c, ActionDockProps{
					Floating:      true,
					CopyLabel:     "复制",
					CopiedLabel:   "已复制",
					CopyShortcut:  "↩",
					Copied:        copied,
					SendMenuLabel: "发送到…",
					QuickSendPref: "发给 ",
					AllLabel:      "所有设备",
					Targets:       makeTargets(3),
					PickerOpen:    &pickerOpen,
					ShowPin:       true,
					Pinned:        pinned,
					PinLabel:      "收藏",
				})
				if res.Copied {
					copied = true
				}
				if res.SendTargetID != "" {
					sent = res.SendTargetID
				}
				if res.PinToggled {
					pinned = !pinned
				}
			})
		}
		tt := ui.NewTesterWith(view, 700, 400, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		if err := tt.Click("复制"); err != nil || !copied {
			t.Fatalf("copy click failed: err=%v copied=%v", err, copied)
		}
		if !tt.HasText("已复制") {
			t.Fatal("expected in-place copied label")
		}
		// Open 1D inline picker via RoleMenuButton.
		trig, ok := tt.AccessByRole(ui.RoleMenuButton, "发送到…")
		if !ok {
			t.Fatal("send picker trigger missing")
		}
		tt.ClickAt(trig.Bounds.X+trig.Bounds.W/2, trig.Bounds.Y+trig.Bounds.H/2)
		if !pickerOpen {
			t.Fatal("expected pickerOpen=true")
		}
		// Should not show search input for <= 3 targets.
		if tt.HasText("在线设备") {
			t.Fatal("unexpected 2D sheet group header for 3 targets")
		}
		opt, ok := tt.AccessByRole(ui.RoleOption, "Device-B")
		if !ok {
			t.Fatal("expected inline Device-B option")
		}
		tt.ClickAt(opt.Bounds.X+opt.Bounds.W/2, opt.Bounds.Y+opt.Bounds.H/2)
		if sent != "b" || pickerOpen {
			t.Fatalf("expected sent=b and picker closed, got sent=%q open=%v", sent, pickerOpen)
		}
	})

	t.Run("2d-searchable-sheet-for-10-devices", func(t *testing.T) {
		k := Kit{Dark: true}
		var sent string
		pickerOpen := false
		view := func(c *ui.Context) {
			k.Apply(c)
			ui.Column(c).Fill().Children(func() {
				res := k.ActionDock(c, ActionDockProps{
					Floating:      true,
					CopyLabel:     "复制",
					SendMenuLabel: "发送到…",
					QuickSendPref: "发给 ",
					AllLabel:      "所有设备",
					OnlineGroup:   "在线设备",
					OfflineGroup:  "离线设备",
					Targets:       makeTargets(10),
					PickerOpen:    &pickerOpen,
				})
				if res.SendTargetID != "" {
					sent = res.SendTargetID
				}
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
		tt.ClickAt(trig.Bounds.X+trig.Bounds.W/2, trig.Bounds.Y+trig.Bounds.H/2)
		if !pickerOpen {
			t.Fatal("expected 2D sheet to open")
		}
		if !tt.HasText("在线设备") || !tt.HasText("离线设备") {
			t.Fatal("expected online/offline groups in 10-device 2D sheet")
		}
		// Choosing broadcast option closes sheet and reports "all".
		allOpt, ok := tt.AccessByRole(ui.RoleOption, "所有设备")
		if !ok {
			t.Fatal("missing all-devices footer option")
		}
		tt.ClickAt(allOpt.Bounds.X+allOpt.Bounds.W/2, allOpt.Bounds.Y+allOpt.Bounds.H/2)
		if sent != "all" || pickerOpen {
			t.Fatalf("expected sent=all and closed, got sent=%q open=%v", sent, pickerOpen)
		}
	})

	t.Run("inline-sending-cancel-and-failed-retry", func(t *testing.T) {
		k := Kit{Dark: true}
		pct := 62.0
		tr := ActionDockTransfer{
			Active:      true,
			Label:       "发往 iPhone",
			Percent:     &pct,
			CanCancel:   true,
			CancelLabel: "取消",
		}
		canceled, retried := false, false
		view := func(c *ui.Context) {
			k.Apply(c)
			ui.Column(c).Fill().Children(func() {
				res := k.ActionDock(c, ActionDockProps{
					Floating: true,
					Transfer: tr,
				})
				if res.Canceled {
					canceled = true
				}
				if res.Retried {
					retried = true
				}
			})
		}
		tt := ui.NewTesterWith(view, 600, 300, ui.TesterOptions{Dark: true, Preferences: ui.Preferences{ReduceMotion: true}})
		if !tt.HasText("62%") {
			t.Fatal("expected progress percentage")
		}
		if err := tt.Click("取消"); err != nil || !canceled {
			t.Fatalf("cancel failed: err=%v canceled=%v", err, canceled)
		}
		tr = ActionDockTransfer{
			FailedLabel: "连接超时",
			RetryLabel:  "重试",
			FailedSeq:   1,
		}
		tt.Frame()
		if err := tt.Click("重试"); err != nil || !retried {
			t.Fatalf("retry failed: err=%v retried=%v", err, retried)
		}
	})
}

func TestActionDockIdleMountHasNoPhantomSpringAndPickerMorphs(t *testing.T) {
	k := Kit{Dark: false}
	pickerOpen := false
	builds := 0
	targets := []ActionDockTarget{
		{ID: "a", Name: "MacBook Pro", Online: true, LinkTag: "P2P"},
		{ID: "b", Name: "iPhone", Online: true, LinkTag: "P2P"},
		{ID: "c", Name: "iPad", Online: false, LinkTag: "中转待取"},
		{ID: "d", Name: "Windows", Online: true, LinkTag: "P2P"},
	}
	view := func(c *ui.Context) {
		builds++
		k.Apply(c)
		ui.Column(c).Fill().Children(func() {
			k.ActionDock(c, ActionDockProps{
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
				PickerOpen:    &pickerOpen,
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
	tt.ClickAt(trig.Bounds.X+trig.Bounds.W/2, trig.Bounds.Y+trig.Bounds.H/2)
	if !pickerOpen {
		t.Fatal("expected pickerOpen=true")
	}
	buildsAfterOpen := builds
	tt.Advance(800 * time.Millisecond)
	if builds <= buildsAfterOpen {
		t.Fatalf("expected morph spring to advance frames when opening picker, builds=%d afterOpen=%d", builds, buildsAfterOpen)
	}
	buildsSettled := builds
	tt.Advance(500 * time.Millisecond)
	if builds != buildsSettled {
		t.Fatalf("expected settled picker to stop rebuilding, got %d extra builds", builds-buildsSettled)
	}
}
