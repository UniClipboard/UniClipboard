//go:build linux

package quickpanel

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestParseHyprlandCursorPos(t *testing.T) {
	cases := []struct {
		raw  string
		want Point
		ok   bool
	}{
		{"420, 310\n", Point{X: 420, Y: 310}, true},
		{"-120,50", Point{X: -120, Y: 50}, true},
		{"0, 0", Point{X: 0, Y: 0}, true},
		{"", Point{}, false},
		{"not-a-coord", Point{}, false},
		{"10, 20, 30", Point{}, false},
	}
	for _, tc := range cases {
		got, ok := parseHyprlandCursorPos(tc.raw)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseHyprlandCursorPos(%q) = (%+v, %v), want (%+v, %v)", tc.raw, got, ok, tc.want, tc.ok)
		}
	}
}

func TestWaylandCapturePlacementHyprlandIPC(t *testing.T) {
	runtimeDir := t.TempDir()
	sig := "test-sig-123"
	sockDir := filepath.Join(runtimeDir, "hypr", sig)
	if err := os.MkdirAll(sockDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	sockPath := filepath.Join(sockDir, ".socket.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	defer func() { _ = ln.Close() }()

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 32)
			n, _ := conn.Read(buf)
			if string(buf[:n]) == "cursorpos" {
				_, _ = io.WriteString(conn, "640, 280\n")
			}
			_ = conn.Close()
		}
	}()

	t.Setenv("XDG_RUNTIME_DIR", runtimeDir)
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", sig)

	p := newWaylandPlatformWithBackend(nil)

	// Center mode does not query cursorpos; lets compositor center the layer surface.
	if _, ok := p.CapturePlacement(PositionCenter, Target{}); ok {
		t.Fatal("expected PositionCenter to return ok=false on Wayland")
	}

	// Cursor mode queries Hyprland IPC and returns logical DIP coordinates.
	anchor, ok := p.CapturePlacement(PositionCursor, Target{})
	if !ok {
		t.Fatal("expected PositionCursor to resolve via Hyprland IPC")
	}
	if !anchor.HasCursor || !anchor.Logical || anchor.Cursor != (Point{X: 640, Y: 280}) {
		t.Fatalf("unexpected anchor: %+v", anchor)
	}

	// Without HYPRLAND_INSTANCE_SIGNATURE, falls back cleanly.
	t.Setenv("HYPRLAND_INSTANCE_SIGNATURE", "")
	if _, ok := p.CapturePlacement(PositionCursor, Target{}); ok {
		t.Fatal("expected ok=false without HYPRLAND_INSTANCE_SIGNATURE")
	}
}
