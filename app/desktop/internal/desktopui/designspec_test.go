package desktopui

import (
	"context"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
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

	for _, sc := range spec.Scenes {
		for _, theme := range spec.Laws.Matrix.Themes {
			for _, locale := range spec.Laws.Matrix.Locales {
				for _, vp := range spec.Laws.Matrix.Viewports {
					for _, scale := range spec.Laws.Matrix.Scales {
						name := sc.ID + "/" + theme + "/" + locale + "/" + vp.Name
						t.Run(name, func(t *testing.T) {
							d := newDemo(sc.ID, theme)
							d.language = locale
							tt := ui.NewTesterWith(d.view, vp.Width, vp.Height, ui.TesterOptions{
								Dark: theme == "dark",
							})
							if scale != 1 {
								tt.SetScale(scale)
							}
							tt.Frame()

							ctx := designspec.EvalContext{
								Scene:    sc.ID,
								Theme:    theme,
								Locale:   locale,
								Viewport: vp,
								Scale:    scale,
							}
							nodes := tt.AccessAll()
							vs := designspec.EvaluateGeometry(spec, ctx, nodes, d.tr)
							vs = append(vs, designspec.EvaluateTextBleed(spec, ctx, tt.Image(), nodes)...)
							if shotDir != "" {
								saveDesignSpecShot(t, shotDir, sc.ID+"-"+theme+"-"+locale+"-"+vp.Name+".png", tt.Image())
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
			default:
				t.Fatalf("unhandled interaction action %q in %s", contract.Action, contract.ID)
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
			live := &liveState{
				client:      api.NewClient("/nonexistent-test-sock"),
				ctx:         ctx,
				cancel:      cancel,
				jobs:        make(chan func(context.Context) func(), 4),
				results:     make(chan func(), 4),
				changed:     make(chan struct{}, 1),
				recovery:    make(chan struct{}, 1),
				items:       map[string]api.HistoryItem{selected.id: {ID: selected.id, Kind: "text"}},
				details:     map[string]entry{selected.id: *selected},
				detailReads: map[string]*detailRead{},
				loaded:      true,
				key:         d.liveQueryKey(),
				nextRefresh: time.Now().Add(time.Hour),
				actions: []api.Action{{
					Key:         "example.texttools/upper",
					PluginID:    "example.texttools",
					Title:       "转大写",
					Accepts:     []string{"text"},
					Placements:  []string{plugin.ActionPlacementHistoryToolbar},
					PostActions: []string{plugin.ActionPostCopy},
				}},
			}
			d.live = live
			defer live.stopWake()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(d.view, vp.Width, vp.Height, ui.TesterOptions{
				Dark:        theme == "dark",
				Preferences: ui.Preferences{ReduceMotion: true},
			})
			tt.Frame()
			beforeImg := cloneRGBA(tt.Image())
			for range 20 {
				time.Sleep(10 * time.Millisecond)
				tt.Frame()
				nextImg := cloneRGBA(tt.Image())
				if imagesEqual(beforeImg, nextImg) {
					break
				}
				beforeImg = nextImg
			}
			beforeNodes := tt.AccessAll()

			// Trigger fast-path copy mutation (< 120ms window).
			d.useEntry()
			live.busySince = time.Now().Add(30 * time.Second)
			tt.Frame()
			afterImg := cloneRGBA(tt.Image())
			afterNodes := tt.AccessAll()

			vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
				Contract: contract,
				Context: designspec.EvalContext{
					Scene:    "history",
					Theme:    theme,
					Locale:   d.currentLanguage(),
					Viewport: vp,
					Scale:    1,
				},
				BeforeImg:   beforeImg,
				AfterImg:    afterImg,
				BeforeNodes: beforeNodes,
				AfterNodes:  afterNodes,
				AfterTexts:  tt.Texts(),
			})
			if len(vs) > 0 {
				t.Fatalf("interaction stability violations:\n%s", designspec.FormatViolations(vs))
			}
		})
	}
}
