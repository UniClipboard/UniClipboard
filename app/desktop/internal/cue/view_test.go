package cue

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/uniclipboard/unic/app/desktop/internal/cueview"
	cuemodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/cue"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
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
	for _, phase := range []cuemodel.ReceivePhase{cuemodel.ReceivePhaseReceiving, cuemodel.ReceivePhaseCompleted, cuemodel.ReceivePhaseFailed} {
		if receiveStatusIconSVG(phase) == nil {
			t.Fatalf("nil receive status svg for phase %v", phase)
		}
	}

	scenarios := []struct {
		name  string
		state cuemodel.PillState
	}{
		{
			name: "single",
			state: cuemodel.PillState{
				Shortcut: "Space",
				Progress: 0.72,
				Slot: &cuemodel.Slot{
					CueID: "cue-single",

					Actions: []cuemodel.Action{
						{Key: "host.open/url", HostOpen: true, Title: "打开网页", Icon: "globe"},
					},
				},
			},
		},
		{
			name: "dual",
			state: cuemodel.PillState{
				Shortcut: "Space",
				Progress: 0.65,
				Slot: &cuemodel.Slot{
					CueID: "cue-dual",

					Actions: []cuemodel.Action{
						{Key: "host.open/url", HostOpen: true, Title: "打开链接", Icon: "globe"},
						{Key: "wenshushu/share", Title: "文叔叔分享", Icon: "share"},
					},
				},
			},
		},
		{
			name: "triple",
			state: cuemodel.PillState{
				Shortcut: "Space",
				Progress: 0.45,
				Slot: &cuemodel.Slot{
					CueID: "cue-triple",

					Actions: []cuemodel.Action{
						{Key: "host.open/url", HostOpen: true, Title: "打开链接", Icon: "globe"},
						{Key: "qr/show", Title: "生成二维码", Icon: "qr"},
						{Key: "text/plain", Title: "转纯文本", Icon: "text"},
					},
				},
			},
		},
		{
			name: "receive_determinate",
			state: cuemodel.PillState{
				AnimTime: 0.4,
				Receive: &cuemodel.ReceiveSnapshot{
					OperationID:   "op-det",
					Phase:         cuemodel.ReceivePhaseReceiving,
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
			state: cuemodel.PillState{
				AnimTime: 0.65,
				Receive: &cuemodel.ReceiveSnapshot{
					OperationID:   "op-indet",
					Phase:         cuemodel.ReceivePhaseReceiving,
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
			state: cuemodel.PillState{
				Receive: &cuemodel.ReceiveSnapshot{
					OperationID:   "op-done",
					Phase:         cuemodel.ReceivePhaseCompleted,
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
			state: cuemodel.PillState{
				Receive: &cuemodel.ReceiveSnapshot{
					OperationID:   "op-fail",
					Phase:         cuemodel.ReceivePhaseFailed,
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
			state: cuemodel.PillState{
				Shortcut: "Space",
				Progress: 0.96,
				MorphT:   0.52,
				PrevRecv: &cuemodel.ReceiveSnapshot{
					OperationID:   "op-morph",
					Phase:         cuemodel.ReceivePhaseCompleted,
					PeerName:      "MacBook Pro",
					ContentKind:   "file",
					FileCount:     1,
					BytesReceived: 48 << 20,
					TotalBytes:    48 << 20,
					Fraction:      1,
				},
				Slot: &cuemodel.Slot{
					CueID: "cue-morph",

					Actions: []cuemodel.Action{
						{Key: "host.open/file", HostOpen: true, Title: "打开文件", Icon: "file"},
						{Key: "host.open/reveal", HostOpen: true, Title: "访达中显示", Icon: "folder"},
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
			raw := ui.Render(func() {
				c := ui.Current()
				th := *c.Theme()
				th.Dark = dark
				c.SetTheme(&th)
				RenderPill(sc.state, PillCallbacks{})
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
				bgCol := s.RGB(0xe3, 0xe8, 0xf2)
				if dark {
					bgCol = s.RGB(0x16, 0x19, 0x22)
				}
				img := ui.Render(func() {
					c := ui.Current()
					th := *c.Theme()
					th.Dark = dark
					c.SetTheme(&th)
					ui.Box().Key("test-backdrop").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bgCol)).Children(func() {
						RenderPill(sc.state, PillCallbacks{})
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

func TestRetainedPillProgressMorphAndActions(t *testing.T) {
	const lang = "en"
	recv := cuemodel.ReceiveSnapshot{OperationID: "inbound", Phase: cuemodel.ReceivePhaseReceiving, TotalBytes: 100, BytesReceived: 25, Fraction: .25}
	start := cuemodel.PillState{Receive: &recv, Language: lang}
	state := ui.NewSignal(start)
	var layoutID, cancelled, triggered, dismissed string
	var bounds ui.Rect
	var hovered bool
	mounts := 0
	tt := ui.NewTester(func() {
		mounts++
		RenderLivePill(state, PillCallbacks{
			OnTrigger:       func(id, action string) { triggered = id + ":" + action },
			OnDismiss:       func(id string) { dismissed = id },
			OnCancelReceive: func(id string) { cancelled = id },
			OnHover:         func(in bool) { hovered = in },
			OnLayout:        func(id string, r ui.Rect) { layoutID, bounds = id, r },
		})
	}, 500, 100)
	t.Cleanup(tt.Close)

	progressed := recv
	progressed.Fraction = .75
	progressed.BytesReceived = 75
	start.Receive = &progressed
	state.Set(start)
	tt.Frame()
	if _, ok := tt.Find("75%"); !ok {
		t.Fatal("receive progress did not update in the mounted pill")
	}
	if err := tt.Click(i18n.Translate(lang, "放弃接收")); err != nil {
		t.Fatal(err)
	}
	if cancelled != recv.OperationID || !hovered {
		t.Fatalf("receive button dispatched cancel=%q and hover=%v", cancelled, hovered)
	}
	tt.MoveTo(ui.Point{X: 1, Y: 1})
	if hovered {
		t.Fatal("leaving the capsule did not resume its countdown")
	}

	finished := progressed
	finished.Phase = cuemodel.ReceivePhaseCompleted
	morph := cuemodel.PillState{
		Language: lang,
		PrevRecv: &finished,
		MorphT:   .5,
		Progress: .9,
		Slot: &cuemodel.Slot{CueID: "first", Actions: []cuemodel.Action{
			{Key: "open", Title: "Open first"},
		}},
	}
	state.Set(morph)
	tt.Frame()
	tt.Frame()
	if layoutID != "first" || bounds.H != PillHeight || bounds.W <= 0 {
		t.Fatalf("morph did not acknowledge its painted action bounds: %q %+v", layoutID, bounds)
	}
	if _, ok := tt.Find("Open first"); !ok {
		t.Fatal("morph did not mount its action layer")
	}

	morph.PrevRecv = nil
	morph.MorphT = 1
	morph.Slot = &cuemodel.Slot{CueID: "second", Actions: []cuemodel.Action{
		{Key: "open", Title: "Open next"},
	}}
	state.Set(morph)
	tt.Frame()
	tt.Frame()
	if layoutID != "second" || bounds.H != PillHeight {
		t.Fatalf("replacement action did not acknowledge its painted bounds: %q %+v", layoutID, bounds)
	}
	if err := tt.Click("Open next"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(i18n.Translate(lang, "关闭")); err != nil {
		t.Fatal(err)
	}
	if triggered != "second:open" || dismissed != "second" || mounts != 1 {
		t.Fatalf("replacement action dispatched trigger=%q dismiss=%q with %d mounts", triggered, dismissed, mounts)
	}
}

func TestHostActionsFollowTheDesktopLanguage(t *testing.T) {
	// Titles emitted by matchHostQuickOpen in app/service/internal/host/quickopen.go.
	titles := []string{"打开网页", "打开应用", "在文件夹中显示", "发送邮件", "打开文件"}
	for _, lang := range []string{"en", "ja", "pt-BR", "ru", "de"} {
		for _, title := range titles {
			want := i18n.Translate(lang, title)
			if want == title {
				t.Errorf("%s has no %s translation", title, lang)
				continue
			}
			state := cuemodel.PillState{Language: lang, Slot: &cuemodel.Slot{CueID: "host", Actions: []cuemodel.Action{
				{Key: "primary", HostOpen: true, Title: title},
				{Key: "secondary", HostOpen: true, Title: title},
			}}}
			w, h := WindowSize(state)
			tt := ui.NewTester(func() { RenderPill(state, PillCallbacks{}) }, float32(w), float32(h))
			if _, ok := tt.Find(title); ok {
				t.Errorf("%s pill shows the untranslated title %s", lang, title)
			}
			if _, ok := tt.Find(want); !ok {
				t.Errorf("%s pill does not show %q", lang, want)
			}
			if _, ok := tt.AccessByRole(ui.RoleButton, want); !ok {
				t.Errorf("%s pill has no button labelled %q", lang, want)
			}
			tt.Close()
		}
	}
}

func TestPluginActionTitleIsNotTranslated(t *testing.T) {
	const title = "打开文件"
	state := cuemodel.PillState{Language: "en", Slot: &cuemodel.Slot{CueID: "plugin", Actions: []cuemodel.Action{
		{Key: "plugin/open", Title: title},
	}}}
	w, h := WindowSize(state)
	tt := ui.NewTester(func() { RenderPill(state, PillCallbacks{}) }, float32(w), float32(h))
	t.Cleanup(tt.Close)
	if _, ok := tt.AccessByRole(ui.RoleButton, title); !ok {
		t.Fatalf("plugin action does not keep its declared title %q", title)
	}
}

func TestActionPillWidthFitsTranslatedTitles(t *testing.T) {
	state := cuemodel.PillState{Slot: &cuemodel.Slot{CueID: "files", Actions: []cuemodel.Action{
		{Key: "reveal", HostOpen: true, Title: "在文件夹中显示"},
		{Key: "file", HostOpen: true, Title: "打开文件"},
	}}}
	source := cueview.EstimatePillWidth(state)
	state.Language = "de"
	if got := cueview.EstimatePillWidth(state); got <= source {
		t.Fatalf("German pill width %d does not grow past the source-title width %d", got, source)
	}
}
