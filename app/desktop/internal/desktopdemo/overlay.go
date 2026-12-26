package desktopdemo

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
	"github.com/uniclipboard/unic/app/desktop/internal/windowchrome"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func runOverlayPreview(page string) error {
	mygo.App.SetName("unic Overlay Demo")
	mygo.App.WhenReady(func() {
		var title string
		var width, height int
		var view func()
		switch page {
		case "cue", "receive-cue":
			title = "Unic Cue"
			width, height, view = cuePreview(page == "receive-cue")
		case "stack", "stack-cursor":
			title = "Unic Floating Stack"
			width, height, view = stackPreview(page == "stack-cursor")
		}
		windowchrome.NewFramelessWindow(mygo.WindowOptions{
			Title:         title,
			Width:         width,
			Height:        height,
			Transparent:   true,
			DisableShadow: true,
			DisableResize: true,
			Content:       ui.View(view),
		})
	})
	return mygo.App.Run()
}

func cuePreview(receiving bool) (int, int, func()) {
	state := cuehelper.PillState{Language: "zh-CN", Shortcut: "Space", Progress: 0.7}
	if receiving {
		state.Receive = &cuehelper.ReceiveSnapshot{
			OperationID:   "preview-transfer",
			Phase:         cuehelper.ReceivePhaseReceiving,
			PeerName:      "MacBook Pro",
			ContentKind:   "file",
			FileCount:     3,
			BytesReceived: 12 << 20,
			TotalBytes:    20 << 20,
			Fraction:      0.6,
		}
	} else {
		state.Slot = &api.CueSlot{
			CueID: "preview-action",
			Actions: []api.CueActionItem{
				{Key: "open", Title: "打开链接", Icon: "globe"},
				{Key: "qr", Title: "生成二维码", Icon: "qr"},
				{Key: "text", Title: "转纯文本", Icon: "text"},
			},
		}
	}
	width, height := cue.WindowSize(state)
	return width, height, func() {
		cue.RenderPill(state, cue.PillCallbacks{})
	}
}

func stackPreview(cursor bool) (int, int, func()) {
	mode := stackui.DisplayControlBar
	if cursor {
		mode = stackui.DisplayCursorStack
	}
	snapshot := stackhelper.Snapshot{
		Active:          true,
		Mode:            stackhelper.ModeMultiSelect,
		Capacity:        8,
		ShortcutsActive: true,
		Items: []stackhelper.Entry{
			{Kind: "text", Title: "下周发布清单"},
			{Kind: "text", Title: "项目会议纪要"},
			{Kind: "text", Title: "设计评审待办"},
		},
	}
	cat := stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}
	width, height := stackui.WindowSize(mode, snapshot)
	return width, height, func() {
		current := ui.NewSignalFunc(snapshot, nil)
		move := func(delta int) {
			next := current.Peek()
			next.Index = (next.Index + len(next.Items) + delta) % len(next.Items)
			current.Set(next)
		}
		stackui.RenderLive(ui.NewSignal(mode), current, ui.NewSignal(cat), "zh-CN", stackui.Callbacks{
			OnPrev: func() { move(-1) },
			OnNext: func() { move(1) },
		})
	}
}
