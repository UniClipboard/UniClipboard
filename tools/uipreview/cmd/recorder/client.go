package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net"
	"regexp"
	"slices"
	"strings"
	"time"
)

type autoClient struct {
	endpoint string
	windowID int
}

type autoBounds struct {
	X      float64 `json:"x"`
	Y      float64 `json:"y"`
	Width  float64 `json:"width"`
	Height float64 `json:"height"`
}

type windowInfo struct {
	ID            int        `json:"id"`
	Title         string     `json:"title"`
	Kind          string     `json:"kind"`
	Bounds        autoBounds `json:"bounds"`
	ContentBounds autoBounds `json:"contentBounds"`
	Focused       bool       `json:"focused"`
	Visible       bool       `json:"visible"`
}

type autoNode struct {
	ID          string     `json:"id"`
	WindowID    int        `json:"windowId,omitempty"`
	WindowTitle string     `json:"windowTitle,omitempty"`
	Role        string     `json:"role"`
	Label       string     `json:"label"`
	Value       string     `json:"value"`
	States      []string   `json:"states"`
	Bounds      autoBounds `json:"bounds"`
}

type compositeCapture struct {
	Img        *image.RGBA
	Scale      float64
	WinOffsets map[int]pointF
	WinCount   int
}

func (c *autoClient) call(ctx context.Context, method string, params, out any) error {
	deadline := 8 * time.Second
	if method == "capture" {
		deadline = 20 * time.Second
	}
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "unix", c.endpoint)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(deadline)); err != nil {
		return err
	}
	if err := json.NewEncoder(conn).Encode(map[string]any{
		"id":     1,
		"method": method,
		"params": params,
	}); err != nil {
		return err
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.NewDecoder(conn).Decode(&resp); err != nil {
		return err
	}
	if resp.Error != nil {
		return fmt.Errorf("automation %s: %s", resp.Error.Code, resp.Error.Message)
	}
	if out != nil {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

func (c *autoClient) listVisibleWindows(ctx context.Context) ([]windowInfo, error) {
	var result struct {
		Windows []windowInfo `json:"windows"`
	}
	if err := c.call(ctx, "windows", nil, &result); err != nil {
		return nil, err
	}
	visible := make([]windowInfo, 0, len(result.Windows))
	for _, w := range result.Windows {
		if w.Visible && w.Kind == "content" {
			visible = append(visible, w)
		}
	}
	slices.SortFunc(visible, func(a, b windowInfo) int { return a.ID - b.ID })
	return visible, nil
}

func (c *autoClient) waitWindow(ctx context.Context, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		ws, err := c.listVisibleWindows(ctx)
		if err == nil && len(ws) > 0 {
			c.windowID = ws[0].ID
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return errors.New("timed out waiting for visible content window")
}

func (c *autoClient) idle(ctx context.Context, timeoutMs int) {
	ws, err := c.listVisibleWindows(ctx)
	if err != nil || len(ws) == 0 {
		_ = c.call(ctx, "idle", map[string]any{"window": c.windowID, "timeout": timeoutMs}, nil)
		return
	}
	for _, w := range ws {
		_ = c.call(ctx, "idle", map[string]any{"window": w.ID, "timeout": timeoutMs}, nil)
	}
}

func (c *autoClient) allTrees(ctx context.Context) ([]autoNode, []windowInfo, error) {
	ws, err := c.listVisibleWindows(ctx)
	if err != nil {
		return nil, nil, err
	}
	if len(ws) == 0 {
		return nil, nil, errors.New("no visible content windows")
	}
	var all []autoNode
	for _, w := range ws {
		var out struct {
			Nodes []autoNode `json:"nodes"`
		}
		if err := c.call(ctx, "tree", map[string]any{"window": w.ID}, &out); err != nil {
			continue
		}
		for i := range out.Nodes {
			out.Nodes[i].WindowID = w.ID
			out.Nodes[i].WindowTitle = w.Title
		}
		all = append(all, out.Nodes...)
	}
	return all, ws, nil
}

func (c *autoClient) captureWindowImage(ctx context.Context, windowID int) (image.Image, []byte, error) {
	var out struct {
		PNG string `json:"png"`
	}
	if err := c.call(ctx, "capture", map[string]any{"window": windowID}, &out); err != nil {
		return nil, nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(out.PNG)
	if err != nil {
		return nil, nil, err
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, nil, err
	}
	return img, raw, nil
}

type windowCaptureItem struct {
	Info windowInfo
	Img  *image.RGBA
}

// captureComposite captures all visible content windows (e.g. Quick Panel + Flyout satellite)
// and composites them onto a single canvas preserving their relative screen layout.
func (c *autoClient) captureComposite(ctx context.Context, dark bool, fallbackLogicalW int) (compositeCapture, error) {
	ws, err := c.listVisibleWindows(ctx)
	if err != nil {
		return compositeCapture{}, err
	}
	if len(ws) == 0 {
		return compositeCapture{}, errors.New("no visible content windows")
	}
	items := make([]windowCaptureItem, 0, len(ws))
	for _, w := range ws {
		img, _, capErr := c.captureWindowImage(ctx, w.ID)
		if capErr != nil {
			continue
		}
		items = append(items, windowCaptureItem{Info: w, Img: cloneRGBA(img)})
	}
	if len(items) == 0 {
		return compositeCapture{}, errors.New("failed to capture any visible window")
	}
	return compositeWindowFrames(items, dark, fallbackLogicalW), nil
}

func backdropColor(dark bool) color.RGBA {
	if dark {
		return color.RGBA{R: 22, G: 24, B: 29, A: 255}
	}
	return color.RGBA{R: 236, G: 239, B: 244, A: 255}
}

func inferScale(item windowCaptureItem, fallbackLogicalW int) float64 {
	logicalW := item.Info.ContentBounds.Width
	if logicalW <= 1 {
		logicalW = item.Info.Bounds.Width
	}
	if logicalW <= 1 && fallbackLogicalW > 0 {
		logicalW = float64(fallbackLogicalW)
	}
	if logicalW <= 1 {
		return 1.0
	}
	s := float64(item.Img.Bounds().Dx()) / logicalW
	if s < 0.75 || s > 4.0 {
		return 1.0
	}
	return math.Round(s*2) / 2
}

func compositeWindowFrames(items []windowCaptureItem, dark bool, fallbackLogicalW int) compositeCapture {
	scale := inferScale(items[0], fallbackLogicalW)
	if len(items) == 1 {
		return compositeCapture{
			Img:        items[0].Img,
			Scale:      scale,
			WinOffsets: map[int]pointF{items[0].Info.ID: {x: 0, y: 0}},
			WinCount:   1,
		}
	}

	// Determine logical placement for each window; fall back to side-by-side if bounds are unset/coincident.
	type placed struct {
		item windowCaptureItem
		x, y float64
		w, h float64
	}
	rects := make([]placed, len(items))
	hasDistinctPositions := false
	firstRect := items[0].Info.ContentBounds
	if firstRect.Width <= 1 {
		firstRect = items[0].Info.Bounds
	}
	for i, it := range items {
		r := it.Info.ContentBounds
		if r.Width <= 1 {
			r = it.Info.Bounds
		}
		lw := float64(it.Img.Bounds().Dx()) / scale
		lh := float64(it.Img.Bounds().Dy()) / scale
		rects[i] = placed{item: it, x: r.X, y: r.Y, w: lw, h: lh}
		if i > 0 && (math.Abs(r.X-firstRect.X) > 2 || math.Abs(r.Y-firstRect.Y) > 2) {
			hasDistinctPositions = true
		}
	}
	if !hasDistinctPositions {
		const gap = 12.0
		curX := 0.0
		for i := range rects {
			rects[i].x = curX
			rects[i].y = 0
			curX += rects[i].w + gap
		}
	}

	const pad = 16.0
	minX, minY := math.Inf(1), math.Inf(1)
	maxX, maxY := math.Inf(-1), math.Inf(-1)
	for _, p := range rects {
		minX = math.Min(minX, p.x)
		minY = math.Min(minY, p.y)
		maxX = math.Max(maxX, p.x+p.w)
		maxY = math.Max(maxY, p.y+p.h)
	}

	canvasW := int(math.Ceil((maxX - minX + 2*pad) * scale))
	canvasH := int(math.Ceil((maxY - minY + 2*pad) * scale))
	canvas := image.NewRGBA(image.Rect(0, 0, canvasW, canvasH))
	draw.Draw(canvas, canvas.Bounds(), &image.Uniform{C: backdropColor(dark)}, image.Point{}, draw.Src)

	offsets := make(map[int]pointF, len(rects))
	for _, p := range rects {
		offX := p.x - minX + pad
		offY := p.y - minY + pad
		offsets[p.item.Info.ID] = pointF{x: offX, y: offY}
		dx := int(math.Round(offX * scale))
		dy := int(math.Round(offY * scale))
		dstRect := image.Rect(dx, dy, dx+p.item.Img.Bounds().Dx(), dy+p.item.Img.Bounds().Dy())
		draw.Draw(canvas, dstRect, p.item.Img, p.item.Img.Bounds().Min, draw.Over)
	}

	return compositeCapture{
		Img:        canvas,
		Scale:      scale,
		WinOffsets: offsets,
		WinCount:   len(rects),
	}
}

func (c *autoClient) clickAt(ctx context.Context, windowID int, x, y float64) error {
	if windowID == 0 {
		windowID = c.windowID
	}
	return c.call(ctx, "input", map[string]any{
		"window": windowID,
		"events": []any{map[string]any{"type": "click", "x": x, "y": y}},
	}, nil)
}

func (c *autoClient) sendKey(ctx context.Context, windowID int, key string) error {
	if windowID == 0 {
		windowID = c.windowID
	}
	return c.call(ctx, "input", map[string]any{
		"window": windowID,
		"events": []any{map[string]any{"type": "key", "key": key}},
	}, nil)
}

func (c *autoClient) setValue(ctx context.Context, windowID int, nodeID, text string) error {
	if windowID == 0 {
		windowID = c.windowID
	}
	return c.call(ctx, "act", map[string]any{
		"window": windowID,
		"id":     nodeID,
		"action": "setValue",
		"text":   text,
	}, nil)
}

func (c *autoClient) scrollIntoView(ctx context.Context, windowID int, nodeID string) {
	if windowID == 0 {
		windowID = c.windowID
	}
	_ = c.call(ctx, "act", map[string]any{
		"window": windowID,
		"id":     nodeID,
		"action": "scrollIntoView",
	}, nil)
}

func hasValidBounds(n autoNode) bool {
	return n.Bounds.Width > 1 && n.Bounds.Height > 1
}

func findFirstNode(nodes []autoNode, pred func(autoNode) bool) (autoNode, bool) {
	for _, n := range nodes {
		if hasValidBounds(n) && pred(n) {
			return n, true
		}
	}
	return autoNode{}, false
}

// matchNode locates an accessible element strictly by nodeID (preferred) or role + exact/regex label.
// It deliberately avoids cross-role or loose substring fallbacks that can misclick unrelated list rows.
func matchNode(nodes []autoNode, nodeID, role, label string) (autoNode, bool) {
	if id := strings.TrimSpace(nodeID); id != "" {
		if n, ok := findFirstNode(nodes, func(n autoNode) bool { return n.ID == id }); ok {
			return n, true
		}
	}

	wantRole := strings.ToLower(strings.TrimSpace(role))
	roleOK := func(n autoNode) bool {
		return wantRole == "" || wantRole == "any" || wantRole == "*" || strings.EqualFold(n.Role, wantRole)
	}

	isRegex := strings.HasPrefix(label, "~")
	var re *regexp.Regexp
	if isRegex {
		re, _ = regexp.Compile("(?i)" + strings.TrimPrefix(label, "~"))
	}
	labelOK := func(n autoNode) bool {
		if label == "" {
			return false
		}
		if isRegex {
			return re != nil && re.MatchString(n.Label)
		}
		return n.Label == label
	}

	return findFirstNode(nodes, func(n autoNode) bool { return roleOK(n) && labelOK(n) })
}
