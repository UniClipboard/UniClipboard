package desktopui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/browse"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopdemo/fixtures"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel"
	panelmodel "github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/panel"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopui/designspec"
	auditui "github.com/uniclipboard/unic/app/desktop/internal/desktopui/internal/audit"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/desktopkeys"
	api "github.com/uniclipboard/unic/internal/localapi"
	"github.com/uniclipboard/unic/internal/observability"
	"github.com/uniclipboard/unic/internal/plugins/builtinpreview"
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
			if sc.ID != "quick-panel" && !strings.HasPrefix(sc.ID, "quick-panel:") {
				sharedDesktop = newDesignSpecDesktopFixture(t, sc.ID, theme)
			}
			for _, locale := range matrix.Locales {
				for _, vp := range viewports {
					for _, scale := range matrix.Scales {
						scaleTag := fmt.Sprintf("%.0fx", scale)
						name := sc.ID + "/" + theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
						t.Run(name, func(t *testing.T) {
							tt, translate := renderDesignSpecSceneWithDesktop(t, sharedDesktop, sc.ID, theme, locale, vp, scale)

							ctx := designspec.EvalContext{
								Scene:    sc.ID,
								Theme:    theme,
								Locale:   locale,
								Viewport: vp,
								Scale:    scale,
							}
							nodes := tt.AccessAll()
							geometryNodes := designSpecLayoutBounds(t, tt, nodes)
							img := tt.Image()
							if sc.ID == "quick-panel:link-satellite" {
								ctx.Viewport.Height = img.Bounds().Dy() / int(scale)
							}
							vs := designspec.EvaluateGeometry(spec, ctx, geometryNodes, translate)
							vs = append(vs, designspec.EvaluateTextBleed(spec, ctx, img, geometryNodes)...)
							vs = append(vs, designspec.EvaluateVerticalTextBleed(spec, ctx, img, geometryNodes)...)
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
							if sc.ID == "quick-panel:link-satellite" {
								vs = append(vs, designspec.EvaluateLinkSatellite(ctx, img, tt.Find, translate, satelliteLinkURL)...)
							}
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

// Geometry and edge sampling use each control's full box. The visible part
// from AccessAll gives the bounds for on-screen interaction checks.
func designSpecLayoutBounds(t *testing.T, tt *ui.Tester, visible []ui.AccessInfo) []ui.AccessInfo {
	t.Helper()
	tree := tt.Access()
	if len(tree.Nodes) != len(visible) {
		t.Fatalf("accessibility snapshots disagree on node count: %d != %d", len(tree.Nodes), len(visible))
	}
	nodes := append([]ui.AccessInfo(nil), visible...)
	for i, node := range tree.Nodes {
		if node.Role != nodes[i].Role || node.Label != nodes[i].Name {
			t.Fatalf("accessibility snapshots disagree at node %d: %q != %q", i, node.Label, nodes[i].Name)
		}
		b := node.Bounds
		nodes[i].Bounds = ui.Rect{X: float32(b.X), Y: float32(b.Y), W: float32(b.W), H: float32(b.H)}
	}
	return nodes
}

func newDesignSpecDesktopFixture(t *testing.T, sceneID, theme string) *viewState {
	t.Helper()
	page, subTab, hasSub := strings.Cut(sceneID, ":")
	d := newFixtureDesktop(t, page, theme)
	if hasSub {
		switch {
		case sceneID == "devices:local":
			d.peers.Select("local")
		case sceneID == "plugins:preview":
			d.plugins.Open(builtinpreview.ID)
		case sceneID == "plugins:market":
			d.plugins.Open("")
			d.live.Market.Loaded = true
			d.live.Market.Catalog.Plugins = []api.MarketplaceEntry{{ID: "fixture.share", Name: "Share", Category: "share", Official: true, Version: "1.0", Summary: "Share a link"}}
		case page == "settings":
			d.settings.Select(subTab)
			if subTab == "shortcuts" {
				if fixtureSession(d.live).Settings.Current().Config.Desktop.Shortcuts == nil {
					d.live.Settings.View().Config.Desktop.Shortcuts = map[string][]string{}
				}
				d.live.Settings.View().Config.Desktop.Shortcuts[desktopkeys.ShowFavorites] = []string{"ctrl+backquote"}
			}
			if subTab == "diagnostics" {
				seedFixtureDiagnostics(d)
			}
		case page == "history" && subTab == "tag-editor":
			d.openTagEditor()
		case page == "history" && subTab == "send-picker":
			d.dockPickerOpen = true
		case page == "history" && subTab == "multi-select":
			d.live.read.Layout = "list"
			if len(d.live.read.Rows) >= 3 {
				ids := []string{d.live.read.Rows[0].ID, d.live.read.Rows[1].ID, d.live.read.Rows[2].ID}
				d.list.Select(ids...)
				d.live.read.Selected = ids[0]
				d.detailOpen, d.inspector = true, true
			}
		case page == "audit" && subTab == "perf":
			base := time.Date(2026, 12, 8, 17, 0, 0, 0, time.Local)
			perf, bg := fixtures.AuditPerfSeededData(base)
			d.live.Events.Close()
			d.audit.SelectPerformance("24h")
			d.audit.Observe(desktopmodel.AuditPage{Performance: desktopmodel.AuditPerformance{
				Loaded: true, Data: perf, BackgroundLoaded: true, Background: bg,
			}})

		}
	}
	return d
}

func renderDesignSpecScene(t *testing.T, sceneID, theme, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
	return renderDesignSpecSceneWithDesktop(t, nil, sceneID, theme, locale, vp, scale)
}

const satelliteLinkURL = "https://example.com/projects/clipboard/desktop/pull/3285"

func renderDesignSpecSceneWithDesktop(t *testing.T, sharedDesktop *viewState, sceneID, theme, locale string, vp designspec.Viewport, scale float32) (*ui.Tester, designspec.TranslateFunc) {
	opts := ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	}
	if sceneID == "quick-panel" {
		p := newFixtureQuick(t, theme, "history")
		setFixtureLanguage(p.live.binding, locale)
		p.live.binding.Events.Close()
		tt := ui.NewTesterWith(p.panel, float32(vp.Width), float32(vp.Height), opts)
		t.Cleanup(tt.Close)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, p.tr
	}
	if sceneID == "quick-panel:link-satellite" {
		const url = satelliteLinkURL
		cover := syntheticBitmap(t, 640, 360, color.RGBA{R: 70, G: 90, B: 125, A: 255})
		v := browse.Entry{ID: "link", Kind: desktopkit.KindText, Text: url, Tags: []string{plugin.TagLink, plugin.TagText}, LinkPreview: &browse.Link{
			SiteName: "Example", Title: "Verify independent desktop package delivery across supported Linux distributions and release channels",
			Description: "The original build stopped before preparing the desktop package. Verify the selected release and submit the package for each supported platform after the checks complete.",
			Thumbnail:   &browse.Image{Bitmap: cover, Width: 640, Height: 360},
		}}
		p, _, _ := newSmartPreviewQuickPanel(t, v, qpEntry{id: v.ID, kind: panelmodel.Text, text: url, sourceAppName: "Google Chrome", age: "19:34", source: "本机", tags: v.Tags})
		p.theme = theme
		setFixtureLanguage(p.live.binding, locale)
		width, height := measureDesignSpecSatellite(p, opts, scale)
		if width != vp.Width || height > vp.Height {
			t.Fatalf("satellite size %dx%d outside viewport %+v", width, height, vp)
		}
		tt := ui.NewTesterWith(p.satellite, float32(width), float32(height), opts)
		t.Cleanup(tt.Close)
		tt.SetScale(scale)
		tt.Frame()

		return tt, p.tr
	}
	if sceneID == "quick-panel:multi-satellite" {
		p := newFixtureQuick(t, theme, "history")
		setFixtureLanguage(p.live.binding, locale)
		p.commandLabelOverride = "Ctrl+"
		if len(p.entries) >= 2 {
			p.toggleMultiSelect(p.entries[0])
			p.toggleMultiSelect(p.entries[1])
		}
		tt := ui.NewTesterWith(p.satellite, float32(vp.Width), float32(vp.Height), opts)
		t.Cleanup(tt.Close)
		if scale != 1 {
			tt.SetScale(scale)
		}
		tt.Frame()
		return tt, func(key string) string {
			if key == "合并粘贴 (%d)" {
				return fmt.Sprintf(p.tr(key), len(p.queue.IDs()))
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
	setFixtureLanguage(d.live, locale)
	if sceneID == "audit:timeline" {
		k := desktopkit.Kit{Dark: opts.Dark}
		pal := auditui.NewPalette(k)
		label := d.tr("① Receive · 远端接收")
		const bytesReceived = 5_452_595
		chunks, ms := 6, int64(3990)
		det := &engineapi.AuditTraceDetail{
			Trace: engineapi.AuditTraceSummary{TraceID: "fixture", Origin: "remote", ContentType: "files", SizeBytes: bytesReceived},
			Steps: []engineapi.AuditStep{{Stage: "capture", Type: "receive.admitted", Status: "ok", DurationMs: 81,
				Meta: &engineapi.AuditStepMeta{ReceiveTransfer: &engineapi.AuditReceiveTransfer{
					Route: string(engineapi.RouteRelay), DeliveryMode: string(engineapi.DeliveryLive),
					Relay: &engineapi.AuditReceivePath{Chunks: &chunks, Bytes: bytesReceived, DurationMs: &ms},
				}},
			}},
		}
		tt := ui.NewTesterWith(func() {
			ui.Column().Style(s.Padding(16), s.Background(k.WorkspaceSurface())).Children(func() {
				d.audit.TimelineStage(k, pal, "capture", label, "ok", det, true, false)
			})
		}, float32(vp.Width), float32(vp.Height), opts)
		t.Cleanup(tt.Close)
		tt.SetScale(scale)
		tt.Frame()
		stage, ok := tt.AccessByRole(ui.RoleRegion, label)
		if !ok {
			t.Fatal("missing receive stage header")
		}
		x, y := int(stage.Bounds.Center().X*scale), int((stage.Bounds.Y+5)*scale)
		before := tt.Image().RGBAAt(x, y)
		tt.MoveTo(ui.Point{X: stage.Bounds.Center().X, Y: stage.Bounds.Y + 16})
		if tt.Image().RGBAAt(x, y) == before {
			t.Fatal("stage header hover did not paint")
		}
		return tt, d.tr
	}
	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), opts)
	t.Cleanup(tt.Close)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()
	if sceneID == "audit" {
		// The hover and geometry baselines include the selected trace's details.
		waitFixtureView(t, tt, func() bool {
			a := fixtureAudit(d.live).Page
			return a.Loaded && !a.Loading && !a.DetailLoading && a.SelectedID != "" &&
				a.Detail != nil && a.Detail.Trace.TraceID == a.SelectedID
		})
		// The toolbar progress line can still be fading out after the requests finish.
		tt.Advance(200 * time.Millisecond)
	}
	return tt, d.tr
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
	tt := ui.NewTesterWith(func() {
		k := desktopkit.Kit{}
		k.Apply()
		attrs := s.Of(s.Font(boardui.FontFamily), s.FontSize(fontSize), s.FontWeight(s.Weight(weight)))
		measured = ui.ShapeText(text, attrs, 10000).Width
	}, 100, 40, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	defer tt.Close()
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
				runFastMutationSpec(t, contract, "devices", func(d *viewState, live *viewBinding) {
					live.busy = true
					live.busySince = time.Now().Add(30 * time.Second)
					_ = d
				})
			case "settings_sound_toggle":
				runFastMutationSpec(t, contract, "settings", func(d *viewState, live *viewBinding) {
					live.busy = true
					live.busySince = time.Now().Add(30 * time.Second)
					_ = d
				})
			case "settings_diagnostics_override":
				runDiagnosticsOverrideInteractionSpec(t, contract)
			default:
				t.Fatalf("unhandled interaction action %q in %s", contract.Action, contract.ID)
			}
		})
	}

	for _, hoverContract := range spec.HoverInteractions {
		t.Run(hoverContract.ID, func(t *testing.T) {
			switch hoverContract.Action {
			case "audit_perf_timeline_hover":
				runAuditPerfTimelineHoverSpec(t, spec, hoverContract)
			default:
				t.Fatalf("unhandled hover interaction action %q in %s", hoverContract.Action, hoverContract.ID)
			}
		})
	}

	for _, mediaContract := range spec.SelectionMediaInteractions {
		t.Run(mediaContract.ID, func(t *testing.T) {
			switch mediaContract.Action {
			case "quick_panel_image_grid_switch":
				runQuickPanelSelectionMediaSpec(t, spec, mediaContract, true)
			case "quick_panel_list_thumb_switch":
				runQuickPanelSelectionMediaSpec(t, spec, mediaContract, false)
			default:
				t.Fatalf("unhandled selection media interaction action %q in %s", mediaContract.Action, mediaContract.ID)
			}
		})
	}
}

func runAuditPerfTimelineHoverSpec(t *testing.T, spec *designspec.CompiledSpec, contract designspec.HoverInteractionSpec) {
	t.Helper()
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}
	expectedOverlayRole, _ := designspec.ParseRole(contract.OverlayRole)

	for _, theme := range matrix.Themes {
		for _, locale := range matrix.Locales {
			for _, vp := range matrix.Viewports {
				for _, scale := range matrix.Scales {
					scaleTag := fmt.Sprintf("%.0fx", scale)
					name := theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
					t.Run(name, func(t *testing.T) {
						tt, translate := renderDesignSpecScene(t, contract.Scene, theme, locale, vp, scale)
						// Ensure neutral pointer position for the idle baseline.
						tt.MoveTo(ui.Point{X: 1, Y: 1})
						idleImg := settleIdleFrame(tt)
						idleNodes := tt.AccessAll()

						// Locate a visible completed (blue) session block on the background timeline.
						targetLabel := "23:45 · " + translate("最近完整时段")
						target, ok := tt.AccessByRole(ui.RoleButton, targetLabel)
						if !ok || target.Offscreen || target.Bounds.W <= 1 || target.Bounds.H <= 1 {
							t.Fatalf("timeline session target %q not found or offscreen", targetLabel)
						}

						// Hover the timeline segment.
						tt.MoveTo(ui.Point{X: target.Bounds.X + target.Bounds.W/2, Y: target.Bounds.Y + target.Bounds.H/2})
						tt.Frame()
						hoverImg := cloneRGBA(tt.Image())
						hoverNodes := tt.AccessAll()

						// Unhover back to neutral position.
						tt.MoveTo(ui.Point{X: 1, Y: 1})
						tt.Frame()
						restoredImg := cloneRGBA(tt.Image())
						restoredNodes := tt.AccessAll()

						evalCtx := designspec.EvalContext{
							Scene:    contract.Scene,
							Theme:    theme,
							Locale:   locale,
							Viewport: vp,
							Scale:    scale,
						}
						vs := designspec.EvaluateHoverStability(designspec.HoverStabilityInput{
							SpecID:                contract.ID,
							HoverLaws:             spec.Laws.Hover,
							Context:               evalCtx,
							Target:                target,
							IdleImg:               idleImg,
							HoverImg:              hoverImg,
							RestoredImg:           restoredImg,
							IdleNodes:             idleNodes,
							HoverNodes:            hoverNodes,
							RestoredNodes:         restoredNodes,
							CheckPixelIsolation:   contract.ZeroPixelDiffOutside,
							RequireHoverOverlay:   contract.RequireHoverOverlay,
							ExpectedOverlayRole:   expectedOverlayRole,
							RequireUnhoverRestore: contract.RequireUnhoverRestore,
						})
						if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
							outImg := hoverImg
							if len(vs) > 0 {
								outImg = designspec.AnnotateImage(hoverImg, vs, scale)
							}
							saveDesignSpecShot(t, shotDir, "hover-"+strings.ToLower(contract.ID)+"-"+theme+"-"+locale+"-"+vp.Name+"-"+scaleTag+".png", outImg)
						}
						if len(vs) > 0 {
							t.Fatalf("hover stability violations:\n%s", designspec.FormatViolations(vs))
						}
					})
				}
			}
		}
	}
}

func TestDesignSpecHoverSweep(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	if !spec.Laws.Hover.Enabled {
		t.Fatal("hover stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	fullMatrix := os.Getenv("UNIC_DESIGNSPEC_FULL") == "1"
	themes := []string{"light"}
	if fullMatrix {
		themes = []string{"light", "dark"}
	}

	type shapeKey struct {
		role ui.AccessRole
		x    int
		w    int
		h    int
	}

	for _, sc := range spec.Scenes {
		vp := spec.Laws.Matrix.Viewports[0]
		if sc.CustomViewport != nil {
			vp = *sc.CustomViewport
		}
		for _, theme := range themes {
			t.Run(sc.ID+"/"+theme, func(t *testing.T) {
				var history *viewState
				switch sc.ID {
				case "history", "history:tag-editor", "history:send-picker", "history:multi-select":
					history = newDesignSpecDesktopFixture(t, sc.ID, theme)
				}
				tt, _ := renderDesignSpecSceneWithDesktop(t, history, sc.ID, theme, "zh-CN", vp, 1)
				if history != nil {
					waitFixtureHistoryPreviews(t, tt, history)
				}
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				idleImg := settleIdleFrame(tt)
				idleNodes := tt.AccessAll()

				evalCtx := designspec.EvalContext{
					Scene:    sc.ID,
					Theme:    theme,
					Locale:   "zh-CN",
					Viewport: vp,
					Scale:    1,
				}
				var allVs []designspec.Violation
				var firstFailImg *image.RGBA
				var lastTarget ui.AccessInfo
				hoveredAny := false
				seenShapes := make(map[shapeKey]int)

				for _, node := range idleNodes {
					if node.Offscreen || node.Disabled || !designspec.IsLeafInteractive(node.Role) {
						continue
					}
					if node.Bounds.W <= 2 || node.Bounds.H <= 2 {
						continue
					}
					cx := node.Bounds.X + node.Bounds.W/2
					cy := node.Bounds.Y + node.Bounds.H/2
					if cx <= 1 || cy <= 1 || cx >= float32(vp.Width)-1 || cy >= float32(vp.Height)-1 {
						continue
					}
					if !fullMatrix {
						// In default fast mode, sweep up to 2 representatives per
						// identical stacked column shape (e.g., 15 repeated list rows
						// or sidebar items) while sweeping every unique control.
						sk := shapeKey{
							role: node.Role,
							x:    int(node.Bounds.X),
							w:    int(node.Bounds.W),
							h:    int(node.Bounds.H),
						}
						seenShapes[sk]++
						if seenShapes[sk] > 2 {
							continue
						}
					}

					tt.MoveTo(ui.Point{X: cx, Y: cy})
					hoverNodes := tt.AccessAll()
					lastTarget = node
					hoveredAny = true

					vs := designspec.EvaluateHoverStability(designspec.HoverStabilityInput{
						SpecID:                "SPEC-HOVER-LAYOUT-SHIFT",
						HoverLaws:             spec.Laws.Hover,
						Context:               evalCtx,
						Target:                node,
						IdleNodes:             idleNodes,
						HoverNodes:            hoverNodes,
						CheckPixelIsolation:   false,
						RequireUnhoverRestore: false,
					})
					if len(vs) > 0 {
						if firstFailImg == nil {
							firstFailImg = cloneRGBA(tt.Image())
						}
						allVs = append(allVs, vs...)
						break
					}
				}
				if len(allVs) == 0 && hoveredAny && spec.Laws.Hover.RequireUnhoverRestore {
					tt.MoveTo(ui.Point{X: 1, Y: 1})
					restoredNodes := tt.AccessAll()
					restoredImg := tt.Image()
					vs := designspec.EvaluateHoverStability(designspec.HoverStabilityInput{
						SpecID:                "SPEC-HOVER-LAYOUT-SHIFT",
						HoverLaws:             spec.Laws.Hover,
						Context:               evalCtx,
						Target:                lastTarget,
						IdleImg:               idleImg,
						RestoredImg:           restoredImg,
						IdleNodes:             idleNodes,
						HoverNodes:            idleNodes,
						RestoredNodes:         restoredNodes,
						CheckPixelIsolation:   false,
						RequireUnhoverRestore: true,
					})
					if len(vs) > 0 {
						firstFailImg = cloneRGBA(restoredImg)
						allVs = append(allVs, vs...)
					}
				}
				if shouldSaveDesignSpecShot(shotDir, len(allVs) > 0) && firstFailImg != nil {
					safeID := strings.ReplaceAll(sc.ID, ":", "_")
					saveDesignSpecShot(t, shotDir, "hover-sweep-"+safeID+"-"+theme+".png", designspec.AnnotateImage(firstFailImg, allVs, 1))
				}
				if len(allVs) > 0 {
					t.Fatalf("global hover sweep violations:\n%s", designspec.FormatViolations(allVs))
				}
			})
		}
	}
}

func settleIdleFrame(tt *ui.Tester) *image.RGBA {
	tt.Frame()
	prev := cloneRGBA(tt.Image())
	// Allow one-shot async fixture thumbnails/images to settle before taking the
	// pixel-exact idle baseline.
	for range 4 {
		tt.Frame()
		cur := cloneRGBA(tt.Image())
		if bytes.Equal(prev.Pix, cur.Pix) {
			return cur
		}
		prev = cur
	}
	return prev
}

func designFixtureBinding(ctx context.Context, d *viewState, client *api.Client, results chan func()) *viewBinding {
	return fixtureBinding(&fixtureOptions{
		client: client,
		ctx:    ctx,

		jobs:    make(chan func(context.Context) func(), 4),
		results: results,

		items: map[string]api.HistoryItem{},

		loaded: true,
		key:    d.live.read.QueryKey(),
	})
}

func runFastMutationSpec(t *testing.T, contract designspec.InteractionSpec, page string, trigger func(*viewState, *viewBinding)) {
	t.Helper()
	for _, theme := range []string{"light", "dark"} {
		t.Run(theme, func(t *testing.T) {
			d := newFixtureDesktop(t, page, theme)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			live := designFixtureBinding(ctx, d, api.NewClient("/nonexistent-test-sock"), nil)
			section := d.settings.Section()
			d.attachFixture(live)
			d.bindSettingsSessions()
			d.settings.Select(section)
			defer live.owner.Close()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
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
				Locale:   d.live.read.CurrentLanguage(),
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
			d.live.notice = "已复制"
			selected := d.live.read.Current()
			if selected == nil {
				t.Fatal("expected selected demo entry")
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			live := designFixtureBinding(ctx, d, api.NewClient("/nonexistent-test-sock"), nil)
			live.read.Items[selected.ID] = api.HistoryItem{ID: selected.ID, Kind: "text"}
			seedFixtureDetail(live, *selected)
			live.actions = []api.Action{{
				Key:         "example.texttools/upper",
				PluginID:    "example.texttools",
				Title:       "转大写",
				Accepts:     []string{"text"},
				Placements:  []string{plugin.ActionPlacementHistoryToolbar},
				PostActions: []string{plugin.ActionPostCopy},
			}}
			section := d.settings.Section()
			d.attachFixture(live)
			d.bindSettingsSessions()
			d.settings.Select(section)
			defer live.owner.Close()

			vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
			tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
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
				Locale:   d.live.read.CurrentLanguage(),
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

func seedFixtureDiagnostics(d *viewState) {
	if d.live != nil {
		d.live.Settings.View().Config.Telemetry.Enabled = true
		d.live.Settings.View().Config.Telemetry.Logs.Enabled = true
		d.live.Settings.View().Config.Telemetry.Metrics.Enabled = true
		d.live.Settings.View().Config.Telemetry.Traces.Enabled = true
		d.live.Settings.View().Config.Telemetry.Analytics.Enabled = true
		d.live.Settings.View().Config.Logging.Level = "info"
		d.live.Settings.View().Config.Telemetry.Logs.Level = "warn"
	}
	d.live.Diagnostics.Loaded = true
	d.live.Diagnostics.NextRead = time.Now().Add(time.Hour)
	d.live.Diagnostics.Failed = false
	d.live.Diagnostics.Levels = observability.LogLevelState{
		Local:  observability.LevelState{Effective: "info"},
		Remote: observability.LevelState{Effective: "warn"},
	}
	d.live.Diagnostics.Telemetry = observability.TelemetryState{
		Effective: true,
		Logs:      observability.SignalState{State: "degraded", Dropped: 0},
		Metrics:   observability.SignalState{State: "degraded", Dropped: 0},
		Traces:    observability.SignalState{State: "degraded", Dropped: 0},
		Analytics: observability.AnalyticsState{SignalState: observability.SignalState{State: "degraded", Dropped: 0}},
	}
	d.live.Diagnostics.Export = func(context.Context) (string, error) { return "/tmp/unic-diag.zip", nil }
	d.live.Diagnostics.OpenLogs = func(context.Context) error { return nil }
}

func runDiagnosticsOverrideInteractionSpec(t *testing.T, contract designspec.InteractionSpec) {
	t.Helper()
	scales := []float32{1}
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" {
		scales = []float32{1, 2}
	}
	for _, theme := range []string{"light", "dark"} {
		for _, scale := range scales {
			name := fmt.Sprintf("%s/%.0fx", theme, scale)
			t.Run(name, func(t *testing.T) {
				dir, err := os.MkdirTemp("/tmp", "unic-diag-spec-")
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.RemoveAll(dir) })
				sock := filepath.Join(dir, "s.sock")
				ln, err := net.Listen("unix", sock)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = ln.Close() })

				expMs := time.Now().Add(15 * time.Minute).UnixMilli()
				updatedLevels := observability.LogLevelState{
					Local:  observability.LevelState{Effective: "debug", Expires: &expMs},
					Remote: observability.LevelState{Effective: "warn"},
				}
				mux := http.NewServeMux()
				mux.HandleFunc("PUT /v1/diagnostics/log-level", func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(updatedLevels)
				})
				mux.HandleFunc("GET /v1/diagnostics/log-level", func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(updatedLevels)
				})
				mux.HandleFunc("GET /v1/diagnostics/telemetry", func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewEncoder(w).Encode(observability.TelemetryState{
						Effective: true,
						Logs:      observability.SignalState{State: "degraded", Dropped: 0},
						Metrics:   observability.SignalState{State: "degraded", Dropped: 0},
						Traces:    observability.SignalState{State: "degraded", Dropped: 0},
						Analytics: observability.AnalyticsState{SignalState: observability.SignalState{State: "degraded", Dropped: 0}},
					})
				})
				srv := &http.Server{Handler: mux}
				go func() { _ = srv.Serve(ln) }()
				t.Cleanup(func() { _ = srv.Close() })

				d := newFixtureDesktop(t, "settings", theme)
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				live := designFixtureBinding(ctx, d, api.NewClient(sock), make(chan func(), 1))
				fixtureSession(live).Settings.Observe(*fixtureSession(d.live).Settings.Current())
				d.attachFixture(live)
				d.bindSettingsSessions()
				d.settings.Select("diagnostics")
				defer live.owner.Close()
				seedFixtureDiagnostics(d)

				vp := designspec.Viewport{Name: "default", Width: 1120, Height: 688}
				var view *ui.Context
				tt := ui.NewTesterWith(func() {
					view = ui.Current()
					d.view()
				}, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
					Dark:        theme == "dark",
					Preferences: ui.Preferences{ReduceMotion: true},
				})
				t.Cleanup(tt.Close)
				if scale != 1 {
					tt.SetScale(scale)
				}
				tt.MoveTo(ui.Point{X: 1, Y: 1})
				beforeImg := settleIdleFrame(tt)
				beforeNodes := tt.AccessAll()

				// Locate the local log-level row's "临时调试 15m" button (topmost match).
				var targetBtn ui.AccessInfo
				found := false
				for _, n := range beforeNodes {
					if n.Role == ui.RoleButton && n.Name == d.tr("临时调试 15m") && !n.Offscreen {
						if !found || n.Bounds.Y < targetBtn.Bounds.Y {
							targetBtn = n
							found = true
						}
					}
				}
				if !found {
					t.Fatalf("could not find visible %q button in settings:diagnostics", d.tr("临时调试 15m"))
				}
				// The local log-level row spans horizontally across the right-hand settings content pane.
				rowRect := ui.Rect{
					X: 270,
					Y: targetBtn.Bounds.Y - 26,
					W: float32(vp.Width) - 270,
					H: targetBtn.Bounds.H + 52,
				}
				// Active debug overrides also intentionally light up status dots on the
				// "设置" rail button and "诊断与隐私" nav item; allow only those exact controls
				// on the resolved frame while enforcing strict 0-pixel-diff everywhere else.
				resolvedAllowed := []ui.Rect{rowRect}
				for _, n := range beforeNodes {
					if (n.Role == ui.RoleButton && n.Name == d.tr("设置")) ||
						(n.Role == ui.RoleListItem && n.Name == d.tr("诊断与隐私")) {
						resolvedAllowed = append(resolvedAllowed, n.Bounds)
					}
				}

				evalCtx := designspec.EvalContext{
					Scene:    contract.Scene,
					Theme:    theme,
					Locale:   d.live.read.CurrentLanguage(),
					Viewport: vp,
					Scale:    scale,
				}

				// Trigger the localized log-level override mutation.
				d.settings.SetDiagnosticsOverrideAt(view.Now(), "local", false)
				d.publishView()

				// 1. Fast-window (<120ms): zero flicker, zero unrelated Disabled flips, zero spinner.
				tt.Frame()
				fastImg := cloneRGBA(tt.Image())
				fastNodes := tt.AccessAll()
				vs := designspec.EvaluateFastWindowStability(designspec.FastWindowInput{
					Contract:     contract,
					Context:      evalCtx,
					BeforeImg:    beforeImg,
					AfterImg:     fastImg,
					BeforeNodes:  beforeNodes,
					AfterNodes:   fastNodes,
					AfterTexts:   tt.Texts(),
					AllowedRects: []ui.Rect{targetBtn.Bounds},
					TargetRole:   targetBtn.Role,
					TargetName:   targetBtn.Name,
					TargetBounds: targetBtn.Bounds,
				})

				// 2. Slow-window (>=120ms): only the clicked button may show busy/spinner;
				// unrelated switches, refresh button, other log row, and file buttons must stay untouched.
				tt.Advance(250 * time.Millisecond)
				tt.Frame()
				slowImg := cloneRGBA(tt.Image())
				slowNodes := tt.AccessAll()
				// Allow only targetBtn's own elevation shadow halo (4 DIP) in slow-window;
				// the adjacent Select dropdown sits 8 DIP to the left and stays strictly outside.
				targetAllowed := ui.Rect{
					X: targetBtn.Bounds.X - 4,
					Y: targetBtn.Bounds.Y - 4,
					W: targetBtn.Bounds.W + 8,
					H: targetBtn.Bounds.H + 8,
				}
				vs = append(vs, designspec.EvaluateLocalizedSlowWindowStability(designspec.FastWindowInput{
					Contract:     contract,
					Context:      evalCtx,
					BeforeImg:    beforeImg,
					AfterImg:     slowImg,
					BeforeNodes:  beforeNodes,
					AfterNodes:   slowNodes,
					AfterTexts:   tt.Texts(),
					AllowedRects: []ui.Rect{targetAllowed},
					TargetRole:   targetBtn.Role,
					TargetName:   targetBtn.Name,
					TargetBounds: targetBtn.Bounds,
				})...)

				// 3. Resolved frame: execute the real queued worker job + apply callback,
				// then render two frames to also catch any cascading refreshDiagnostics().
				select {
				case job := <-fixtureSession(live).Jobs:
					if apply := job(ctx); apply != nil {
						fixtureSession(live).Results <- apply
						live.owner.Post()
					}
				default:
					t.Fatal("expected setDiagnosticsOverride to enqueue a worker job")
				}
				tt.Frame()
				tt.Frame()
				resolvedImg := cloneRGBA(tt.Image())
				resolvedNodes := tt.AccessAll()
				_, hasResetBtn := tt.AccessByRole(ui.RoleButton, d.tr("恢复默认"))
				vs = append(vs, designspec.EvaluateResolvedFrame(contract, evalCtx, tt.Texts(), hasResetBtn, "local debug override applied")...)
				vs = append(vs, designspec.EvaluateResolvedPixelIsolation(designspec.FastWindowInput{
					Contract:     contract,
					Context:      evalCtx,
					BeforeImg:    beforeImg,
					AfterImg:     resolvedImg,
					BeforeNodes:  beforeNodes,
					AfterNodes:   resolvedNodes,
					AllowedRects: resolvedAllowed,
				})...)

				if len(vs) > 0 {
					t.Fatalf("diagnostics localized override stability violations:\n%s", designspec.FormatViolations(vs))
				}
			})
		}
	}
}

func TestDesignSpecStateStability(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	if !spec.Laws.StateStability.Enabled {
		t.Fatal("state_stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, contract := range spec.StateInteractions {
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				for _, vp := range matrix.Viewports {
					name := contract.ID + "/" + theme + "/" + locale + "/" + vp.Name
					t.Run(name, func(t *testing.T) {
						switch contract.Action {
						case "quick_panel_merge_separator":
							for _, scale := range matrix.Scales {
								t.Run(fmt.Sprintf("%gx", scale), func(t *testing.T) {
									runMergeSeparatorStability(t, spec, contract, designspec.EvalContext{Scene: contract.Scene, Theme: theme, Locale: locale, Viewport: vp, Scale: scale}, shotDir)
								})
							}
						case "devices_peer_update_notice":
							runDevicesPeerUpdateStateStability(t, spec, contract, theme, locale, vp, shotDir)
						default:
							t.Fatalf("unknown state stability action %q in %s", contract.Action, contract.ID)
						}
					})
				}
			}
		}
	}
}

func measureDesignSpecSatellite(p *quickPanelState, opts ui.TesterOptions, scale float32) (width, height int) {

	measure := ui.NewTesterWith(func() {
		desktopkit.Kit{Dark: opts.Dark}.Apply()
		p.withPanelTextMeasure(ui.Current(), func() { width, height = p.satelliteSize() })
	}, qpPanelWidth, qpPanelHeight, opts)
	measure.SetScale(scale)
	measure.Frame()
	measure.Close()
	return width, height
}

func runMergeSeparatorStability(t *testing.T, spec *designspec.CompiledSpec, contract designspec.StateInteractionSpec, ctx designspec.EvalContext, shotDir string) {
	p := newFixtureQuick(t, ctx.Theme, "history")
	setFixtureLanguage(p.live.binding, ctx.Locale)
	p.live.binding.Events.Close()
	// Exercise both a growing satellite and a capped, scrolling queue.
	count := 3
	if ctx.Viewport.Name == "narrow" {
		count = 10
	}
	for i := range count {
		id := fmt.Sprintf("Row %d", i+1)
		p.toggleMultiSelect(qpEntry{id: id, title: id, text: id, kind: panelmodel.Text})
	}
	opts := ui.TesterOptions{Dark: ctx.Theme == "dark", Preferences: ui.Preferences{ReduceMotion: true}}
	w, h := measureDesignSpecSatellite(p, opts, ctx.Scale)
	tt := ui.NewTesterWith(p.satellite, float32(w), float32(h), opts)
	defer tt.Close()
	tt.SetScale(ctx.Scale)
	tt.Frame()
	before := designSpecLayoutBounds(t, tt, tt.AccessAll())
	for i := range qpMergeSeparators {
		sep := qpMergeSeparators[(i+1)%len(qpMergeSeparators)]
		if err := tt.Click(p.tr(sep.label)); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if p.mergeSeparator().id != sep.id || !tt.HasExactText(p.mergedPreviewText()) {
			t.Fatalf("missing preview for %s", sep.id)
		}
		// Check the callback path before refreshing the host's text measurement.
		if sw, sh := p.satelliteSize(); sw != w || sh != h {
			t.Errorf("%s %s: cached satellite %dx%d -> %dx%d", contract.ID, sep.id, w, h, sw, sh)
		}
		if sw, sh := measureDesignSpecSatellite(p, opts, ctx.Scale); sw != w || sh != h {
			t.Errorf("%s %s: satellite %dx%d -> %dx%d", contract.ID, sep.id, w, h, sw, sh)
		}
		vs := designspec.EvaluateStateHeightStability(designspec.StateStabilityInput{
			SpecID: contract.ID, StateLaws: spec.Laws.StateStability, Context: ctx, Transition: sep.id,
			BaselineNodes: before, StatefulNodes: designSpecLayoutBounds(t, tt, tt.AccessAll()),
		})
		if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
			saveDesignSpecShot(t, shotDir, strings.ReplaceAll(t.Name(), "/", "-")+"-"+sep.id+".png", tt.Image())
		}
		if len(vs) > 0 {
			t.Errorf("%s", designspec.FormatViolations(vs))
		}
	}
}

func runDevicesPeerUpdateStateStability(
	t *testing.T,
	spec *designspec.CompiledSpec,
	contract designspec.StateInteractionSpec,
	theme, locale string,
	vp designspec.Viewport,
	shotDir string,
) {
	t.Helper()
	d := newFixtureDesktop(t, "devices", theme)
	setFixtureLanguage(d.live, locale)
	d.live.Events.Close()

	// Select the first remote peer device (non-local).

	d.peers.Select(setPeerCompatibility(t, d, &engineapi.SyncCompatibility{
		Status: engineapi.SyncCompatibilityMatch,
	}))

	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	tt.Frame()
	baselineNodes := designSpecLayoutBounds(t, tt, tt.AccessAll())

	// Transition peer into SyncCompatibilityUpdatePeer (needs peer update).
	setPeerCompatibility(t, d, &engineapi.SyncCompatibility{
		Status: engineapi.SyncCompatibilityUpdatePeer,
	})
	d.publishView()
	tt.Frame()
	statefulNodes := designSpecLayoutBounds(t, tt, tt.AccessAll())

	evalCtx := designspec.EvalContext{
		Scene:    contract.Scene,
		Theme:    theme,
		Locale:   locale,
		Viewport: vp,
		Scale:    1,
	}
	vs := designspec.EvaluateStateHeightStability(designspec.StateStabilityInput{
		SpecID:        contract.ID,
		StateLaws:     spec.Laws.StateStability,
		Context:       evalCtx,
		Transition:    contract.Action,
		BaselineNodes: baselineNodes,
		StatefulNodes: statefulNodes,
	})
	if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
		outImg := tt.Image()
		if len(vs) > 0 {
			outImg = designspec.AnnotateImage(outImg, vs, 1)
		}
		saveDesignSpecShot(t, shotDir, "state-"+strings.ToLower(contract.ID)+"-"+theme+"-"+locale+"-"+vp.Name+".png", outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("state height stability violations:\n%s", designspec.FormatViolations(vs))
	}
}

func TestDesignSpecPopupStability(t *testing.T) {
	spec := loadDesktopDesignSpec(t)
	if !spec.Laws.PopupStability.Enabled {
		t.Fatal("popup_stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, contract := range spec.PopupInteractions {
		for _, theme := range matrix.Themes {
			for _, scale := range matrix.Scales {
				for _, locale := range matrix.Locales {
					for _, vp := range matrix.Viewports {
						name := fmt.Sprintf("%s/%s/%s/%s/%gx", contract.ID, theme, locale, vp.Name, scale)
						t.Run(name, func(t *testing.T) {
							switch contract.Action {
							case "history_list_context_menu_scroll":
								runHistoryContextMenuScrollStability(t, spec, contract, "list", theme, locale, vp, scale, shotDir)
							case "history_grid_context_menu_scroll":
								runHistoryContextMenuScrollStability(t, spec, contract, "grid", theme, locale, vp, scale, shotDir)
							default:
								t.Fatalf("unknown popup stability action %q in %s", contract.Action, contract.ID)
							}
						})
					}
				}
			}
		}
	}
}

func runHistoryContextMenuScrollStability(
	t *testing.T,
	spec *designspec.CompiledSpec,
	contract designspec.PopupInteractionSpec,
	layout, theme, locale string,
	vp designspec.Viewport,
	scale float32,
	shotDir string,
) {
	t.Helper()
	newScrollableHistory := func() *viewState {
		d := newFixtureDesktop(t, "history", theme)
		setFixtureLanguage(d.live, locale)
		d.live.Events.Close()
		d.live.read.Layout = layout
		// Populate enough entries across two groups so the list/grid is genuinely scrollable.
		base := d.live.read.Rows[0]
		now := time.Now()
		entries := make([]browse.Entry, 0, 24)
		for i := range 24 {
			e := base
			e.ID = fmt.Sprintf("scroll-item-%02d", i+1)
			e.Title = fmt.Sprintf("Clipboard item %02d for scroll context menu gate", i+1)
			e.Preview = fmt.Sprintf("Preview excerpt %02d — deterministic scroll test row", i+1)
			if i < 4 {
				e.CreatedAt = now.Add(-time.Duration(i*5) * time.Minute).UnixMilli()
				e.Date = "今天 09:00"
			} else {
				e.CreatedAt = now.Add(-24*time.Hour - time.Duration(i*5)*time.Minute).UnixMilli()
				e.Date = "昨天 18:00"
			}
			e.Pinned = i == 0
			entries = append(entries, e)
		}
		d.live.read.Rows = entries
		d.live.read.Selected = entries[0].ID
		d.list.Select(entries[0].ID)
		return d
	}

	d := newScrollableHistory()
	tt := ui.NewTesterWith(func() { d.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt.Close)
	if scale != 1 {
		tt.SetScale(scale)
	}
	tt.Frame()

	baselineImg := cloneRGBA(tt.Image())
	baselineNodes := designSpecLayoutBounds(t, tt, tt.AccessAll())
	itemNode, listRect := findHistoryScrollTarget(t, baselineNodes, layout)
	anchor := itemNode.Bounds.Center()

	// Open context menu on the first history item.
	tt.RightClickAt(anchor)
	tt.Advance(200 * time.Millisecond)
	tt.Frame()
	openedImg := cloneRGBA(tt.Image())
	openedNodes := designSpecLayoutBounds(t, tt, tt.AccessAll())

	// Scroll the list/grid down from an uncovered point inside the list viewport
	// while the context menu is open, then simulate a real-world scroll prefetch
	// / contentSerial update that rebuilds historyList.
	scrollPt := ui.Point{X: listRect.X + 24, Y: listRect.Y + listRect.H - 40}
	tt.Scroll(scrollPt, 0, 180)
	tt.Frame()
	d.live.read.ContentRevision++
	d.publishView()
	tt.Frame()
	afterScrollImg := cloneRGBA(tt.Image())
	afterScrollNodes := designSpecLayoutBounds(t, tt, tt.AccessAll())

	// Also verify pure background rebuild without scrolling on a fresh instance
	// so baseline pixels align 1:1 with the un-scrolled frame.
	d2 := newScrollableHistory()
	tt2 := ui.NewTesterWith(func() { d2.view() }, float32(vp.Width), float32(vp.Height), ui.TesterOptions{
		Dark:        theme == "dark",
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	t.Cleanup(tt2.Close)
	if scale != 1 {
		tt2.SetScale(scale)
	}
	tt2.Frame()
	tt2.RightClickAt(anchor)
	tt2.Advance(200 * time.Millisecond)
	tt2.Frame()
	d2.live.read.ContentRevision++
	d2.publishView()
	tt2.Frame()
	afterRebuildImg := cloneRGBA(tt2.Image())
	afterRebuildNodes := designSpecLayoutBounds(t, tt2, tt2.AccessAll())

	evalCtx := designspec.EvalContext{
		Scene:    contract.Scene,
		Theme:    theme,
		Locale:   locale,
		Viewport: vp,
		Scale:    scale,
	}
	vs := designspec.EvaluatePopupScrollStability(designspec.PopupScrollStabilityInput{
		Contract:           contract,
		Laws:               spec.Laws.PopupStability,
		Context:            evalCtx,
		AnchorPoint:        anchor,
		BaselineImg:        baselineImg,
		OpenedImg:          openedImg,
		OpenedNodes:        openedNodes,
		AfterScrollImg:     afterScrollImg,
		AfterScrollNodes:   afterScrollNodes,
		AllowedScrollRects: []ui.Rect{listRect},
		AfterRebuildImg:    afterRebuildImg,
		AfterRebuildNodes:  afterRebuildNodes,
	})
	if shouldSaveDesignSpecShot(shotDir, len(vs) > 0) {
		outImg := afterScrollImg
		if len(vs) > 0 {
			outImg = designspec.AnnotateImage(outImg, vs, scale)
		}
		saveDesignSpecShot(t, shotDir, fmt.Sprintf("popup-%s-%s-%s-%s-%gx.png", strings.ToLower(contract.ID), theme, locale, vp.Name, scale), outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("popup scroll/rebuild stability violations:\n%s", designspec.FormatViolations(vs))
	}
}

func findHistoryScrollTarget(t *testing.T, nodes []ui.AccessInfo, layout string) (ui.AccessInfo, ui.Rect) {
	t.Helper()
	var item ui.AccessInfo
	foundItem := false
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if strings.Contains(n.Name, "Clipboard item 01") {
			item = n
			foundItem = true
			break
		}
	}
	if !foundItem {
		t.Fatalf("history %s fixture missing Clipboard item 01", layout)
	}
	center := item.Bounds.Center()
	var container ui.Rect
	foundContainer := false
	for _, n := range nodes {
		if n.Offscreen || n.Bounds.W <= 1 || n.Bounds.H <= 1 {
			continue
		}
		if n.Role != ui.RoleList && n.Role != ui.RoleScroll {
			continue
		}
		if center.X >= n.Bounds.X && center.X <= n.Bounds.X+n.Bounds.W &&
			center.Y >= n.Bounds.Y && center.Y <= n.Bounds.Y+n.Bounds.H {
			if !foundContainer || (n.Bounds.W*n.Bounds.H < container.W*container.H) {
				container = n.Bounds
				foundContainer = true
			}
		}
	}
	if !foundContainer {
		t.Fatalf("history %s fixture missing scroll/list container enclosing item %+v", layout, item.Bounds)
	}
	return item, container
}
