package designspec

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/egoist/mygo/ui"
)

type measuredIconButton struct {
	node    ui.AccessInfo
	inkW    float32
	inkH    float32
	inkMax  float32
	btnSize float32
}

// EvaluateIconSize measures rendered foreground icon ink bounds inside square
// icon-only buttons hosted in registered containers (such as ActivityRail
// navigation bars and toolbars). It enforces both:
//   - SPEC-PIX-ICON-FILL: an icon's ink span must not crowd its button bounds.
//   - SPEC-PIX-ICON-PARITY: sibling icon buttons of the same slot size in a
//     container must share visually consistent icon proportions.
func EvaluateIconSize(spec *CompiledSpec, ctx EvalContext, img *image.RGBA, nodes []ui.AccessInfo) []Violation {
	if !spec.Laws.Pixel.IconSizeEnabled || img == nil || len(spec.IconSizeContainerRoles) == 0 {
		return nil
	}
	scale := ctx.Scale
	if scale <= 0 {
		scale = 1
	}
	thresh := spec.Laws.Pixel.IconSizeRGBThreshold
	if thresh <= 0 {
		thresh = 24
	}
	maxH := float32(ctx.Viewport.Height)
	overlays := visibleOverlays(nodes)

	containers := collectIconContainers(spec, nodes, overlays)
	if len(containers) == 0 {
		return nil
	}

	byContainer := make(map[int][]measuredIconButton, len(containers))
	for i, n := range nodes {
		if !isSquareIconButton(n, maxH) || isOccludedByLaterOverlay(i, n.Bounds, overlays) {
			continue
		}
		cIdx := innermostIconContainer(nodes, n.Bounds, containers)
		if cIdx < 0 {
			continue
		}
		inkW, inkH := measureIconInkBoundsDIP(img, n.Bounds, scale, thresh)
		if inkW <= 0 || inkH <= 0 {
			continue
		}
		byContainer[cIdx] = append(byContainer[cIdx], measuredIconButton{
			node:    n,
			inkW:    inkW,
			inkH:    inkH,
			inkMax:  max(inkW, inkH),
			btnSize: min(n.Bounds.W, n.Bounds.H),
		})
	}

	var vs []Violation
	for _, cIdx := range containers {
		items := byContainer[cIdx]
		if len(items) == 0 {
			continue
		}
		vs = append(vs, evaluateContainerIconSizes(spec, ctx, nodes[cIdx], items)...)
	}
	return vs
}

func collectIconContainers(spec *CompiledSpec, nodes []ui.AccessInfo, overlays []indexedOverlay) []int {
	var out []int
	for i, n := range nodes {
		if n.Offscreen || !spec.IconSizeContainerRoles[n.Role] {
			continue
		}
		if n.Bounds.W <= 0 || n.Bounds.H <= 0 || isOccludedByLaterOverlay(i, n.Bounds, overlays) {
			continue
		}
		out = append(out, i)
	}
	return out
}

func innermostIconContainer(nodes []ui.AccessInfo, btn ui.Rect, containerIdxs []int) int {
	bestIdx := -1
	bestArea := float32(math.MaxFloat32)
	for _, idx := range containerIdxs {
		c := nodes[idx].Bounds
		if !rectContainsRect(c, btn, 1.0) {
			continue
		}
		if area := c.W * c.H; area < bestArea {
			bestArea = area
			bestIdx = idx
		}
	}
	return bestIdx
}

func isSquareIconButton(n ui.AccessInfo, maxH float32) bool {
	if n.Offscreen || n.Bounds.Y < 0 || n.Bounds.Y+n.Bounds.H > maxH {
		return false
	}
	switch n.Role {
	case ui.RoleButton, ui.RoleMenuButton, ui.RoleToggleButton:
	default:
		return false
	}
	if n.Bounds.W < 20 || n.Bounds.W > 56 || n.Bounds.H < 20 || n.Bounds.H > 56 {
		return false
	}
	return math.Abs(float64(n.Bounds.W-n.Bounds.H)) <= 2.0
}

func evaluateContainerIconSizes(spec *CompiledSpec, ctx EvalContext, container ui.AccessInfo, items []measuredIconButton) []Violation {
	var vs []Violation
	maxFill := spec.Laws.Pixel.MaxIconFillRatio
	maxSibling := spec.Laws.Pixel.MaxIconSiblingRatio

	groups := make(map[int][]measuredIconButton)
	var groupOrder []int
	for _, item := range items {
		fillRatio := item.inkMax / item.btnSize
		if maxFill > 0 && fillRatio > maxFill {
			rect := item.node.Bounds
			vs = append(vs, Violation{
				SpecID:  "SPEC-PIX-ICON-FILL",
				Context: ctx,
				Summary: fmt.Sprintf("Icon in %s %q fills %.0f%% of its %.1fdip button (ink %.1fx%.1fdip > %.0f%% limit)",
					RoleName(item.node.Role), item.node.Name, fillRatio*100, item.btnSize, item.inkW, item.inkH, maxFill*100),
				Details: []string{
					fmt.Sprintf("container=%s(%q) bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f}",
						RoleName(container.Role), container.Name, item.node.Bounds.X, item.node.Bounds.Y, item.node.Bounds.W, item.node.Bounds.H),
				},
				Hint:      "Scale down the icon or custom vector glyph so it keeps balanced padding inside its square button slot.",
				Highlight: &rect,
			})
		}
		// Ellipsis overflow triggers (RoleMenuButton, e.g. "•••") have a
		// deliberately compact dot glyph and are excluded from sibling parity
		// while still being gated by SPEC-PIX-ICON-FILL above.
		if item.node.Role == ui.RoleMenuButton {
			continue
		}
		bucket := int(math.Round(float64(item.btnSize / 2.0)))
		if _, exists := groups[bucket]; !exists {
			groupOrder = append(groupOrder, bucket)
		}
		groups[bucket] = append(groups[bucket], item)
	}

	if maxSibling < 1.0 {
		return vs
	}
	for _, bucket := range groupOrder {
		group := groups[bucket]
		if len(group) < 2 {
			continue
		}
		med := medianIconSpan(group)
		if med <= 0 {
			continue
		}
		for _, item := range group {
			ratio := item.inkMax / med
			if ratio > maxSibling {
				rect := item.node.Bounds
				vs = append(vs, Violation{
					SpecID:  "SPEC-PIX-ICON-PARITY",
					Context: ctx,
					Summary: fmt.Sprintf("Icon in %s %q is oversized relative to siblings in %s %q (%.1fdip vs median %.1fdip, %.2fx > %.2fx)",
						RoleName(item.node.Role), item.node.Name, RoleName(container.Role), container.Name, item.inkMax, med, ratio, maxSibling),
					Details: []string{
						fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} ink=%.1fx%.1fdip",
							item.node.Bounds.X, item.node.Bounds.Y, item.node.Bounds.W, item.node.Bounds.H, item.inkW, item.inkH),
					},
					Hint:      "Match the rendered icon diameter/size to sibling buttons in the same navigation rail or toolbar.",
					Highlight: &rect,
				})
			} else if inv := med / item.inkMax; inv > maxSibling {
				rect := item.node.Bounds
				vs = append(vs, Violation{
					SpecID:  "SPEC-PIX-ICON-PARITY",
					Context: ctx,
					Summary: fmt.Sprintf("Icon in %s %q is undersized relative to siblings in %s %q (%.1fdip vs median %.1fdip, %.2fx < %.2fx)",
						RoleName(item.node.Role), item.node.Name, RoleName(container.Role), container.Name, item.inkMax, med, ratio, 1/maxSibling),
					Details: []string{
						fmt.Sprintf("bounds={x:%.1f, y:%.1f, w:%.1f, h:%.1f} ink=%.1fx%.1fdip",
							item.node.Bounds.X, item.node.Bounds.Y, item.node.Bounds.W, item.node.Bounds.H, item.inkW, item.inkH),
					},
					Hint:      "Match the rendered icon size to sibling buttons in the same navigation rail or toolbar.",
					Highlight: &rect,
				})
			}
		}
	}
	return vs
}

func medianIconSpan(items []measuredIconButton) float32 {
	vals := make([]float32, len(items))
	for i, it := range items {
		vals[i] = it.inkMax
	}
	slices.Sort(vals)
	mid := len(vals) / 2
	if len(vals)%2 == 1 {
		return vals[mid]
	}
	return (vals[mid-1] + vals[mid]) / 2
}

// sampleIconButtonBackground samples 5 cardinal/interior points that remain
// strictly inside both rounded-square (Radius 8-10) and full-circle (Radius H/2)
// icon buttons, returning their RGB medoid.
func sampleIconButtonBackground(img *image.RGBA, b ui.Rect, scale float32) color.RGBA {
	rect := img.Bounds()
	cx := b.X + b.W/2
	cy := b.Y + b.H/2
	inset := min(float32(4.0), min(b.W, b.H)*0.15)
	diag := min(b.W, b.H) * 0.25
	pts := [5][2]float32{
		{cx, b.Y + inset},
		{cx, b.Y + b.H - inset},
		{b.X + inset, cy},
		{b.X + b.W - inset, cy},
		{b.X + diag, b.Y + diag},
	}
	var samples [5]color.RGBA
	for i, pt := range pts {
		x := clampInt(int(math.Round(float64(pt[0]*scale))), rect.Min.X, rect.Max.X-1)
		y := clampInt(int(math.Round(float64(pt[1]*scale))), rect.Min.Y, rect.Max.Y-1)
		samples[i] = img.RGBAAt(x, y)
	}
	bestIdx := 0
	bestDist := math.MaxInt
	for i := range samples {
		dist := 0
		for j := range samples {
			dist += maxRGBDiff(samples[i], samples[j])
		}
		if dist < bestDist {
			bestDist = dist
			bestIdx = i
		}
	}
	return samples[bestIdx]
}

// measureIconInkBoundsDIP measures the foreground icon ink bounding box in DIPs
// inside a square button, excluding the outer border inset (including full-circle
// button edges) and any top-right corner notification badge or status dot.
func measureIconInkBoundsDIP(img *image.RGBA, b ui.Rect, scale float32, threshold int) (float32, float32) {
	rect := img.Bounds()
	bg := sampleIconButtonBackground(img, b, scale)
	const insetDIP = float32(2.5)
	x0 := clampInt(int(math.Round(float64((b.X+insetDIP)*scale))), rect.Min.X, rect.Max.X-1)
	x1 := clampInt(int(math.Round(float64((b.X+b.W-insetDIP)*scale))), rect.Min.X, rect.Max.X-1)
	y0 := clampInt(int(math.Round(float64((b.Y+insetDIP)*scale))), rect.Min.Y, rect.Max.Y-1)
	y1 := clampInt(int(math.Round(float64((b.Y+b.H-insetDIP)*scale))), rect.Min.Y, rect.Max.Y-1)
	w, h := x1-x0+1, y1-y0+1
	if w <= 2 || h <= 2 {
		return 0, 0
	}

	hasBadge := detectTopRightCornerBadge(img, bg, x0, y0, w, h, scale, threshold)
	maxR := float64(min(b.W, b.H)/2-insetDIP) * float64(scale)
	ink := buildIconInkMask(img, bg, x0, y0, w, h, maxR*maxR, threshold, hasBadge)

	cx, cy := w/2, h/2
	minArea := max(2, int(math.Round(float64(scale))))
	visited := make([]bool, w*h)
	queue := make([]int, 0, 64)
	minX, minY := w, h
	maxX, maxY := -1, -1

	for idx, isInk := range ink {
		if !isInk || visited[idx] {
			continue
		}
		cMinX, cMinY, cMaxX, cMaxY, area := floodIconComponent(ink, visited, queue[:0], w, h, idx)
		if area < minArea || (cMinX > cx && cMaxY < cy) {
			continue
		}
		minX = min(minX, cMinX)
		minY = min(minY, cMinY)
		maxX = max(maxX, cMaxX)
		maxY = max(maxY, cMaxY)
	}
	if maxX < minX || maxY < minY {
		return 0, 0
	}
	return float32(maxX-minX+1) / scale, float32(maxY-minY+1) / scale
}

func detectTopRightCornerBadge(img *image.RGBA, bg color.RGBA, x0, y0, w, h int, scale float32, threshold int) bool {
	cornerPx := max(4, int(math.Round(float64(6.0*scale))))
	for py := range min(cornerPx, h) {
		for px := max(0, w-cornerPx); px < w; px++ {
			if maxRGBDiff(bg, img.RGBAAt(x0+px, y0+py)) > threshold {
				return true
			}
		}
	}
	return false
}

func buildIconInkMask(img *image.RGBA, bg color.RGBA, x0, y0, w, h int, maxR2 float64, threshold int, maskTopRight bool) []bool {
	fcx := float64(w-1) / 2.0
	fcy := float64(h-1) / 2.0
	cx, cy := w/2, h/2
	ink := make([]bool, w*h)
	for py := range h {
		dy := float64(py) - fcy
		for px := range w {
			if maskTopRight && px > cx && py < cy {
				continue
			}
			dx := float64(px) - fcx
			if dx*dx+dy*dy > maxR2 {
				continue
			}
			if maxRGBDiff(bg, img.RGBAAt(x0+px, y0+py)) > threshold {
				ink[py*w+px] = true
			}
		}
	}
	return ink
}

func floodIconComponent(ink, visited []bool, queue []int, w, h, start int) (minX, minY, maxX, maxY, area int) {
	visited[start] = true
	queue = append(queue, start)
	minX, minY = w, h
	maxX, maxY = -1, -1

	for head := 0; head < len(queue); head++ {
		cur := queue[head]
		px := cur % w
		py := cur / w
		area++
		minX = min(minX, px)
		minY = min(minY, py)
		maxX = max(maxX, px)
		maxY = max(maxY, py)

		for dy := -1; dy <= 1; dy++ {
			ny := py + dy
			if ny < 0 || ny >= h {
				continue
			}
			for dx := -1; dx <= 1; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				nx := px + dx
				if nx < 0 || nx >= w {
					continue
				}
				nIdx := ny*w + nx
				if ink[nIdx] && !visited[nIdx] {
					visited[nIdx] = true
					queue = append(queue, nIdx)
				}
			}
		}
	}
	return minX, minY, maxX, maxY, area
}
