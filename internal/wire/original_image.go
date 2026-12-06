package wire

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"sync"

	"github.com/klauspost/compress/zstd"

	"github.com/uniclipboard/unic/internal/clip"
)

const (
	originalImageWindow    = 512 << 10
	maxPackedImageOverhead = 1 << 20
)

var imagePackSlot = make(chan struct{}, 1)

type imageReader struct {
	ctx context.Context
	io.Reader
}

func (r imageReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

type packedImage struct {
	*os.File
	path string
	once sync.Once
}

func (p *packedImage) Close() error {
	var err error
	p.once.Do(func() {
		err = p.File.Close()
		if p.path != "" {
			err = errors.Join(err, os.Remove(p.path))
		}
		<-imagePackSlot
	})
	return err
}

// PackTIFF spools a zstd frame so that its exact wire length is known before
// publishing the header. The returned reader owns the private temporary file.
func PackTIFF(ctx context.Context, tempDir string, r io.Reader, size int64) (io.ReadCloser, int64, error) {
	select {
	case imagePackSlot <- struct{}{}:
	case <-ctx.Done():
		return nil, 0, ctx.Err()
	}
	if size <= 0 || size > clip.MaxOriginalImageBytes {
		<-imagePackSlot
		return nil, 0, errors.New("wire: invalid TIFF size")
	}
	f, err := os.CreateTemp(tempDir, "unic-packed-image-")
	if err != nil {
		<-imagePackSlot
		return nil, 0, err
	}
	packed := &packedImage{File: f}
	if err := os.Remove(f.Name()); err != nil {
		packed.path = f.Name()
	}
	ok := false
	defer func() {
		if !ok {
			_ = packed.Close()
		}
	}()
	z, err := zstd.NewWriter(f, zstd.WithWindowSize(originalImageWindow),
		zstd.WithEncoderLevel(zstd.SpeedFastest), zstd.WithEncoderConcurrency(1))
	if err != nil {
		return nil, 0, err
	}
	z.ResetContentSize(f, size)
	_, copyErr := io.CopyN(z, imageReader{ctx, r}, size)
	if err := errors.Join(copyErr, z.Close()); err != nil {
		return nil, 0, err
	}
	n, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, 0, err
	}
	if n <= 0 || n > size+maxPackedImageOverhead {
		return nil, 0, errors.New("wire: packed TIFF exceeds the wire limit")
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, err
	}
	ok = true
	return packed, n, nil
}

// DecodeBody wraps a single, already length-limited body. Callers must also
// bound the bytes emitted by the decoder to the declared original size.
func DecodeBody(meta PartMeta, r io.Reader) (io.ReadCloser, error) {
	if meta.PackedSize == 0 {
		return io.NopCloser(r), nil
	}
	decoder, err := zstd.NewReader(r, zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxWindow(originalImageWindow),
		zstd.WithDecoderMaxMemory(2*originalImageWindow))
	if err != nil {
		return nil, err
	}
	return decoder.IOReadCloser(), nil
}

// ReadOriginalImage consumes one framed image body from the wire.
func ReadOriginalImage(dir string, meta PartMeta, r io.Reader) (clip.Part, error) {
	raw := &io.LimitedReader{R: r, N: meta.BodySize()}
	body, err := DecodeBody(meta, raw)
	if err != nil {
		return clip.Part{}, err
	}
	defer func() { _ = body.Close() }()
	part, err := StageOriginalImage(dir, meta.Name, meta.Size, body)
	if err == nil && raw.N != 0 {
		_ = os.Remove(part.Path)
		return clip.Part{}, io.ErrUnexpectedEOF
	}
	return part, err
}

// StageOriginalImage writes a representation to the caller's private receive
// directory and hashes its original bytes using only bounded buffers.
func StageOriginalImage(dir, mime string, size int64, r io.Reader) (clip.Part, error) {
	if !clip.IsOriginalImage(mime) || size <= 0 || size > clip.MaxOriginalImageBytes {
		return clip.Part{}, errors.New("wire: invalid original image size")
	}
	f, err := os.CreateTemp(dir, "image-")
	if err != nil {
		return clip.Part{}, err
	}
	h := sha256.New()
	written, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(r, size+1))
	if err := errors.Join(copyErr, f.Close()); err != nil {
		_ = os.Remove(f.Name())
		return clip.Part{}, err
	}
	if written != size {
		_ = os.Remove(f.Name())
		return clip.Part{}, errors.New("wire: original image size mismatch")
	}
	return clip.Part{Format: mime, Path: f.Name(), Size: size, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
}
