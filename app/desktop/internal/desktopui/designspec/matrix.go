package designspec

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/boardui"
	"github.com/uniclipboard/unic/app/desktop/internal/desktopkit"
)

// RenderScene owns a fresh opening for one cell. A different locale must
// not inherit a previous cell's service configuration or pending replies.
type RenderScene func(t *testing.T, scene, theme, locale string, vp Viewport, scale float32) (*ui.Tester, TranslateFunc)

func PanelScene(id string) bool {
	return id == "quick-panel" || strings.HasPrefix(id, "quick-panel:")
}

// RunLaws checks every cell of the supplied opening. The two suites use the
// same matrix, tolerances, geometry checks and screenshot names.
func (spec *CompiledSpec) RunLaws(t *testing.T, panel bool, render RenderScene) {
	t.Helper()
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	var failures []string
	matrix := spec.Laws.Matrix
	if os.Getenv("UNIC_DESIGNSPEC_FULL") == "1" && len(spec.Laws.FullMatrix.Themes) > 0 {
		matrix = spec.Laws.FullMatrix
	}

	for _, sc := range spec.Scenes {
		if PanelScene(sc.ID) != panel {
			continue
		}
		viewports := matrix.Viewports
		if sc.CustomViewport != nil {
			viewports = []Viewport{*sc.CustomViewport}
		}
		for _, theme := range matrix.Themes {
			for _, locale := range matrix.Locales {
				for _, vp := range viewports {
					for _, scale := range matrix.Scales {
						scaleTag := fmt.Sprintf("%.0fx", scale)
						name := sc.ID + "/" + theme + "/" + locale + "/" + vp.Name + "/" + scaleTag
						stage := "render"
						passed := t.Run(name, func(t *testing.T) {
							spec.checkCell(t, EvalContext{Scene: sc.ID, Theme: theme, Locale: locale, Viewport: vp, Scale: scale}, render, shotDir, &stage)
						})
						if !passed {
							failures = append(failures, name+" ("+stage+")")
						}
					}
				}
			}
		}
	}
	// CI keeps only the tail of the package output. Report static matrix IDs here.
	if len(failures) != 0 {
		t.Logf("Failed DesignSpec cases: %s", strings.Join(failures, ", "))
	}
}

func (spec *CompiledSpec) checkCell(t *testing.T, ctx EvalContext, render RenderScene, shotDir string, stage *string) {
	t.Helper()
	tt, translate := render(t, ctx.Scene, ctx.Theme, ctx.Locale, ctx.Viewport, ctx.Scale)
	*stage = "accessibility"
	filename := func(suffix string) string {
		safeID := strings.ReplaceAll(ctx.Scene, ":", "_")
		return fmt.Sprintf("%s-%s-%s-%s-%.0fx%s.png", safeID, ctx.Theme, ctx.Locale, ctx.Viewport.Name, ctx.Scale, suffix)
	}
	if shotDir != "" {
		// Capture before the tester closes if a fixture assertion stops the cell.
		t.Cleanup(func() {
			if t.Failed() && *stage != "laws" {
				SaveShot(t, shotDir, filename("-failure"), tt.Image())
			}
		})
	}
	nodes := tt.AccessAll()
	geometryNodes := LayoutBounds(t, tt, nodes)
	img := tt.Image()
	if ctx.Scene == "quick-panel:link-satellite" {
		ctx.Viewport.Height = img.Bounds().Dy() / int(ctx.Scale)
	}
	*stage = "laws"
	vs := EvaluateGeometry(spec, ctx, geometryNodes, translate)
	vs = append(vs, EvaluateTextBleed(spec, ctx, img, geometryNodes)...)
	vs = append(vs, EvaluateVerticalTextBleed(spec, ctx, img, geometryNodes)...)
	vs = append(vs, EvaluateControlTextFit(ControlTextFitInput{
		Spec:        spec,
		Context:     ctx,
		Nodes:       nodes,
		Translate:   translate,
		Texts:       tt.Texts(),
		FindText:    tt.Find,
		MeasureText: MeasureSingleLineTextWidth,
	})...)
	vs = append(vs, EvaluateContrast(spec, ctx, img, contrastNodes(nodes, geometryNodes, ctx.Viewport))...)
	vs = append(vs, EvaluateIconSize(spec, ctx, img, nodes)...)
	vs = append(vs, EvaluateColorConstraints(spec, ctx, img, nodes, translate)...)
	if ctx.Scene == "quick-panel:link-satellite" {
		vs = append(vs, EvaluateLinkSatellite(ctx, img, tt.Find, translate, SatelliteLinkURL)...)
	}
	if ShouldSaveShot(shotDir, len(vs) > 0) {
		outImg := img
		if len(vs) > 0 {
			outImg = AnnotateImage(img, vs, ctx.Scale)
		}
		SaveShot(t, shotDir, filename(""), outImg)
	}
	if len(vs) > 0 {
		t.Fatalf("designspec violations:\n%s", FormatViolations(vs))
	}
	if ctx.Scene == "history" {
		*stage = "quick-copy hover"
		checkQuickCopyHover(t, tt, spec, ctx, translate("复制"), shotDir)
	}
}

// Geometry and edge sampling use each control's full box. The visible part
// from AccessAll gives the bounds for on-screen interaction checks.
func LayoutBounds(t *testing.T, tt *ui.Tester, visible []ui.AccessInfo) []ui.AccessInfo {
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

const SatelliteLinkURL = "https://example.com/projects/clipboard/desktop/pull/3285"

type textMeasureKey struct {
	text   string
	size   float32
	weight int
}

var (
	textMeasureMu    sync.Mutex
	textMeasureCache = map[textMeasureKey]float32{}
)

func MeasureSingleLineTextWidth(text string, fontSize float32, weight int) float32 {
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

func SaveShot(t *testing.T, dir, filename string, img *image.RGBA) {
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

func ShouldSaveShot(shotDir string, hasViolations bool) bool {
	if shotDir == "" {
		return false
	}
	if os.Getenv("UNIC_DESIGNSPEC_SHOT_ON_FAIL") == "1" {
		return hasViolations
	}
	return true
}

func CloneRGBA(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

func (spec *CompiledSpec) RunHoverSweep(t *testing.T, panel bool, mount func(*testing.T, string, string, Viewport) *ui.Tester) {
	t.Helper()
	if !spec.Laws.Hover.Enabled {
		t.Fatal("hover stability law must be enabled")
	}
	shotDir := os.Getenv("UNIC_DESIGNSPEC_SHOT_DIR")
	fullMatrix := os.Getenv("UNIC_DESIGNSPEC_FULL") == "1"
	themes := []string{"light"}
	if fullMatrix {
		themes = []string{"light", "dark"}
	}

	for _, sc := range spec.Scenes {
		if PanelScene(sc.ID) != panel {
			continue
		}
		vp := spec.Laws.Matrix.Viewports[0]
		if sc.CustomViewport != nil {
			vp = *sc.CustomViewport
		}
		for _, theme := range themes {
			t.Run(sc.ID+"/"+theme, func(t *testing.T) {
				tt := mount(t, sc.ID, theme, vp)
				spec.checkHover(t, tt, EvalContext{Scene: sc.ID, Theme: theme, Locale: "zh-CN", Viewport: vp, Scale: 1}, shotDir, fullMatrix)
			})
		}
	}
}

func (spec *CompiledSpec) checkHover(t *testing.T, tt *ui.Tester, evalCtx EvalContext, shotDir string, fullMatrix bool) {
	t.Helper()
	type shapeKey struct {
		role ui.AccessRole
		x    int
		w    int
		h    int
	}

	tt.MoveTo(ui.Point{X: 1, Y: 1})
	idleImg := SettleIdleFrame(tt)
	idleNodes := tt.AccessAll()

	var allVs []Violation
	var firstFailImg *image.RGBA
	var lastTarget ui.AccessInfo
	hoveredAny := false
	seenShapes := make(map[shapeKey]int)

	for _, node := range idleNodes {
		if node.Offscreen || node.Disabled || !IsLeafInteractive(node.Role) {
			continue
		}
		if node.Bounds.W <= 2 || node.Bounds.H <= 2 {
			continue
		}
		cx := node.Bounds.X + node.Bounds.W/2
		cy := node.Bounds.Y + node.Bounds.H/2
		if cx <= 1 || cy <= 1 || cx >= float32(evalCtx.Viewport.Width)-1 || cy >= float32(evalCtx.Viewport.Height)-1 {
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

		vs := EvaluateHoverStability(HoverStabilityInput{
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
				firstFailImg = CloneRGBA(tt.Image())
			}
			allVs = append(allVs, vs...)
			break
		}
	}
	if len(allVs) == 0 && hoveredAny && spec.Laws.Hover.RequireUnhoverRestore {
		tt.MoveTo(ui.Point{X: 1, Y: 1})
		restoredNodes := tt.AccessAll()
		restoredImg := tt.Image()
		vs := EvaluateHoverStability(HoverStabilityInput{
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
			firstFailImg = CloneRGBA(restoredImg)
			allVs = append(allVs, vs...)
		}
	}
	if ShouldSaveShot(shotDir, len(allVs) > 0) && firstFailImg != nil {
		safeID := strings.ReplaceAll(evalCtx.Scene, ":", "_")
		SaveShot(t, shotDir, "hover-sweep-"+safeID+"-"+evalCtx.Theme+".png", AnnotateImage(firstFailImg, allVs, 1))
	}
	if len(allVs) > 0 {
		t.Fatalf("global hover sweep violations:\n%s", FormatViolations(allVs))
	}
}

func SettleIdleFrame(tt *ui.Tester) *image.RGBA {
	tt.Frame()
	prev := CloneRGBA(tt.Image())
	// Allow one-shot async fixture thumbnails/images to settle before taking the
	// pixel-exact idle baseline.
	for range 4 {
		tt.Frame()
		cur := CloneRGBA(tt.Image())
		if bytes.Equal(prev.Pix, cur.Pix) {
			return cur
		}
		prev = cur
	}
	return prev
}

func SyntheticBitmap(t *testing.T, w, h int, c color.RGBA) *ui.Bitmap {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			// Give a subtle gradient so the rendered OG cover is visually crisp.
			r := uint8(min(255, int(c.R)+x*40/max(1, w)))
			g := uint8(min(255, int(c.G)+y*30/max(1, h)))
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: c.B, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	bmp, err := ui.DecodeBitmap(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	return bmp
}
