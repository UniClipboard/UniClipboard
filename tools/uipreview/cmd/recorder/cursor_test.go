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

func TestMatchNodeStrictByIDAndRole(t *testing.T) {
	t.Parallel()
	nodes := []autoNode{
		{ID: "n1", Role: "button", Label: "工作", Bounds: autoBounds{X: 10, Y: 20, Width: 80, Height: 32}},
		{ID: "n2", Role: "textbox", Label: "搜索剪贴板历史", Bounds: autoBounds{X: 120, Y: 20, Width: 240, Height: 32}},
		{ID: "n3", Role: "listitem", Label: "近 30 天同步延迟 P95 查询", Bounds: autoBounds{X: 10, Y: 90, Width: 240, Height: 48}},
	}
	got, ok := matchNode(nodes, "n1", "", "")
	if !ok || got.ID != "n1" {
		t.Fatalf("nodeId match failed: got %+v ok=%v", got, ok)
	}
	got, ok = matchNode(nodes, "", "button", "工作")
	if !ok || got.ID != "n1" {
		t.Fatalf("exact role+label match failed: got %+v ok=%v", got, ok)
	}
	got, ok = matchNode(nodes, "", "textbox", "~搜索|Search")
	if !ok || got.ID != "n2" {
		t.Fatalf("regex match failed: got %+v ok=%v", got, ok)
	}
	// Cross-role match must NOT accidentally click a listitem when looking for a button/tab.
	if _, ok := matchNode(nodes, "", "button", "~同步"); ok {
		t.Fatalf("expected cross-role button match for ~同步 to fail, not misclick listitem")
	}
}

func TestCompositeWindowFramesIncludesSatellite(t *testing.T) {
	t.Parallel()
	mainImg := image.NewRGBA(image.Rect(0, 0, 400, 500))
	satImg := image.NewRGBA(image.Rect(0, 0, 320, 360))
	for i := 0; i < len(satImg.Pix); i += 4 {
		satImg.Pix[i+0], satImg.Pix[i+1], satImg.Pix[i+2], satImg.Pix[i+3] = 20, 120, 220, 255
	}
	res := compositeWindowFrames([]windowCaptureItem{
		{
			Info: windowInfo{ID: 1, Kind: "content", Visible: true, ContentBounds: autoBounds{X: 100, Y: 100, Width: 400, Height: 500}},
			Img:  mainImg,
		},
		{
			Info: windowInfo{ID: 2, Kind: "content", Visible: true, ContentBounds: autoBounds{X: 510, Y: 140, Width: 320, Height: 360}},
			Img:  satImg,
		},
	}, false, 400)

	if res.WinCount != 2 {
		t.Fatalf("expected 2 composited windows, got %d", res.WinCount)
	}
	if res.Img.Bounds().Dx() < 730 || res.Img.Bounds().Dy() < 500 {
		t.Fatalf("composite canvas too small for main + satellite: %v", res.Img.Bounds())
	}
	satOff, ok := res.WinOffsets[2]
	if !ok {
		t.Fatalf("missing satellite window offset")
	}
	px := res.Img.RGBAAt(int(satOff.x)+10, int(satOff.y)+10)
	if px != (color.RGBA{20, 120, 220, 255}) {
		t.Fatalf("expected satellite pixel at (%v,%v), got %v", satOff.x+10, satOff.y+10, px)
	}
}
