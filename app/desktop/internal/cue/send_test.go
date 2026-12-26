package cue

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
)

func TestRenderLivePillSendProgressAndCancel(t *testing.T) {
	const lang = "en"
	send := cuehelper.SendSnapshot{
		OperationID: "op-live",
		RequestID:   "req-live",
		Phase:       cuehelper.SendPhaseSending,
		TargetName:  "Work PC",
		TargetCount: 1,
		BytesSent:   25 << 20,
		TotalBytes:  100 << 20,
		Fraction:    0.25,
	}
	state := ui.NewSignal(cuehelper.PillState{Send: &send, Language: lang})
	var cancelOp, cancelReq string
	tt := ui.NewTester(func() {
		RenderLivePill(state, PillCallbacks{
			OnCancelSend: func(opID, reqID string) {
				cancelOp, cancelReq = opID, reqID
			},
		})
	}, 520, 100)
	t.Cleanup(tt.Close)

	if _, ok := tt.Find("Sending to Work PC"); !ok {
		t.Fatalf("missing send title, texts=%v", tt.Texts())
	}
	if _, ok := tt.Find("25%"); !ok {
		t.Fatalf("missing initial progress, texts=%v", tt.Texts())
	}

	next := send
	next.BytesSent = 80 << 20
	next.Fraction = 0.8
	state.Set(cuehelper.PillState{Send: &next, Language: lang})
	tt.Frame()
	if _, ok := tt.Find("80%"); !ok {
		t.Fatalf("send progress did not update, texts=%v", tt.Texts())
	}

	if err := tt.Click(i18n.Translate(lang, "取消发送")); err != nil {
		t.Fatalf("click cancel send: %v", err)
	}
	if cancelOp != "op-live" || cancelReq != "req-live" {
		t.Fatalf("OnCancelSend got (%q, %q), want (op-live, req-live)", cancelOp, cancelReq)
	}

	// Short completed send pill displays completion title and close button.
	done := cuehelper.SendSnapshot{
		OperationID: "op-short",
		Phase:       cuehelper.SendPhaseCompleted,
		TargetName:  "Work PC",
		TargetCount: 1,
		SentCount:   1,
		Fraction:    1,
	}
	state.Set(cuehelper.PillState{Send: &done, Language: lang})
	tt.Frame()
	if _, ok := tt.Find("Sent to Work PC"); !ok {
		t.Fatalf("missing completed title, texts=%v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, i18n.Translate(lang, "关闭")); !ok {
		t.Fatalf("missing close button on completed send pill")
	}
}

func TestSendCueScreenshots(t *testing.T) {
	outDir := os.Getenv("UNIC_SEND_CUE_ARTIFACTS")
	if outDir == "" {
		t.Skip("set UNIC_SEND_CUE_ARTIFACTS to export Send Cue screenshots")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	scenarios := []struct {
		name  string
		state cuehelper.PillState
	}{
		{
			name: "send-cue-progress",
			state: cuehelper.PillState{
				AnimTime: 0.4,
				Send: &cuehelper.SendSnapshot{
					OperationID: "op-prog",
					RequestID:   "req-prog",
					Phase:       cuehelper.SendPhaseSending,
					TargetName:  "工作电脑",
					TargetCount: 1,
					BytesSent:   30 << 20,
					TotalBytes:  48 << 20,
					Fraction:    0.625,
				},
			},
		},
		{
			name: "send-cue-completed-short",
			state: cuehelper.PillState{
				Send: &cuehelper.SendSnapshot{
					OperationID: "op-done",
					Phase:       cuehelper.SendPhaseCompleted,
					TargetName:  "工作电脑",
					TargetCount: 1,
					SentCount:   1,
					Fraction:    1,
				},
			},
		},
		{
			name: "send-cue-completed-multi",
			state: cuehelper.PillState{
				Send: &cuehelper.SendSnapshot{
					OperationID: "op-done-all",
					Phase:       cuehelper.SendPhaseCompleted,
					TargetCount: 3,
					SentCount:   3,
					Fraction:    1,
				},
			},
		},
		{
			name: "send-cue-failed",
			state: cuehelper.PillState{
				Send: &cuehelper.SendSnapshot{
					OperationID: "op-fail",
					Phase:       cuehelper.SendPhaseFailed,
					TargetName:  "工作电脑",
					TargetCount: 1,
					FailedCount: 1,
					BytesSent:   20 << 20,
					TotalBytes:  48 << 20,
					Fraction:    0.42,
				},
			},
		},
	}
	for _, sc := range scenarios {
		for _, dark := range []bool{false, true} {
			w, h := WindowSize(sc.state)
			bgCol := s.RGB(0xe3, 0xe8, 0xf2)
			theme := "light"
			if dark {
				bgCol = s.RGB(0x16, 0x19, 0x22)
				theme = "dark"
			}
			img := ui.Render(func() {
				c := ui.Current()
				th := *c.Theme()
				th.Dark = dark
				c.SetTheme(&th)
				ui.Box().Key("shot-bg").Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(bgCol)).Children(func() {
					RenderPill(sc.state, PillCallbacks{})
				})
			}, w, h, 2)
			p := filepath.Join(outDir, sc.name+"-"+theme+".png")
			f, err := os.Create(p)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
		}
	}
}
