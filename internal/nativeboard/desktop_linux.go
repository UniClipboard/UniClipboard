package nativeboard

import (
	"context"
	"time"

	"golang.design/x/clipboard"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/waylandwire"
)

const desktopReadTimeout = 10 * time.Second

func (*Board) writeParts(ctx context.Context, s clip.Snapshot) error {
	return writeAllParts(ctx, s)
}

var desktopFormats = []desktopFormat{
	{mime: clip.Text, format: clipboard.FmtText},
	{mime: clip.HTML, format: clipboard.Register(clip.HTML)},
	{mime: clip.PNG, format: clipboard.FmtImage},
}

// The shared desktop format path is not used for Wayland image reads.
func desktopImageFormats() []string { return []string{clip.PNG, clip.JPEG, clip.TIFF} }

func readNativeDesktopImage(ctx context.Context) (*clip.Part, bool, error) {
	image, err := waylandwire.ReadImage(ctx, []string{
		clip.PNG, clip.JPEG, clip.TIFF, clip.WebP, clip.GIF, clip.HEIC, clip.HEIF,
	}, 0)
	if err != nil {
		return nil, true, err
	}
	if image.MIME == "" {
		return nil, true, nil
	}
	return &clip.Part{Format: image.MIME, Data: image.Data}, true, nil
}

// The Wayland backend maps FmtImage only to an explicitly offered image/png
// MIME and returns the owner's bytes without an encoding conversion.
func desktopEncodedOffer(format clipboard.Format) string { return format.MIME() }

func desktopBitmapAvailable([]clipboard.Format) bool { return false }

// Wayland image reads must enter readNativeDesktopImage before the shared
// format path. Never use the dependency's unbounded receive as a fallback.
func desktopReadImage(_ context.Context, _ clipboard.Format, _ int64) ([]byte, error) {
	return nil, &imagecapture.Error{Code: imagecapture.Unsupported}
}

func New() (*Board, error) {
	if waylandClipboardAvailable() && clipboard.Init() == nil {
		return &Board{verifiedImageRead: true}, nil
	}
	x11, err := openX11Clipboard()
	if err != nil {
		return nil, ErrDesktopClipboardUnsupported
	}
	x11.conn.Close()
	return &Board{read: readX11Clipboard, write: writeX11Clipboard, verifiedImageRead: true}, nil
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

// TrackClipboardSelections binds polling to Wayland selection events for the
// lifetime of the daemon adapter. X11 continues to compare full snapshots.
func (b *Board) TrackClipboardSelections() func() {
	if b.read != nil {
		return func() {}
	}
	selection := waylandwire.NewSelection(waylandwire.SocketPath())
	b.generation = selection.Generation
	return selection.Close
}

func (b *Board) ClipboardGeneration() string {
	if b.generation == nil {
		return ""
	}
	generation, _ := b.generation()
	return generation
}

type fileClipboard struct{}

func readWriteMarker(ctx context.Context) []byte {
	return waylandwire.ReadMarker(ctx, writeMarkerFormat, clip.WriteMarkerSize)
}

func readOLEFileCopy(context.Context, uint64) *clip.OLEFileCopy { return nil }

func (*fileClipboard) readFiles(ctx context.Context, _ uint64) ([]string, error) {
	return clipboard.ReadFiles(ctx)
}

func (*fileClipboard) writeFiles(ctx context.Context, paths []string, opts ...clipboard.Option) error {
	_, err := clipboard.WriteFiles(ctx, paths, opts...)
	return err
}
