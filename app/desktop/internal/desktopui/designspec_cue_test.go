package desktopui

import (
	"fmt"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/cue"
	"github.com/uniclipboard/unic/app/desktop/internal/cuehelper"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
	api "github.com/uniclipboard/unic/internal/localapi"
)

func shouldSaveDesignSpecShot(shotDir string, hasViolations bool) bool {
	if shotDir == "" {
		return false
	}
	if os.Getenv("UNIC_DESIGNSPEC_SHOT_ON_FAIL") == "1" {
		return hasViolations
	}
	return true
}

func TestDesignSpecCueAlignment(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, sc := range spec.CueScenes {
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				for _, scale := range matrix.Scales {
					scaleTag := fmt.Sprintf("%.0fx", scale)
					name := sc.ID + "/" + theme + "/" + locale + "/" + scaleTag
					t.Run(name, func(t *testing.T) {
						rawTT, compImg, vp, translate := renderCueGateScene(t, spec, sc.ID, theme, locale, scale)
						ctx := designspec.EvalContext{
							Scene:    sc.ID,
							Theme:    theme,
							Locale:   locale,
							Viewport: vp,
							Scale:    scale,
						}
						vs := designspec.EvaluateCueCapsule(designspec.CueEvalInput{
							Spec:      spec,
							Scene:     sc,
							Context:   ctx,
							RawImg:    rawTT.Image(),
							CompImg:   compImg,
							Nodes:     rawTT.AccessAll(),
							Translate: translate,
						})
						if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
							safeID := strings.ReplaceAll(sc.ID, ":", "_")
							outImg := compImg
							if len(vs) > 0 {
								outImg = designspec.AnnotateImage(compImg, vs, scale)
							}
							saveDesignSpecShot(t, shotDir, safeID+"-"+theme+"-"+locale+"-"+scaleTag+".png", outImg)
						}
						if len(vs) > 0 {
							t.Fatalf("cue pixel alignment violations:\n%s", designspec.FormatViolations(vs))
						}
					})
				}
			}
		}
	}
}

func TestDesignSpecCueTransitions(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")

	for _, tr := range spec.CueTransitions {
		for _, theme := range []string{"light", "dark"} {
			t.Run(tr.ID+"/"+theme, func(t *testing.T) {
				vs, afterImg, vp := runCueTransitionSpec(t, tr, theme)
				if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) && afterImg != nil {
					safeID := strings.ReplaceAll(tr.ID, ":", "_")
					outImg := designspec.AnnotateImage(afterImg, vs, 1)
					saveDesignSpecShot(t, shotDir, safeID+"-"+theme+"-diff.png", outImg)
				}
				if len(vs) > 0 {
					_ = vp
					t.Fatalf("cue transition violations:\n%s", designspec.FormatViolations(vs))
				}
			})
		}
	}
}

func TestDesignSpecCueMorphContinuity(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, morph := range spec.CueMorphs {
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				t.Run(morph.ID+"/"+theme+"/"+locale, func(t *testing.T) {
					frames := make([]designspec.CueMorphFrame, 0, len(morph.Keyframes))
					opts := ui.TesterOptions{
						Dark:        theme == "dark",
						Preferences: ui.Preferences{ReduceMotion: true},
					}
					for _, kf := range morph.Keyframes {
						st := actionCueMorphState(locale, kf)
						w, h := cue.WindowSize(st)
						tt := ui.NewTesterWith(func() {
							cue.RenderPill(st, cue.PillCallbacks{})
						}, float32(w), float32(h), opts)
						tt.Frame()
						frames = append(frames, designspec.CueMorphFrame{
							T:        kf,
							RawImg:   cloneRGBA(tt.Image()),
							Nodes:    tt.AccessAll(),
							Viewport: designspec.Viewport{Name: "cue", Width: w, Height: h},
						})
						tt.Close()
					}
					ctx := designspec.EvalContext{
						Scene:    morph.Scene,
						Theme:    theme,
						Locale:   locale,
						Viewport: frames[0].Viewport,
						Scale:    1,
					}
					tr := func(s string) string { return i18n.Translate(locale, s) }
					vs := designspec.EvaluateCueMorphContinuity(spec, morph, ctx, frames, tr)
					if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) && len(frames) > 0 {
						safeID := strings.ReplaceAll(morph.ID, ":", "_")
						mid := frames[len(frames)/2]
						outImg := designspec.AnnotateImage(mid.RawImg, vs, 1)
						saveDesignSpecShot(t, shotDir, safeID+"-"+theme+"-"+locale+"-morph.png", outImg)
					}
					if len(vs) > 0 {
						t.Fatalf("cue morph continuity violations:\n%s", designspec.FormatViolations(vs))
					}
				})
			}
		}
	}
}

func renderCueGateScene(t *testing.T, spec *designspec.CompiledSpec, sceneID, theme, locale string, scale float32) (*ui.Tester, *image.RGBA, designspec.Viewport, designspec.TranslateFunc) {
	t.Helper()
	dark := theme == "dark"
	opts := ui.TesterOptions{
		Dark:        dark,
		Preferences: ui.Preferences{ReduceMotion: true},
	}
	backdrop := spec.CueBackdropFor(theme)
	tr := func(s string) string { return i18n.Translate(locale, s) }

	if variant, ok := strings.CutPrefix(sceneID, "action-cue:"); ok {
		st := actionCueDesignSpecState(variant, locale)
		w, h := cue.WindowSize(st)
		rawTT := ui.NewTesterWith(func() {
			cue.RenderPill(st, cue.PillCallbacks{})
		}, float32(w), float32(h), opts)
		t.Cleanup(rawTT.Close)
		if scale != 1 {
			rawTT.SetScale(scale)
		}
		rawTT.Frame()

		compTT := ui.NewTesterWith(func() {

			ui.Box().Key("cue-gate-backdrop").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(backdrop)).Children(func() {
				cue.RenderPill(st, cue.PillCallbacks{})
			})
		}, float32(w), float32(h), opts)
		defer compTT.Close()
		if scale != 1 {
			compTT.SetScale(scale)
		}
		compTT.Frame()
		return rawTT, cloneRGBA(compTT.Image()), designspec.Viewport{Name: "cue", Width: w, Height: h}, tr
	}

	if variant, ok := strings.CutPrefix(sceneID, "stack-cue:"); ok {
		snap := stackCueDesignSpecSnapshot(variant)
		catFrame := stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}
		if variant == "completed" {
			catFrame.Mood = stackui.CatHappy
		}
		w, h := stackui.WindowSize(stackui.DisplayControlBar, snap)
		rawTT := ui.NewTesterWith(func() {
			stackui.Render(stackui.DisplayControlBar, snap, catFrame, locale, stackui.Callbacks{})
		}, float32(w), float32(h), opts)
		t.Cleanup(rawTT.Close)
		if scale != 1 {
			rawTT.SetScale(scale)
		}
		rawTT.Frame()

		compTT := ui.NewTesterWith(func() {

			ui.Box().Key("cue-gate-backdrop").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(backdrop)).Children(func() {
				stackui.Render(stackui.DisplayControlBar, snap, catFrame, locale, stackui.Callbacks{})
			})
		}, float32(w), float32(h), opts)
		defer compTT.Close()
		if scale != 1 {
			compTT.SetScale(scale)
		}
		compTT.Frame()
		return rawTT, cloneRGBA(compTT.Image()), designspec.Viewport{Name: "cue", Width: w, Height: h}, tr
	}

	t.Fatalf("unknown cue scene id %q", sceneID)
	return nil, nil, designspec.Viewport{}, nil
}

func actionCueDesignSpecState(variant, locale string) cuehelper.PillState {
	tr := func(s string) string { return i18n.Translate(locale, s) }
	switch variant {
	case "single":
		return cuehelper.PillState{
			Language: locale,
			Shortcut: "Space",
			Progress: 0.72,
			Slot: &api.CueSlot{
				CueID:     "cue-single",
				HistoryID: "h1",
				Actions: []api.CueActionItem{
					{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: tr("打开链接"), Icon: "globe"},
				},
			},
		}
	case "dual":
		return cuehelper.PillState{
			Language: locale,
			Shortcut: "Space",
			Progress: 0.65,
			Slot: &api.CueSlot{
				CueID:     "cue-dual",
				HistoryID: "h2",
				Actions: []api.CueActionItem{
					{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: tr("打开链接"), Icon: "globe"},
					{Key: "wenshushu/share", PluginID: "wenshushu", Title: "文叔叔分享", Icon: "share"},
				},
			},
		}
	case "triple":
		return cuehelper.PillState{
			Language: locale,
			Shortcut: "Space",
			Progress: 0.45,
			Slot: &api.CueSlot{
				CueID:     "cue-triple",
				HistoryID: "h3",
				Actions: []api.CueActionItem{
					{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: tr("打开链接"), Icon: "globe"},
					{Key: "qr/show", PluginID: "qr", Title: "生成二维码", Icon: "qr"},
					{Key: "text/plain", PluginID: "text", Title: "转纯文本", Icon: "text"},
				},
			},
		}
	case "receive-determinate":
		return cuehelper.PillState{
			Language: locale,
			AnimTime: 0.4,
			Receive: &cuehelper.ReceiveSnapshot{
				OperationID:   "op-det",
				Phase:         cuehelper.ReceivePhaseReceiving,
				PeerName:      "MacBook Pro",
				ContentKind:   "file",
				FileCount:     1,
				BytesReceived: 30 << 20,
				TotalBytes:    48 << 20,
				Fraction:      0.625,
			},
		}
	case "receive-indeterminate":
		return cuehelper.PillState{
			Language: locale,
			AnimTime: 0.65,
			Receive: &cuehelper.ReceiveSnapshot{
				OperationID:   "op-indet",
				Phase:         cuehelper.ReceivePhaseReceiving,
				PeerName:      "iPad",
				ContentKind:   "file",
				FileCount:     3,
				BytesReceived: 2400 * 1024,
				TotalBytes:    0,
				Indeterminate: true,
			},
		}
	case "receive-completed":
		return cuehelper.PillState{
			Language: locale,
			Receive: &cuehelper.ReceiveSnapshot{
				OperationID:   "op-done",
				Phase:         cuehelper.ReceivePhaseCompleted,
				PeerName:      "MacBook Pro",
				ContentKind:   "file",
				FileCount:     1,
				BytesReceived: 48 << 20,
				TotalBytes:    48 << 20,
				Fraction:      1,
			},
		}
	case "receive-failed":
		return cuehelper.PillState{
			Language: locale,
			Receive: &cuehelper.ReceiveSnapshot{
				OperationID:   "op-fail",
				Phase:         cuehelper.ReceivePhaseFailed,
				PeerName:      "MacBook Pro",
				ContentKind:   "directory",
				BytesReceived: 55 << 20,
				TotalBytes:    120 << 20,
				Fraction:      0.46,
			},
		}
	case "send-determinate":
		return cuehelper.PillState{
			Language: locale,
			AnimTime: 0.4,
			Send: &cuehelper.SendSnapshot{
				OperationID: "op-send-det",
				RequestID:   "req-send-det",
				Phase:       cuehelper.SendPhaseSending,
				TargetName:  "MacBook Pro",
				TargetCount: 1,
				BytesSent:   30 << 20,
				TotalBytes:  48 << 20,
				Fraction:    0.625,
			},
		}
	case "send-indeterminate":
		return cuehelper.PillState{
			Language: locale,
			AnimTime: 0.65,
			Send: &cuehelper.SendSnapshot{
				OperationID:   "op-send-indet",
				RequestID:     "req-send-indet",
				Phase:         cuehelper.SendPhaseSending,
				TargetCount:   3,
				BytesSent:     2400 * 1024,
				TotalBytes:    0,
				Indeterminate: true,
			},
		}
	case "send-completed":
		return cuehelper.PillState{
			Language: locale,
			Send: &cuehelper.SendSnapshot{
				OperationID: "op-send-done",
				RequestID:   "req-send-done",
				Phase:       cuehelper.SendPhaseCompleted,
				TargetName:  "MacBook Pro",
				TargetCount: 1,
				SentCount:   1,
				Fraction:    1,
			},
		}
	case "send-failed":
		return cuehelper.PillState{
			Language: locale,
			Send: &cuehelper.SendSnapshot{
				OperationID: "op-send-fail",
				RequestID:   "req-send-fail",
				Phase:       cuehelper.SendPhaseFailed,
				TargetName:  "MacBook Pro",
				TargetCount: 1,
				FailedCount: 1,
				BytesSent:   20 << 20,
				TotalBytes:  48 << 20,
				Fraction:    0.42,
			},
		}
	case "morph-mid":
		return actionCueMorphState(locale, 0.52)
	default:
		return cuehelper.PillState{}
	}
}

func actionCueMorphState(locale string, morphT float32) cuehelper.PillState {
	tr := func(s string) string { return i18n.Translate(locale, s) }
	return cuehelper.PillState{
		Language: locale,
		Shortcut: "Space",
		Progress: 0.96,
		MorphT:   morphT,
		PrevRecv: &cuehelper.ReceiveSnapshot{
			OperationID:   "op-morph",
			Phase:         cuehelper.ReceivePhaseCompleted,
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
				{Key: "host.open/url", Kind: api.CueActionKindHostOpen, Title: tr("打开链接"), Icon: "globe"},
				{Key: "wenshushu/share", PluginID: "wenshushu", Title: "文叔叔分享", Icon: "share"},
			},
		},
	}
}

func runCueTransitionSpec(t *testing.T, tr designspec.CueTransitionSpec, theme string) ([]designspec.Violation, *image.RGBA, designspec.Viewport) {
	t.Helper()
	opts := ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	}

	switch tr.Action {
	case "action_countdown_tick":
		st := actionCueDesignSpecState("dual", "zh-CN")
		w, h := cue.WindowSize(st)
		state := ui.NewSignal(st)
		tt := ui.NewTesterWith(func() {
			cue.RenderLivePill(state, cue.PillCallbacks{})
		}, float32(w), float32(h), opts)
		defer tt.Close()
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		beforeNodes := tt.AccessAll()
		dismiss, ok := tt.AccessByRole(ui.RoleButton, "关闭")
		if !ok {
			t.Fatal("missing dismiss button")
		}
		st.Progress = 0.35
		state.Set(st)
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())
		vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
		vs := designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract:     tr,
			Context:      designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg:    beforeImg,
			AfterImg:     afterImg,
			BeforeNodes:  beforeNodes,
			AfterNodes:   tt.AccessAll(),
			AllowedRects: []ui.Rect{expandRect(dismiss.Bounds, 2)},
		})
		return vs, afterImg, vp

	case "action_hover_primary":
		st := actionCueDesignSpecState("dual", "zh-CN")
		w, h := cue.WindowSize(st)
		tt := ui.NewTesterWith(func() {
			cue.RenderPill(st, cue.PillCallbacks{})
		}, float32(w), float32(h), opts)
		defer tt.Close()
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		beforeNodes := tt.AccessAll()
		primary, ok := tt.AccessByRole(ui.RoleButton, "打开链接")
		if !ok {
			t.Fatal("missing primary button")
		}
		tt.MoveTo(ui.Point{X: primary.Bounds.X + primary.Bounds.W/2, Y: primary.Bounds.Y + primary.Bounds.H/2})
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())
		vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
		vs := designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract:     tr,
			Context:      designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg:    beforeImg,
			AfterImg:     afterImg,
			BeforeNodes:  beforeNodes,
			AfterNodes:   tt.AccessAll(),
			AllowedRects: []ui.Rect{expandRect(primary.Bounds, 2)},
		})
		return vs, afterImg, vp

	case "action_hover_dismiss":
		st := actionCueDesignSpecState("dual", "zh-CN")
		w, h := cue.WindowSize(st)
		tt := ui.NewTesterWith(func() {
			cue.RenderPill(st, cue.PillCallbacks{})
		}, float32(w), float32(h), opts)
		defer tt.Close()
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		beforeNodes := tt.AccessAll()
		dismiss, ok := tt.AccessByRole(ui.RoleButton, "关闭")
		if !ok {
			t.Fatal("missing dismiss button")
		}
		tt.MoveTo(ui.Point{X: dismiss.Bounds.X + dismiss.Bounds.W/2, Y: dismiss.Bounds.Y + dismiss.Bounds.H/2})
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())
		vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
		vs := designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract:     tr,
			Context:      designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg:    beforeImg,
			AfterImg:     afterImg,
			BeforeNodes:  beforeNodes,
			AfterNodes:   tt.AccessAll(),
			AllowedRects: []ui.Rect{expandRect(dismiss.Bounds, 2)},
		})
		return vs, afterImg, vp

	case "receive_progress_step", "send_progress_step":
		return runTransferProgress(t, tr, theme, opts)

	case "stack_index_next":
		snap := stackCueDesignSpecSnapshot("active")
		catFrame := stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}
		w, h := stackui.WindowSize(stackui.DisplayControlBar, snap)
		mode, snapshot, cat := ui.NewSignal(stackui.DisplayControlBar), ui.NewSignalFunc(snap, nil), ui.NewSignal(catFrame)
		tt := ui.NewTesterWith(func() {
			stackui.RenderLive(mode, snapshot, cat, "zh", stackui.Callbacks{})
		}, float32(w), float32(h), opts)
		defer tt.Close()
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		beforeNodes := tt.AccessAll()
		prevBtn, ok := tt.AccessByRole(ui.RoleButton, "上一张")
		if !ok {
			t.Fatal("missing prev button")
		}
		snap.Index = 1
		snapshot.Set(snap)
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())
		vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
		allowed := ui.Rect{X: 0, Y: 0, W: prevBtn.Bounds.X - 2, H: float32(h)}
		vs := designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract:     tr,
			Context:      designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg:    beforeImg,
			AfterImg:     afterImg,
			BeforeNodes:  beforeNodes,
			AfterNodes:   tt.AccessAll(),
			AllowedRects: []ui.Rect{allowed},
		})
		return vs, afterImg, vp

	case "stack_cat_mood":
		snap := stackCueDesignSpecSnapshot("active")
		catFrame := stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}
		w, h := stackui.WindowSize(stackui.DisplayControlBar, snap)
		mode, snapshot, cat := ui.NewSignal(stackui.DisplayControlBar), ui.NewSignalFunc(snap, nil), ui.NewSignal(catFrame)
		tt := ui.NewTesterWith(func() {
			stackui.RenderLive(mode, snapshot, cat, "zh", stackui.Callbacks{})
		}, float32(w), float32(h), opts)
		defer tt.Close()
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		beforeNodes := tt.AccessAll()
		pill, ok := tt.AccessByRole(ui.RoleToolbar, "悬浮模式")
		if !ok {
			t.Fatal("missing stack cue toolbar")
		}
		catFrame = stackui.CatFrame{Mood: stackui.CatHappy, TailUp: false}
		cat.Set(catFrame)
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())
		vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
		// Allow only the perched cat region above pill.Y + 5 DIP (4 DIP paw overlap + 1 DIP AA).
		allowed := ui.Rect{X: 0, Y: 0, W: float32(w), H: pill.Bounds.Y + 5}
		vs := designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract:     tr,
			Context:      designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg:    beforeImg,
			AfterImg:     afterImg,
			BeforeNodes:  beforeNodes,
			AfterNodes:   tt.AccessAll(),
			AllowedRects: []ui.Rect{allowed},
		})
		return vs, afterImg, vp

	case "stack_hover_paste":
		snap := stackCueDesignSpecSnapshot("active")
		catFrame := stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}
		w, h := stackui.WindowSize(stackui.DisplayControlBar, snap)
		tt := ui.NewTesterWith(func() {
			stackui.Render(stackui.DisplayControlBar, snap, catFrame, "zh", stackui.Callbacks{})
		}, float32(w), float32(h), opts)
		defer tt.Close()
		tt.Frame()
		beforeImg := cloneRGBA(tt.Image())
		beforeNodes := tt.AccessAll()
		pasteBtn, ok := tt.AccessByRole(ui.RoleButton, "粘贴")
		if !ok {
			t.Fatal("missing paste button")
		}
		tt.MoveTo(ui.Point{X: pasteBtn.Bounds.X + pasteBtn.Bounds.W/2, Y: pasteBtn.Bounds.Y + pasteBtn.Bounds.H/2})
		tt.Frame()
		afterImg := cloneRGBA(tt.Image())
		vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
		vs := designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract:     tr,
			Context:      designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg:    beforeImg,
			AfterImg:     afterImg,
			BeforeNodes:  beforeNodes,
			AfterNodes:   tt.AccessAll(),
			AllowedRects: []ui.Rect{expandRect(pasteBtn.Bounds, 2)},
		})
		return vs, afterImg, vp

	default:
		t.Fatalf("unhandled cue transition action %q in %s", tr.Action, tr.ID)
		return nil, nil, designspec.Viewport{}
	}
}

func expandRect(r ui.Rect, pad float32) ui.Rect {
	return ui.Rect{
		X: r.X - pad,
		Y: r.Y - pad,
		W: r.W + 2*pad,
		H: r.H + 2*pad,
	}
}

func stackCueDesignSpecSnapshot(variant string) stackhelper.Snapshot {
	switch variant {
	case "empty":
		return stackhelper.Snapshot{
			Active:               true,
			Mode:                 stackhelper.ModeEmptyCollect,
			Capacity:             50,
			PasteInterceptActive: true,
		}
	case "single":
		return stackhelper.Snapshot{
			Active:               true,
			Mode:                 stackhelper.ModeMultiSelect,
			Items:                []stackhelper.Entry{{HistoryID: "h1", Kind: "text", Title: "alice@example.com"}},
			Index:                0,
			Capacity:             50,
			PasteInterceptActive: true,
		}
	case "full":
		return stackhelper.Snapshot{
			Active: true,
			Mode:   stackhelper.ModeMultiSelect,
			Items: []stackhelper.Entry{
				{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
				{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
			},
			Index:                0,
			Capacity:             2,
			Full:                 true,
			PasteInterceptActive: true,
		}
	case "error":
		return stackhelper.Snapshot{
			Active:               true,
			Mode:                 stackhelper.ModeMultiSelect,
			Items:                []stackhelper.Entry{{HistoryID: "h1", Kind: "text", Title: "alice@example.com"}},
			Index:                0,
			Capacity:             50,
			Error:                "Paste failed",
			PasteInterceptActive: true,
		}
	case "completed":
		return stackhelper.Snapshot{
			Active:    false,
			LastEvent: stackhelper.EventCompleted,
			Capacity:  50,
		}
	default: // "active"
		return stackhelper.Snapshot{
			Active: true,
			Mode:   stackhelper.ModeMultiSelect,
			Items: []stackhelper.Entry{
				{HistoryID: "h1", Kind: "text", Title: "alice@example.com"},
				{HistoryID: "h2", Kind: "link", Title: "https://unic.app"},
				{HistoryID: "h3", Kind: "text", Title: "third item"},
			},
			Index:                0,
			Capacity:             50,
			PasteInterceptActive: true,
		}
	}
}

// Render the same mounted Cue through changes of unit, digit count and phase.
// The old 25% to 55% comparison alone never changed either label's length.
func runTransferProgress(t *testing.T, tr designspec.CueTransitionSpec, theme string, opts ui.TesterOptions) ([]designspec.Violation, *image.RGBA, designspec.Viewport) {
	t.Helper()
	ctrl := cuehelper.NewController(5*time.Second, "Space", nil)
	defer ctrl.Close()
	ctrl.SetLanguage("zh-CN")
	now := time.Unix(100, 0)
	cancel := "取消发送"
	receive := tr.Action == "receive_progress_step"
	if receive {
		cancel = "放弃接收"
	}
	update := func(bytes int64, fraction float32, done bool) cuehelper.PillState {
		now = now.Add(150 * time.Millisecond)
		total := int64(48 << 20)
		if bytes < 0 {
			total, bytes = 0, 0
		}
		if receive {
			r := cuehelper.ReceiveSnapshot{OperationID: "receive", PeerName: "MacBook Air", ContentKind: "file", FileCount: 4,
				Phase: cuehelper.ReceivePhaseReceiving, TotalBytes: total, BytesReceived: bytes, Fraction: fraction, Indeterminate: total == 0}
			if done {
				r.Phase = cuehelper.ReceivePhaseCompleted
			}
			ctrl.UpdateReceive(r, now)
		} else {
			s := cuehelper.SendSnapshot{OperationID: "send", TargetName: "iPad", TargetCount: 1,
				Phase: cuehelper.SendPhaseSending, TotalBytes: total, BytesSent: bytes, Fraction: fraction, Indeterminate: total == 0}
			if done {
				s.Phase = cuehelper.SendPhaseCompleted
			}
			ctrl.UpdateSend(s, now)
		}
		ctrl.Advance(now)
		return ctrl.Snapshot()
	}
	initial := update(-1, 0, false)
	w, h := cue.WindowSize(initial)
	vp := designspec.Viewport{Name: "cue", Width: w, Height: h}
	state := ui.NewSignal(initial)
	tt := ui.NewTesterWith(func() {
		cue.RenderLivePill(state, cue.PillCallbacks{})
	}, float32(w), float32(h), opts)
	defer tt.Close()
	tt.Frame()
	dismiss, ok := tt.AccessByRole(ui.RoleButton, cancel)
	if !ok {
		t.Fatal("missing transfer cancel button")
	}
	toolbar := func() float32 {
		node, found := tt.AccessByRole(ui.RoleToolbar, "快捷操作")
		if !found {
			t.Fatal("missing transfer toolbar")
		}
		return node.Bounds.W
	}
	first := toolbar()
	allowed := ui.Rect{X: 0, Y: 0, W: dismiss.Bounds.X - 1, H: float32(h)}
	var vs []designspec.Violation
	var afterImg *image.RGBA
	for _, step := range []struct {
		bytes    int64
		progress float32
	}{
		{0, 0}, {2560, .00005}, {5 << 19, .05}, {12 << 20, .25}, {26 << 20, .55},
	} {
		beforeImg, beforeNodes := cloneRGBA(tt.Image()), tt.AccessAll()
		snap := update(step.bytes, step.progress, false)
		state.Set(snap)
		tt.Frame()
		if width, _ := cue.WindowSize(snap); width != w || toolbar() != first {
			t.Errorf("transfer at %d bytes resized window %d -> %d or pill %.1f -> %.1f", step.bytes, w, width, first, toolbar())
		}
		afterImg = cloneRGBA(tt.Image())
		vs = append(vs, designspec.EvaluateCueTransition(designspec.CueTransitionInput{
			Contract: tr, Context: designspec.EvalContext{Scene: tr.Scene, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1},
			BeforeImg: beforeImg, AfterImg: afterImg, BeforeNodes: beforeNodes, AfterNodes: tt.AccessAll(), AllowedRects: []ui.Rect{allowed},
		})...)
	}
	state.Set(update(48<<20, 1, true))
	tt.Frame()
	if toolbar() != first {
		t.Errorf("completion jumped from %.1f to %.1f DIP", first, toolbar())
	}
	frame := func(ms int) float32 {
		ctrl.Advance(now.Add(time.Duration(ms) * time.Millisecond))
		state.Set(ctrl.Snapshot())
		tt.Frame()
		return toolbar()
	}
	quarter := frame(90)
	frame(359)
	fast := ctrl.NeedsFastTick()
	end := frame(360)
	if !fast || ctrl.NeedsFastTick() || !(first > quarter && quarter > end && quarter-first < (end-first)/2) || frame(500) != end {
		t.Errorf("expected a 360 ms eased contraction, got %.1f -> %.1f -> %.1f DIP", first, quarter, end)
	}
	return vs, afterImg, vp
}
