package desktopui

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/app/desktop/internal/i18n"
	"github.com/uniclipboard/unic/app/desktop/internal/stackhelper"
	"github.com/uniclipboard/unic/app/desktop/internal/stackui"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/plugin"
)

func loadDesktopDesignSpec(t *testing.T) *designspec.CompiledSpec {
	t.Helper()
	specDir := filepath.Join("..", "..", "designspec")
	compiled, err := designspec.LoadDir(specDir)
	if err != nil {
		t.Fatalf("failed to compile desktop designspec from %s: %v", specDir, err)
	}
	return compiled
}

func TestDesignSpecLaws(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, sc := range spec.Scenes {
		viewports := matrix.Viewports
		if sc.CustomViewport != nil {
			viewports = []designspec.Viewport{*sc.CustomViewport}
		}
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				for _, vp := range viewports {
					for _, scale := range matrix.Scales {
						scaleTag := fmt.Sprintf("%.0fx", scale)
						name := sc.ID + "/" + theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
						t.Run(name, func(t *testing.T) {
							tt, translate := renderDesignSpecScene(sc.ID, theme, locale, vp, scale)

							ctx := designspec.EvalContext{
								Scene:    sc.ID,
								Theme:    theme,
								Locale:   locale,
								Viewport: vp,
								Scale:    scale,
							}
							nodes := tt.AccessAll()
							img := tt.Image()
							vs := designspec.EvaluateGeometry(spec, ctx, nodes, translate)
							vs = append(vs, designspec.EvaluateTextBleed(spec, ctx, img, nodes)...)
							vs = append(vs, designspec.EvaluateContrast(spec, ctx, img, nodes)...)
							vs = append(vs, designspec.EvaluateColorConstraints(spec, ctx, img, nodes, translate)...)
							if shotDir != "" {
								safeID := strings.ReplaceAll(sc.ID, ":", "_")
								outImg := img
								if len(vs) > 0 {
									outImg = designspec.AnnotateImage(img, vs, scale)
								}
								saveDesignSpecShot(t, shotDir, safeID+"-"+theme+"-"+locale+"-"+vp.Name+"-"+scaleTag+".png", outImg)
							}
							if len(vs) > 0 {
								t.Fatalf("designspec violations:\n%s", designspec.FormatViolations(vs))
							}
						})
					}
				}
			}
		}
	}
}

func renderDesignSpecScene(sceneID, theme, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
	opts := ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	}
	if sceneID == "quick-panel" {
		p := newQuickDemo(theme, "history")
		p.language = locale
		tt := ui.NewTesterWith(p.panel, vp.Width, vp.Height, opts)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, p.tr
	}
	if variant, ok := strings.CutPrefix(sceneID, "stack-cue:"); ok {
		return renderStackCueDesignSpecScene(variant, locale, vp, scale, opts)
	}

	page, subTab, hasSub := strings.Cut(sceneID, ":")
	d := newDemo(page, theme)
	d.language = locale
	if hasSub {
		switch {
		case page == "settings":
			d.settings.Value = subTab
		case page == "history" && subTab == "tag-editor":
			d.openTagEditor()
		case page == "history" && subTab == "send-picker":
			d.dockPickerOpen = true
		}
	}
	tt := ui.NewTesterWith(d.view, vp.Width, vp.Height, opts)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	return tt, d.tr
}

func renderStackCueDesignSpecScene(variant, locale string, vp designspec.Viewport, scale float32, opts ui.TesterOptions) (*ui.Tester, designspec.TranslateFunc) {
	snap := stackCueDesignSpecSnapshot(variant)
	catFrame := stackui.CatFrame{Mood: stackui.CatIdle, TailUp: true}
	if variant == "completed" {
		catFrame.Mood = stackui.CatHappy
	}
	tt := ui.NewTesterWith(func(c *ui.Context) {
		stackui.Render(c, stackui.DisplayControlBar, snap, catFrame, locale, stackui.Callbacks{})
	}, vp.Width, vp.Height, opts)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	return tt, func(s string) string { return i18n.Translate(locale, s) }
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

func saveDesignSpecShot(t *testing.T, dir, filename string, img *image.RGBA) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("mkdir %s: %v", dir, err)
	}
	f, err := os.Create(filepath.Join(dir, filename))
	if err != nil {
		t.Fatalf("create %s: %v", filename, err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil {
			t.Fatalf("close %s: %v", filename, cerr)
		}
	}()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode %s: %v", filename, err)
	}
}

func TestDesignSpecInteractions(t *testing.T) {
	spec := loadDesktopDesignSpec(t)

	for _, contract := range spec.Interactions {
		t.Run(contract.ID, func(t *testing.T) {
			switch contract.Action {
			case "history_copy":
				runHistoryCopyInteractionSpec(t, contract)
			case "devices_sync_toggle":
				runFastMutationSpec(t, contract, "devices", func(d *viewState, live *liveState) {
					live.busy = true
					live.busySince = time.Now().Add(30 * time.Second)
					_ = d
				})
			case "settings_sound_toggle":
				runFastMutationSpec(t, contract, "settings", func(d *viewState, live *liveState) {
					live.busy = true
					live.busySince = time.Now().Add(30 * time.Second)
					_ = d
				})
			default:
				t.Fatalf("unhandled interaction action %q in %s", contract.Action, contract.ID)
			}
		})
	}
}

func settleIdleFrame(tt *ui.Tester) *image.RGBA {
	tt.Frame()
	return cloneRGBA(tt.Image())
}

func newMockLiveState(ctx context.Context, cancel context.CancelFunc, d *viewState) *liveState {
	return &liveState{
		client:      api.NewClient("/nonexistent-test-sock"),
		ctx:         ctx,
		cancel:      cancel,
		jobs:        make(chan func(context.Context) func(), 4),
		results:     nil,
		changed:     make(chan struct{}, 1),
		recovery:    make(chan struct{}, 1),
		items:       map[string]api.HistoryItem{},
		details:     map[string]entry{},
		detailReads: map[string]*detailRead{},
		loaded:      true,
		key:         d.liveQueryKey(),
		nextRefresh: time.Now().Add(time.Hour),
	}
}

func runFastMutationSpec(t *testing.T, contract designspec.InteractionSpec, page string, trigger func(*viewState, *liveState)) {
	t.Helper()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDemo(page, theme)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			live := newMockLiveState(ctx, cancel, d)
			d.live = live
			defer live.stopWake()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(d.view, vp.Width, vp.Height, ui.TesterOptions{
				Dark:        theme == "dark",
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			beforeImg := settleIdleFrame(tt)
			beforeNodes := tt.AccessAll()

			trigger(d, live)
			tt.Frame()
			afterImg := cloneRGBA(tt.Image())
			afterNodes := tt.AccessAll()

			evalCtx := designspec.EvalContext{
				Scene:    page,
				Theme:    theme,
				Locale:   d.currentLanguage(),
				Viewport: vp,
				Scale:    1,
			}
			vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
				Contract:    contract,
				Context:     evalCtx,
				BeforeImg:   beforeImg,
				AfterImg:    afterImg,
				BeforeNodes: beforeNodes,
				AfterNodes:  afterNodes,
				AfterTexts:  tt.Texts(),
			})
			// Slow-window phase (>=120ms): busy cues allowed, zero bounds shift or unmount.
			live.busySince = time.Now().Add(-250 * time.Millisecond)
			tt.Frame()
			vs = append(vs, designspec.EvaluateSlowWindowStability(contract, evalCtx, beforeNodes, tt.AccessAll())...)
			// Resolved first frame: clear busy and verify immediate clean state.
			live.busy = false
			live.busySince = time.Time{}
			tt.Frame()
			vs = append(vs, designspec.EvaluateResolvedFrame(contract, evalCtx, tt.Texts(), !live.showBusy(), "busy cleared")...)
			if len(vs) > 0 {
				t.Fatalf("interaction stability violations:\n%s", designspec.FormatViolations(vs))
			}
		})
	}
}

func runHistoryCopyInteractionSpec(t *testing.T, contract designspec.InteractionSpec) {
	t.Helper()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newDemo("history", theme)
			d.notice = "已复制"
			selected := d.current()
			if selected == nil {
				t.Fatal("expected selected demo entry")
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			live := newMockLiveState(ctx, cancel, d)
			live.items[selected.id] = api.HistoryItem{ID: selected.id, Kind: "text"}
			live.details[selected.id] = *selected
			live.actions = []api.Action{{
				Key:         "example.texttools/upper",
				PluginID:    "example.texttools",
				Title:       "转大写",
				Accepts:     []string{"text"},
				Placements:  []string{plugin.ActionPlacementHistoryToolbar},
				PostActions: []string{plugin.ActionPostCopy},
			}}
			d.live = live
			defer live.stopWake()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(d.view, vp.Width, vp.Height, ui.TesterOptions{
				Dark:        theme == "dark",
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			beforeImg := settleIdleFrame(tt)
			beforeNodes := tt.AccessAll()

			// Trigger fast-path copy mutation (< 120ms window).
			d.useEntry()
			live.busySince = time.Now().Add(30 * time.Second)
			tt.Frame()
			afterImg := cloneRGBA(tt.Image())
			afterNodes := tt.AccessAll()

			evalCtx := designspec.EvalContext{
				Scene:    "history",
				Theme:    theme,
				Locale:   d.currentLanguage(),
				Viewport: vp,
				Scale:    1,
			}
			vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
				Contract:    contract,
				Context:     evalCtx,
				BeforeImg:   beforeImg,
				AfterImg:    afterImg,
				BeforeNodes: beforeNodes,
				AfterNodes:  afterNodes,
				AfterTexts:  tt.Texts(),
			})
			// Slow-window phase (>=120ms): busy cues allowed, zero bounds shift or unmount.
			live.busySince = time.Now().Add(-250 * time.Millisecond)
			tt.Frame()
			vs = append(vs, designspec.EvaluateSlowWindowStability(contract, evalCtx, beforeNodes, tt.AccessAll())...)
			// Resolved first frame: clear busy and confirm immediate state.
			live.busy = false
			live.busySince = time.Time{}
			tt.Frame()
			vs = append(vs, designspec.EvaluateResolvedFrame(contract, evalCtx, tt.Texts(), !live.showBusy(), "copy completed")...)
			if len(vs) > 0 {
				t.Fatalf("interaction stability violations:\n%s", designspec.FormatViolations(vs))
			}
		})
	}
}
