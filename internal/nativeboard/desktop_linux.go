package nativeboard

import (
	"context"

	"golang.design/x/clipboard"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/waylandwire"
)

var desktopFormats = []desktopFormat{
	{mime: clip.Text, format: clipboard.FmtText},
	{mime: clip.HTML, format: clipboard.Register(clip.HTML)},
	{mime: clip.PNG, format: clipboard.FmtImage},
}

// The Wayland clipboard dependency reads the entire offered pipe before its
// caller can enforce a bound. Keep the accepted set at its prior limit.
func desktopImageFormats() []string { return []string{clip.PNG, clip.JPEG, clip.TIFF} }

// The Wayland backend maps FmtImage only to an explicitly offered image/png
// MIME and returns the owner's bytes without an encoding conversion.
func desktopEncodedOffer(format clipboard.Format) string { return format.MIME() }

func desktopBitmapAvailable([]clipboard.Format) bool { return false }

// The dependency currently reads the complete Wayland pipe before this caller
// can enforce the representation limit. Preserve the working image route.
func desktopReadImage(ctx context.Context, format clipboard.Format, _ int64) ([]byte, error) {
	return clipboard.Read(ctx, format)
}

func New() (*Board, error) {
	if waylandClipboardAvailable() && clipboard.Init() == nil {
		return &Board{}, nil
	}
	x11, err := openX11Clipboard()
	if err != nil {
		return nil, ErrDesktopClipboardUnsupported
	}
	x11.conn.Close()
	return &Board{read: readX11Clipboard, write: writeX11Clipboard}, nil
}

func waylandClipboardAvailable() bool {
	path := waylandwire.SocketPath()
	if path == "" {
		return false
	}
	conn, err := waylandwire.Dial(path)
	if err != nil {
		return false
	}
	defer conn.Close()
	globals, err := conn.DiscoverGlobals()
	if err != nil || globals["wl_seat"].Version == 0 {
		return false
	}
	return globals["ext_data_control_manager_v1"].Version >= 1 || globals["zwlr_data_control_manager_v1"].Version >= 2
}

// X11 owners can publish new content from the same window, and the Wayland
// backend does not expose a selection serial. Use the full observation there.
func (*Board) ClipboardGeneration() string { return "" }
