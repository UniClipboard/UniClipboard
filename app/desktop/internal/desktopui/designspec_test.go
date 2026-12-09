package desktopui

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	"github.com/uniclipboard/unic/engine"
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
			var sharedDesktop *viewState
			if sc.ID != "quick-panel" && sc.ID != "quick-panel:multi-satellite" {
				sharedDesktop = newDesignSpecDesktopFixture(t, sc.ID, theme)
			}
			for _, locale := range matrix.Locales {
				for _, vp := range viewports {
					for _, scale := range matrix.Scales {
						scaleTag := fmt.Sprintf("%.0fx", scale)
						name := sc.ID + "/" + theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
						t.Run(name, func(t *testing.T) {
							tt, translate := renderDesignSpecScene(t, sharedDesktop, sc.ID, theme, locale, vp, scale)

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
							vs = append(vs, designspec.EvaluateVerticalTextBleed(spec, ctx, img, nodes)...)
							vs = append(vs, designspec.EvaluateControlTextFit(designspec.ControlTextFitInput{
								Spec:        spec,
								Context:     ctx,
								Nodes:       nodes,
								Translate:   translate,
								Texts:       tt.Texts(),
								FindText:    tt.Find,
								MeasureText: measureSingleLineTextWidth,
							})...)
							vs = append(vs, designspec.EvaluateContrast(spec, ctx, img, nodes)...)
							vs = append(vs, designspec.EvaluateIconSize(spec, ctx, img, nodes)...)
							vs = append(vs, designspec.EvaluateColorConstraints(spec, ctx, img, nodes, translate)...)
							if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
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

func newDesignSpecDesktopFixture(t *testing.T, sceneID, theme string) *viewState {
	t.Helper()
	page, subTab, hasSub := strings.Cut(sceneID, ":")
	d := newFixtureDesktop(t, page, theme)
	if hasSub {
		switch {
		case page == "settings":
			d.settings.Value = subTab
		case page == "history" && subTab == "tag-editor":
			d.openTagEditor()
		case page == "history" && subTab == "send-picker":
			d.dockPickerOpen = true
		case page == "history" && subTab == "transfer-done":
			attachFixtureTransferDone(t, d)
		}
	}
	return d
}

func renderDesignSpecScene(t *testing.T, sharedDesktop *viewState, sceneID, theme, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
	opts := ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	}
	if sceneID == "quick-panel" {
		p := newFixtureQuick(t, theme, "history")
		setFixtureLanguage(p.live.d, locale)
		tt := ui.NewTesterWith(p.panel, vp.Width, vp.Height, opts)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, p.tr
	}
	if sceneID == "quick-panel:multi-satellite" {
		p := newFixtureQuick(t, theme, "history")
		setFixtureLanguage(p.live.d, locale)
		p.commandLabelOverride = "Ctrl+"
		if len(p.entries) >= 2 {
			p.toggleMultiSelect(p.entries[0])
			p.toggleMultiSelect(p.entries[1])
		}
		tt := ui.NewTesterWith(p.satellite, vp.Width, vp.Height, opts)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, func(key string) string {
			if key == "合并粘贴 (%d)" {
				return fmt.Sprintf(p.tr(key), len(p.multiIDs))
			}
			return p.tr(key)
		}
	}

	d := sharedDesktop
	if d == nil {
		d = newDesignSpecDesktopFixture(t, sceneID, theme)
	}
	d.compact = false
	d.sidebarHidden = false
	setFixtureLanguage(d, locale)
	tt := ui.NewTesterWith(d.view, vp.Width, vp.Height, opts)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	return tt, d.tr
}

func attachFixtureTransferDone(t *testing.T, d *viewState) {
	t.Helper()
	if d.live != nil {
		d.live.cancel()
		d.live.stopWake()
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	live := newMockLiveState(ctx, cancel, d)
	t.Cleanup(live.stopWake)
	nowMs := time.Now().UnixMilli()
	live.applyOperations([]engine.Operation{{
		ID:          "op-designspec-transfer-done",
		Kind:        engine.OperationReceive,
		Phase:       engine.PhaseCompleted,
		CreatedAtMs: nowMs,
		UpdatedAtMs: nowMs,
		Receive: &engine.ReceiveOperation{
			BackendID:   engine.BackendTailcat,
			PeerID:      "dev-mac",
			State:       engine.ReceiveCommitted,
			ContentKind: "file",
			FileCount:   1,
			Progress:    engine.ReceiveProgress{BytesReceived: 100 << 20, TotalBytes: 100 << 20, PartCount: 1},
		},
	}})
	d.live = live
}

type textMeasureKey struct {
	text   string
	size   float32
	weight int
}

var (
	textMeasureMu    sync.Mutex
	textMeasureCache = map[textMeasureKey]float32{}
)

func measureSingleLineTextWidth(text string, fontSize float32, weight int) float32 {
	key := textMeasureKey{text: text, size: fontSize, weight: weight}
	textMeasureMu.Lock()
	if w, ok := textMeasureCache[key]; ok {
		textMeasureMu.Unlock()
		return w
	}
	textMeasureMu.Unlock()

	var measured float32
	tt := ui.NewTesterWith(func(c *ui.Context) {
		(desktopkit.Kit{}).Apply(c)
		w, _ := c.MeasureText(10000, ui.Span{Text: text, Size: fontSize, Weight: weight})
		measured = w
	}, 100, 40, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	tt.Frame()

	textMeasureMu.Lock()
	textMeasureCache[key] = measured
	textMeasureMu.Unlock()
	return measured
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
			d := newFixtureDesktop(t, page, theme)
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
			d := newFixtureDesktop(t, "history", theme)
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
