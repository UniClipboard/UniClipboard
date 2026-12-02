//go:build linux

package quickpanel

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jezek/xgb/xproto"
)

const hyprlandIPCTimeout = 150 * time.Millisecond

// CapturePlacement resolves the pointer position on Wayland compositors that
// expose a compositor-specific IPC socket (Hyprland). Other Wayland
// compositors return false so the compositor centers the layer surface on its
// active output.
func (p *waylandPlatform) CapturePlacement(mode string, _ Target) (PlacementAnchor, bool) {
	switch NormalizePosition(mode) {
	case PositionCursor, PositionCaret:
	default:
		return PlacementAnchor{}, false
	}
	pt, ok := queryHyprlandCursorPos()
	if !ok {
		return PlacementAnchor{}, false
	}
	return PlacementAnchor{
		HasCursor: true,
		Cursor:    pt,
		Logical:   true,
	}, true
}

// CapturePlacement captures the X11 root pointer position for cursor placement.
func (p *x11Platform) CapturePlacement(mode string, _ Target) (PlacementAnchor, bool) {
	switch NormalizePosition(mode) {
	case PositionCursor, PositionCaret:
	default:
		return PlacementAnchor{}, false
	}
	if p.conn == nil {
		return PlacementAnchor{}, false
	}
	reply, err := xproto.QueryPointer(p.conn, p.root).Reply()
	if err != nil || reply == nil {
		return PlacementAnchor{}, false
	}
	return PlacementAnchor{
		HasCursor: true,
		Cursor:    Point{X: int(reply.RootX), Y: int(reply.RootY)},
		Logical:   true,
	}, true
}

func hyprlandSocketPaths() []string {
	sig := strings.TrimSpace(os.Getenv("HYPRLAND_INSTANCE_SIGNATURE"))
	if sig == "" {
		return nil
	}
	var paths []string
	if runtimeDir := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR")); runtimeDir != "" {
		paths = append(paths, filepath.Join(runtimeDir, "hypr", sig, ".socket.sock"))
	}
	paths = append(paths, filepath.Join("/tmp/hypr", sig, ".socket.sock"))
	return paths
}

func queryHyprlandCursorPos() (Point, bool) {
	for _, sock := range hyprlandSocketPaths() {
		if pt, ok := queryHyprlandCursorPosFromSocket(sock); ok {
			return pt, true
		}
	}
	return Point{}, false
}

func queryHyprlandCursorPosFromSocket(sockPath string) (Point, bool) {
	conn, err := net.DialTimeout("unix", sockPath, hyprlandIPCTimeout)
	if err != nil {
		return Point{}, false
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(hyprlandIPCTimeout))
	if _, err := io.WriteString(conn, "cursorpos"); err != nil {
		return Point{}, false
	}
	raw, err := io.ReadAll(io.LimitReader(conn, 128))
	if err != nil {
		return Point{}, false
	}
	return parseHyprlandCursorPos(string(raw))
}

func parseHyprlandCursorPos(raw string) (Point, bool) {
	parts := strings.Split(strings.TrimSpace(raw), ",")
	if len(parts) != 2 {
		return Point{}, false
	}
	x, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil {
		return Point{}, false
	}
	y, err := strconv.Atoi(strings.TrimSpace(parts[1]))
	if err != nil {
		return Point{}, false
	}
	return Point{X: x, Y: y}, true
}
