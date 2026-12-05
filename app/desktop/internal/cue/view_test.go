package cue

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	api "github.com/uniclipboard/unic/internal/localapi"
)

func TestRenderPillAllScenariosAndIcons(t *testing.T) {
	// Every declared icon + unknown fallback must resolve without panicking.
	for _, name := range []string{"", "link", "external-link", "globe", "app-window", "app", "folder", "folder-open", "file", "file-text", "mail", "share", "qr", "text", "code", "copy", "unknown-plugin-icon"} {
		if svg := actionIconSVG(name); svg == nil {
			t.Fatalf("nil svg for icon %q", name)
		}
	}
	if closeIconSVG() == nil {
		t.Fatal("nil close icon svg")
	}
	for _, phase := range []ReceivePhase{ReceivePhaseReceiving, ReceivePhaseCompleted, ReceivePhaseFailed} {
		if receiveStatusIconSVG(phase) == nil {
			t.Fatalf("nil receive status svg for phase %v", phase)
		}
	}

	scenarios := []struct {
		name  string
		state PillState
	}{
		{
			name: "single",
			state: PillState{
				Shortcut: "Space",
				Progress: 0.72,
				Slot: &api.CueSlot{
					CueID:     "cue-single",
					HistoryID: "h1",
					Actions: []api.CueActionItem{
						{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: "打开网页", Icon: "globe"},
					},
				},
			},
		},
		{
			name: "dual",
			state: PillState{
				Shortcut: "Space",
				Progress: 0.65,
				Slot: &api.CueSlot{
					CueID:     "cue-dual",
					HistoryID: "h2",
					Actions: []api.CueActionItem{
						{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: "打开链接", Icon: "globe"},
						{Key: "wenshushu/share", PluginID: "wenshushu", Title: "文叔叔分享", Icon: "share"},
					},
				},
			},
		},
		{
			name: "triple",
			state: PillState{
				Shortcut: "Space",
				Progress: 0.45,
				Slot: &api.CueSlot{
					CueID:     "cue-triple",
					HistoryID: "h3",
					Actions: []api.CueActionItem{
						{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: "打开链接", Icon: "globe"},
						{Key: "qr/show", PluginID: "qr", Title: "生成二维码", Icon: "qr"},
						{Key: "text/plain", PluginID: "text", Title: "转纯文本", Icon: "text"},
					},
				},
			},
		},
		{
			name: "receive_determinate",
			state: PillState{
				AnimTime: 0.4,
				Receive: &ReceiveSnapshot{
					OperationID:   "op-det",
					Phase:         ReceivePhaseReceiving,
					PeerName:      "MacBook Pro",
					ContentKind:   "file",
					FileCount:     1,
					BytesReceived: 30 << 20,
					TotalBytes:    48 << 20,
					Fraction:      0.625,
				},
			},
		},
		{
			name: "receive_indeterminate",
			state: PillState{
				AnimTime: 0.65,
				Receive: &ReceiveSnapshot{
					OperationID:   "op-indet",
					Phase:         ReceivePhaseReceiving,
					PeerName:      "iPad",
					ContentKind:   "file",
					FileCount:     3,
					BytesReceived: 2400 * 1024,
					TotalBytes:    0,
					Indeterminate: true,
				},
			},
		},
		{
			name: "receive_completed",
			state: PillState{
				Receive: &ReceiveSnapshot{
					OperationID:   "op-done",
					Phase:         ReceivePhaseCompleted,
					PeerName:      "MacBook Pro",
					ContentKind:   "file",
					FileCount:     1,
					BytesReceived: 48 << 20,
					TotalBytes:    48 << 20,
					Fraction:      1,
				},
			},
		},
		{
			name: "receive_failed",
			state: PillState{
				Receive: &ReceiveSnapshot{
					OperationID:   "op-fail",
					Phase:         ReceivePhaseFailed,
					PeerName:      "MacBook Pro",
					ContentKind:   "directory",
					BytesReceived: 55 << 20,
					TotalBytes:    120 << 20,
					Fraction:      0.46,
				},
			},
		},
		{
			name: "morph_mid",
			state: PillState{
				Shortcut: "Space",
				Progress: 0.96,
				MorphT:   0.52,
				PrevRecv: &ReceiveSnapshot{
					OperationID:   "op-morph",
					Phase:         ReceivePhaseCompleted,
					PeerName:      "MacBook Pro",
					ContentKind:   "file",
					FileCount:     1,
					BytesReceived: 48 << 20,
					TotalBytes:    48 << 20,
					Fraction:      1,
				},
				Slot: &api.CueSlot{
					CueID:     "cue-morph",
					HistoryID: "hm",
					Actions: []api.CueActionItem{
						{Key: "host.open/file", Kind: api.CueActionKindHostOpen, Title: "打开文件", Icon: "file"},
						{Key: "host.open/reveal", Kind: api.CueActionKindHostOpen, Title: "访达中显示", Icon: "folder"},
					},
				},
			},
		},
	}

	outDir := os.Getenv("CUE_RENDER_OUT")
	for _, sc := range scenarios {
		for _, dark := range []bool{true, false} {
			w, h := WindowSize(sc.state)
			// 1. Verify root transparency directly (without backdrop): corner must be A == 0.
			raw := ui.Render(func(c *ui.Context) {
				th := *c.Theme()
				th.Dark = dark
				c.SetTheme(&th)
				RenderPill(c, sc.state, PillCallbacks{})
			}, w, h, 2)
			if raw == nil || raw.Bounds().Dx() != w*2 || raw.Bounds().Dy() != h*2 {
				t.Fatalf("unexpected rendered image for %s dark=%v", sc.name, dark)
			}
			if corner := raw.RGBAAt(0, 0); corner.A != 0 {
				t.Fatalf("%s dark=%v expected transparent corner (A=0), got %+v", sc.name, dark, corner)
			}
			center := raw.RGBAAt(w, (ShadowPadTop+PillHeight/2)*2)
			if center.A < 200 {
				t.Fatalf("%s dark=%v expected visible pill pixel at center, got %+v", sc.name, dark, center)
			}

			if outDir != "" {
				bgCol := ui.RGB(0xe3, 0xe8, 0xf2)
				if dark {
					bgCol = ui.RGB(0x16, 0x19, 0x22)
				}
				img := ui.Render(func(c *ui.Context) {
					th := *c.Theme()
					th.Dark = dark
					c.SetTheme(&th)
					ui.Box(c.Key("test-backdrop")).Fill().Background(bgCol).Children(func() {
						RenderPill(c, sc.state, PillCallbacks{})
					})
				}, w, h, 2)
				theme := "light"
				if dark {
					theme = "dark"
				}
				p := filepath.Join(outDir, sc.name+"_"+theme+".png")
				f, err := os.Create(p)
				if err != nil {
					t.Fatalf("create %s: %v", p, err)
				}
				if err := png.Encode(f, img); err != nil {
					_ = f.Close()
					t.Fatalf("encode %s: %v", p, err)
				}
				_ = f.Close()
			}
		}
	}
}
