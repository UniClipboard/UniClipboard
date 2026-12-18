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
	"path/filepath"
	"strings"

	"github.com/disintegration/imaging"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
)

const (
	maxImageBytes = 8 << 20
	maxPixels     = 2_000_000
)

func imageFingerprint(ctx context.Context, source Source, index int, p Part) fingerprint {
	key := fingerprint{exact: clip.ImageDigest(p.Data, p.SHA256), size: p.Size}
	if p.Size > maxImageBytes || (p.MIME != clip.PNG && p.MIME != clip.JPEG) {
		return key
	}
	data := p.Data
	if data == nil {
		data = source.ReadImage(ctx, index)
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

// Hosts keep the marker stable across format changes, but advance the
// native generation. Only a successful apply can establish a binding.
func imageWriteMarker(id string) string {
	value, ok := strings.CutPrefix(id, clip.ImageWritePrefix)
	if !ok {
		return ""
	}
	marker, _, ok := strings.Cut(value, ":")
	if !ok || (len(marker) != clip.WriteMarkerSize && len(marker) != 36) {
		return ""
	}
	return marker
}

// imageWrite belongs only to the current verified read-back. A marker alone
// cannot suppress edited pixels, a new caption, HTML or another attachment.
type imageWrite struct {
	marker string
	image  fingerprint
}

func bindImageWrite(ctx context.Context, marker string, source Source) *imageWrite {
	key, ok := markedImage(ctx, source)
	if !ok {
		return nil
	}
	return &imageWrite{marker: marker, image: key}
}

func (w *imageWrite) matches(ctx context.Context, source Source) bool {
	key, ok := markedImage(ctx, source)
	return ok && w.image.matches(key)
}

func markedImage(ctx context.Context, source Source) (fingerprint, bool) {
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	_, count, _ := source.Summary()
	index := -1
	var imagePart Part
	for i := range count {
		p := source.Part(i)
		switch {
		case p.RegularFile && count == 1 && p.Size > 0 && p.Size <= maxFileBytes:
			p.Data = source.ReadImage(ctx, i)
			if int64(len(p.Data)) != p.Size {
				return fingerprint{}, false
			}
			p.MIME = imagecapture.HeaderMIME(p.Data, p.Size)
			if p.MIME == "" {
				return fingerprint{}, false
			}
			p.SHA256 = ""
		case !p.RegularFile && (p.MIME == clip.PNG || clip.IsOriginalImage(p.MIME)):
			if index >= 0 || (len(p.Data) == 0 && p.SHA256 == "") {
				return fingerprint{}, false
			}
		case !p.RegularFile && p.MIME == clip.Text && imagePath(p.Data):
			continue
		default:
			return fingerprint{}, false
		}
		index, imagePart = i, p
	}
	if index < 0 || ctx.Err() != nil {
		return fingerprint{}, false
	}
	key := imageFingerprint(ctx, source, index, imagePart)
	return key, ctx.Err() == nil
}

// An auxiliary path must be a single absolute image path. Never open it.
func imagePath(data []byte) bool {
	if len(data) == 0 || len(data) > 4096 || bytes.ContainsAny(data, "\x00\r\n") {
		return false
	}
	path := string(data)
	if !filepath.IsAbs(path) {
		return false
	}
	return clip.ImageExtension(path)
}
