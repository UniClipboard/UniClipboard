package clipboard

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"

	"github.com/disintegration/imaging"

	"github.com/uniclipboard/unic/internal/clip"
)

const (
	maxImageBytes = 8 << 20
	maxPixels     = 2_000_000
)

func (c *comparison) imageFingerprint(ctx context.Context, index int, p Part) fingerprint {
	key := fingerprint{exact: clip.ImageDigest(p.Data, p.SHA256), size: p.Size}
	if p.Size > maxImageBytes || (p.MIME != clip.PNG && p.MIME != clip.JPEG) {
		return key
	}
	data := p.Data
	if data == nil {
		data = c.source.ReadImage(ctx, index)
	}
	if int64(len(data)) == key.size && ctx.Err() == nil {
		key.pixels = pixelDigest(ctx, p.MIME, data)
	}
	return key
}

type pixelReader struct {
	ctx context.Context
	r   io.Reader
}

func (r pixelReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(p)
}

// Pixel comparison covers single-frame PNG and JPEG. PNGs carrying an
// animation or EXIF orientation still have an exact encoded fingerprint.
func pixelDigest(ctx context.Context, mime string, data []byte) digest {
	readConfig, decode := png.DecodeConfig, png.Decode
	if mime == clip.JPEG {
		if bytes.Contains(data, []byte("ICC_PROFILE\x00")) || bytes.Contains(data, []byte("MPF\x00")) {
			return digest{}
		}
		readConfig = jpeg.DecodeConfig
		decode = func(r io.Reader) (image.Image, error) { return imaging.Decode(r, imaging.AutoOrientation(true)) }
	} else if !plainPNG(data) {
		return digest{}
	}
	cfg, err := readConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPixels/cfg.Height {
		return digest{}
	}
	img, err := decode(pixelReader{ctx, bytes.NewReader(data)})
	if err != nil || ctx.Err() != nil {
		return digest{}
	}
	size := img.Bounds().Size()
	pixels := image.NewNRGBA64(image.Rectangle{Max: size})
	draw.Draw(pixels, pixels.Bounds(), img, img.Bounds().Min, draw.Src)

	var dimensions [8]byte
	binary.BigEndian.PutUint32(dimensions[:4], uint32(size.X))
	binary.BigEndian.PutUint32(dimensions[4:], uint32(size.Y))
	h := sha256.New()
	_, _ = h.Write(dimensions[:])
	_, _ = h.Write(pixels.Pix)
	var key digest
	h.Sum(key[:0])
	return key
}

func plainPNG(data []byte) bool {
	if len(data) < 8 {
		return false
	}
	for chunks := data[8:]; len(chunks) >= 12; {
		size := uint64(binary.BigEndian.Uint32(chunks[:4]))
		if size > uint64(len(chunks)-12) {
			return false
		}
		switch string(chunks[4:8]) {
		case "acTL", "eXIf", "iCCP", "cICP", "gAMA", "cHRM":
			return false
		case "IEND":
			return true
		}
		chunks = chunks[size+12:]
	}
	return false
}
