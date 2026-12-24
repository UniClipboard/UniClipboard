package previewhost

import (
	"io"
	"os"

	"golang.org/x/sys/unix"

	"github.com/uniclipboard/unic/app/desktop/internal/desktopmodel/history"
)

func init() {
	Originals.MapOriginal = mapOriginalPNG
}

// The unlinked file keeps the reconstruction bytes available as clean,
// reclaimable pages. The content has no filesystem name while it is written.
func mapOriginalPNG(r io.Reader) ([]byte, func(), error) {
	f, err := os.CreateTemp("", "unic-preview-original-*")
	if err != nil {
		return nil, nil, nil
	}
	if err := os.Remove(f.Name()); err != nil {
		_ = f.Close()
		_ = os.Remove(f.Name())
		return nil, nil, nil
	}
	defer func() { _ = f.Close() }()
	size, err := io.CopyBuffer(struct{ io.Writer }{f}, r, make([]byte, 64<<10))
	if err != nil {
		return nil, nil, err
	}
	if size > history.StreamPreviewBytes {
		return nil, nil, history.ErrPreviewInputTooLarge
	}
	if size == 0 {
		return []byte{}, nil, nil
	}
	data, err := unix.Mmap(int(f.Fd()), 0, int(size), unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		data = make([]byte, int(size))
		_, err = f.ReadAt(data, 0)
		return data, nil, err
	}
	return data, func() { _ = unix.Munmap(data) }, nil
}
