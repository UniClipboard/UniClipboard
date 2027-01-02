package nativeboard

import "github.com/uniclipboard/unic/internal/clip"

// Board uses only the local X11 selection on FreeBSD.
type Board struct{}

func New() (*Board, error) {
	x11, err := openX11Clipboard()
	if err != nil {
		return nil, ErrDesktopClipboardUnsupported
	}
	x11.conn.Close()
	return &Board{}, nil
}

func (*Board) Read() (clip.Snapshot, error)    { return readX11Clipboard() }
func (*Board) Write(s clip.Snapshot) error     { return writeX11Clipboard(s) }
func (*Board) SupportsOriginalImageRead() bool { return true }
