package main

import (
	"image"
	"image/color"
	"math"
	"testing"
)

func TestCursorTrackInterpolationAndOverlay(t *testing.T) {
	t.Parallel()
	ct := &cursorTrack{}
	ct.initAt(100, 100)
	ct.moveTo(300, 200, 0.5, 0.5)
	ct.clickAt(300, 200, 1.0)

	x, y, ok := ct.positionAt(0.2)
	if !ok || x != 100 || y != 100 {
		t.Fatalf("before move: got (%v,%v,%v)", x, y, ok)
	}
	x, y, ok = ct.positionAt(0.75)
	if !ok || math.Abs(x-200) > 1 || math.Abs(y-150) > 1 {
		t.Fatalf("midpoint: expected ~(200,150), got (%v,%v)", x, y)
	}
	x, y, ok = ct.positionAt(1.2)
	if !ok || x != 300 || y != 200 {
		t.Fatalf("after move: got (%v,%v)", x, y)
	}

	canvas := image.NewRGBA(image.Rect(0, 0, 800, 600))
	for i := 0; i < len(canvas.Pix); i += 4 {
		canvas.Pix[i+0], canvas.Pix[i+1], canvas.Pix[i+2], canvas.Pix[i+3] = 240, 240, 240, 255
	}
	ct.renderOverlay(canvas, 1.05, 2.0)
	// Verify pointer tip pixels near (600, 400) were modified from solid gray.
	c := canvas.RGBAAt(604, 412)
	if c == (color.RGBA{240, 240, 240, 255}) {
		t.Fatalf("expected cursor overlay to draw near (604,412), pixel unchanged")
	}
}

func TestMatchNodeExactRegexAndFallback(t *testing.T) {
	t.Parallel()
	nodes := []autoNode{
		{ID: "n1", Role: "button", Label: "工作", Bounds: autoBounds{X: 10, Y: 20, Width: 80, Height: 32}},
		{ID: "n2", Role: "textbox", Label: "搜索剪贴板历史", Bounds: autoBounds{X: 120, Y: 20, Width: 240, Height: 32}},
	}
	got, ok := matchNode(nodes, "button", "工作")
	if !ok || got.ID != "n1" {
		t.Fatalf("exact match failed: got %+v ok=%v", got, ok)
	}
	got, ok = matchNode(nodes, "any", "~搜索|Search")
	if !ok || got.ID != "n2" {
		t.Fatalf("regex match failed: got %+v ok=%v", got, ok)
	}
	got, ok = matchNode(nodes, "any", "剪贴板")
	if !ok || got.ID != "n2" {
		t.Fatalf("substring fallback failed: got %+v ok=%v", got, ok)
	}
}
