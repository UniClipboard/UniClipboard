package designspec

import (
	"bytes"
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

// CueTransitionInput holds before/after renders and semantic snapshots for a
// Cue dynamic zero-pixel-diff-outside check.
type CueTransitionInput struct {
	Contract     CueTransitionSpec
	Context      EvalContext
	BeforeImg    *image.RGBA
	AfterImg     *image.RGBA
	BeforeNodes  []ui.AccessInfo
	AfterNodes   []ui.AccessInfo
	AllowedRects []ui.Rect
}

type diffCluster struct {
	bbox   ui.Rect
	pixels int
}

// EvaluateCueTransition verifies that a dynamic Cue state transition (countdown
// tick, progress step, hover, stack index advance, or cat animation) produces
// zero bounds shift and zero pixel drift outside AllowedRects, clustering any
// unexpected pixel diffs into connected bounding boxes for precise attribution.
func EvaluateCueTransition(in CueTransitionInput) []Violation {
	var vs []Violation
	if in.Contract.ZeroBoundsShift {
		afterMap := indexLeafNodes(in.AfterNodes)
		for _, entry := range indexedLeafList(in.BeforeNodes) {
			before := entry.node
			after, ok := afterMap[entry.key]
			if !ok {
				r := before.Bounds
				vs = append(vs, Violation{
					SpecID:    in.Contract.ID,
					Context:   in.Context,
					Summary:   fmt.Sprintf("Cue control %s %q unmounted during transition %q", RoleName(before.Role), before.Name, in.Contract.Action),
					Hint:      "Keep sibling Cue controls mounted with stable layout during state updates.",
					Highlight: &r,
				})
				continue
			}
			if before.Bounds != after.Bounds {
				r := after.Bounds
				vs = append(vs, Violation{
					SpecID:  in.Contract.ID,
					Context: in.Context,
					Summary: fmt.Sprintf("Cue control %s %q shifted bounds during transition %q", RoleName(before.Role), before.Name, in.Contract.Action),
					Details: []string{
						fmt.Sprintf("before={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", before.Bounds.X, before.Bounds.Y, before.Bounds.W, before.Bounds.H),
						fmt.Sprintf("after ={x:%.1f, y:%.1f, w:%.1f, h:%.1f}", after.Bounds.X, after.Bounds.Y, after.Bounds.W, after.Bounds.H),
					},
					Hint:      "Keep unrelated Cue control geometry fixed during dynamic updates.",
					Highlight: &r,
				})
			}
		}
	}

	if in.Contract.ZeroPixelDiffOutside && in.BeforeImg != nil && in.AfterImg != nil {
		vs = append(vs, checkCueTransitionPixels(in)...)
	}
	return vs
}

func checkCueTransitionPixels(in CueTransitionInput) []Violation {
	scale := in.Context.Scale
	if scale <= 0 {
		scale = 1
	}
	totalChanged, clusters := clusterDiffPixelsOutside(in.BeforeImg, in.AfterImg, in.AllowedRects, scale)
	if totalChanged == 0 {
		return nil
	}
	details := make([]string, 0, len(clusters)*2)
	highlights := make([]ui.Rect, 0, len(clusters))
	for idx, cl := range clusters {
		highlights = append(highlights, cl.bbox)
		if idx >= 5 {
			continue
		}
		details = append(details, fmt.Sprintf("cluster#%d: bbox={x:%.1f, y:%.1f, w:%.1f, h:%.1f} (%d px)",
			idx+1, cl.bbox.X, cl.bbox.Y, cl.bbox.W, cl.bbox.H, cl.pixels))
		if blamed, ok := attributeDiffToControl(cl.bbox, in.BeforeNodes, in.AfterNodes); ok {
			details = append(details, "  "+blamed)
		}
	}
	return []Violation{{
		SpecID:         in.Contract.ID,
		Context:        in.Context,
		Summary:        fmt.Sprintf("Unexpected pixel drift outside allowed regions %v during %q: %d pixels changed across %d cluster(s)", in.Contract.AllowRegions, in.Contract.Action, totalChanged, len(clusters)),
		Details:        details,
		Hint:           "Isolate dynamic repaints (countdown ring, hover fill, progress bar, cat sprite) so unrelated Cue controls have strictly 0 pixel drift.",
		DiffHighlights: highlights,
	}}
}

func clusterDiffPixelsOutside(before, after *image.RGBA, allowed []ui.Rect, scale float32) (int, []diffCluster) {
	if before.Rect == after.Rect && before.Stride == after.Stride && bytes.Equal(before.Pix, after.Pix) {
		return 0, nil
	}
	b := before.Bounds().Intersect(after.Bounds())
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return 0, nil
	}

	diffMask, total := buildOutsideDiffMask(before, after, b, allowed, scale)
	if total == 0 {
		return 0, nil
	}

	visited := make([]bool, w*h)
	var clusters []diffCluster
	queue := make([]int, 0, 64)

	for startIdx, isDiff := range diffMask {
		if !isDiff || visited[startIdx] {
			continue
		}
		cl, nextQueue := bfsDiffCluster(startIdx, w, h, b, scale, diffMask, visited, queue)
		queue = nextQueue
		clusters = append(clusters, cl)
	}

	slices.SortFunc(clusters, func(a, b diffCluster) int {
		if a.pixels != b.pixels {
			return b.pixels - a.pixels
		}
		if a.bbox.X < b.bbox.X {
			return -1
		}
		if a.bbox.X > b.bbox.X {
			return 1
		}
		return 0
	})
	return total, clusters
}

func buildOutsideDiffMask(before, after *image.RGBA, b image.Rectangle, allowed []ui.Rect, scale float32) ([]bool, int) {
	w, h := b.Dx(), b.Dy()
	diffMask := make([]bool, w*h)
	total := 0
	bPix, aPix := before.Pix, after.Pix
	bMinX, bMinY, bStride := before.Rect.Min.X, before.Rect.Min.Y, before.Stride
	aMinX, aMinY, aStride := after.Rect.Min.X, after.Rect.Min.Y, after.Stride
	for y := b.Min.Y; y < b.Max.Y; y++ {
		bRow := (y-bMinY)*bStride + (b.Min.X-bMinX)*4
		aRow := (y-aMinY)*aStride + (b.Min.X-aMinX)*4
		if bytes.Equal(bPix[bRow:bRow+w*4], aPix[aRow:aRow+w*4]) {
			continue
		}
		row := (y - b.Min.Y) * w
		yDIP := float32(y) / scale
		for x := range w {
			off := x * 4
			bo, ao := bRow+off, aRow+off
			if bPix[bo] == aPix[ao] && bPix[bo+1] == aPix[ao+1] && bPix[bo+2] == aPix[ao+2] && bPix[bo+3] == aPix[ao+3] {
				continue
			}
			if pointInAllowed(float32(b.Min.X+x)/scale, yDIP, allowed) {
				continue
			}
			diffMask[row+x] = true
			total++
		}
	}
	return diffMask, total
}

func bfsDiffCluster(startIdx, w, h int, b image.Rectangle, scale float32, diffMask, visited []bool, queue []int) (diffCluster, []int) {
	visited[startIdx] = true
	queue = append(queue[:0], startIdx)
	sx, sy := startIdx%w, startIdx/w
	minX, maxX := sx, sx
	minY, maxY := sy, sy
	count := 0

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		cx, cy := cur%w, cur/w
		count++
		minX, maxX = min(minX, cx), max(maxX, cx)
		minY, maxY = min(minY, cy), max(maxY, cy)

		for dy := -1; dy <= 1; dy++ {
			ny := cy + dy
			if ny < 0 || ny >= h {
				continue
			}
			for dx := -1; dx <= 1; dx++ {
				nx := cx + dx
				if (dx == 0 && dy == 0) || nx < 0 || nx >= w {
					continue
				}
				nIdx := ny*w + nx
				if diffMask[nIdx] && !visited[nIdx] {
					visited[nIdx] = true
					queue = append(queue, nIdx)
				}
			}
		}
	}

	return diffCluster{
		bbox: ui.Rect{
			X: float32(b.Min.X+minX) / scale,
			Y: float32(b.Min.Y+minY) / scale,
			W: float32(maxX-minX+1) / scale,
			H: float32(maxY-minY+1) / scale,
		},
		pixels: count,
	}, queue
}

// CueMorphFrame captures a single keyframe during Receive -> Action morph.
type CueMorphFrame struct {
	T        float32
	RawImg   *image.RGBA
	Nodes    []ui.AccessInfo
	Viewport Viewport
}

// EvaluateCueMorphContinuity validates geometric continuity across Receive -> Action
// morph keyframes: constant 44 DIP height, monotonic width transition, anchored
// 30x30 right dismiss button, and transparent outer stage corners on every frame.
func EvaluateCueMorphContinuity(spec *CompiledSpec, contract CueMorphSpec, baseCtx EvalContext, frames []CueMorphFrame, translate TranslateFunc) []Violation {
	var vs []Violation
	if len(frames) < 2 {
		return nil
	}
	prof := spec.CueProfile
	toolbarName := translateKey(contract.ToolbarNameKey, translate)
	dismissName := translateKey(contract.DismissNameKey, translate)

	widths := make([]float32, 0, len(frames))
	for _, f := range frames {
		ctx := baseCtx
		ctx.Scene = fmt.Sprintf("%s@t=%.2f", contract.Scene, f.T)
		ctx.Viewport = f.Viewport

		if f.RawImg != nil {
			vs = append(vs, checkCueTransparentStage(prof, ctx, f.RawImg)...)
		}

		pill, hasPill := findAnchor(f.Nodes, ui.RoleToolbar, toolbarName)
		if !hasPill {
			vs = append(vs, Violation{
				SpecID:  contract.ID,
				Context: ctx,
				Summary: fmt.Sprintf("Morph frame t=%.2f missing Cue toolbar %q", f.T, toolbarName),
				Hint:    "Keep RoleToolbar mounted on the Cue pill across all morph keyframes.",
			})
			continue
		}
		widths = append(widths, pill.Bounds.W)

		if dh := float32(math.Abs(float64(pill.Bounds.H - prof.PillHeightDIP))); dh > prof.PillHeightToleranceDIP {
			r := pill.Bounds
			vs = append(vs, Violation{
				SpecID:    contract.ID,
				Context:   ctx,
				Summary:   fmt.Sprintf("Morph frame t=%.2f pill height %.2f dip deviates from %.1f dip", f.T, pill.Bounds.H, prof.PillHeightDIP),
				Hint:      "Keep Cue pill height strictly locked to cue.PillHeight (44 DIP) throughout morph.",
				Highlight: &r,
			})
		}

		vpRect := ui.Rect{X: 0, Y: 0, W: float32(f.Viewport.Width), H: float32(f.Viewport.Height)}
		if !rectContainsRect(vpRect, pill.Bounds, 0.5) {
			r := pill.Bounds
			vs = append(vs, Violation{
				SpecID:    contract.ID,
				Context:   ctx,
				Summary:   fmt.Sprintf("Morph frame t=%.2f pill %+v overflows viewport [0..%d, 0..%d]", f.T, pill.Bounds, f.Viewport.Width, f.Viewport.Height),
				Hint:      "Reserve max(receiveWidth, actionWidth) in WindowSize during morph.",
				Highlight: &r,
			})
		}

		dismiss, hasDismiss := findAnchor(f.Nodes, ui.RoleButton, dismissName)
		if !hasDismiss {
			vs = append(vs, Violation{
				SpecID:  contract.ID,
				Context: ctx,
				Summary: fmt.Sprintf("Morph frame t=%.2f missing persistent dismiss button %q", f.T, dismissName),
				Hint:    "Keep the 30x30 right dismiss button mounted across all morph keyframes.",
			})
			continue
		}
		b := dismiss.Bounds
		pillCY := pill.Bounds.Y + pill.Bounds.H/2
		if dy := float32(math.Abs(float64((b.Y + b.H/2) - pillCY))); dy > prof.AlignCenterYTolerance {
			r := b
			vs = append(vs, Violation{
				SpecID:    contract.ID,
				Context:   ctx,
				Summary:   fmt.Sprintf("Morph frame t=%.2f dismiss button vertical center %.2f misaligned with pill %.2f", f.T, b.Y+b.H/2, pillCY),
				Hint:      "Keep dismiss button centered vertically inside the 44 DIP pill during morph.",
				Highlight: &r,
			})
		}
		rightInset := (pill.Bounds.X + pill.Bounds.W) - (b.X + b.W)
		if di := float32(math.Abs(float64(rightInset - contract.DismissRightInsetDIP))); di > contract.DismissRightInsetTolDP {
			r := b
			vs = append(vs, Violation{
				SpecID:    contract.ID,
				Context:   ctx,
				Summary:   fmt.Sprintf("Morph frame t=%.2f dismiss right inset %.2f dip deviates from %.1f±%.1f dip", f.T, rightInset, contract.DismissRightInsetDIP, contract.DismissRightInsetTolDP),
				Hint:      "Anchor dismiss button to the pill's right padding (6 DIP) throughout width interpolation.",
				Highlight: &r,
			})
		}
	}

	if len(widths) >= 2 {
		increasing := widths[len(widths)-1] >= widths[0]
		for i := 1; i < len(widths); i++ {
			if increasing && widths[i]+0.5 < widths[i-1] {
				vs = append(vs, Violation{
					SpecID:  contract.ID,
					Context: baseCtx,
					Summary: fmt.Sprintf("Morph pill width regressed non-monotonically between frame %d (%.1f) and %d (%.1f)", i-1, widths[i-1], i, widths[i]),
					Hint:    "Interpolate pill width smoothly with easeOutMorph between receive and action widths.",
				})
			} else if !increasing && widths[i]-0.5 > widths[i-1] {
				vs = append(vs, Violation{
					SpecID:  contract.ID,
					Context: baseCtx,
					Summary: fmt.Sprintf("Morph pill width jumped non-monotonically between frame %d (%.1f) and %d (%.1f)", i-1, widths[i-1], i, widths[i]),
					Hint:    "Interpolate pill width smoothly with easeOutMorph between receive and action widths.",
				})
			}
		}
	}
	return vs
}
