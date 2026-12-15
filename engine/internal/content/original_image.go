package content

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/imagecapture"
	"github.com/uniclipboard/unic/internal/wire"
)

func RepresentationLimit(mime string) int64 {
	if clip.IsOriginalImage(mime) {
		return clip.MaxOriginalImageBytes
	}
	return wire.MaxPartBytes
}

func IsImageRepresentation(mime string) bool {
	return mime == MimePNG || clip.IsOriginalImage(mime)
}

func (cs *Store) ensureContentDir(c *Object) *fault.Error {
	if c.Dir != "" {
		return nil
	}
	if err := os.MkdirAll(cs.inbox, 0o700); err != nil {
		return fault.New(api.CodeUnavailable, "cannot create the storage directory")
	}
	dir := filepath.Join(cs.inbox, DirPrefix+ids.Hex(8))
	if err := os.Mkdir(dir, 0o700); err != nil {
		return fault.New(api.CodeUnavailable, "cannot create the storage directory")
	}
	c.Dir = dir
	return nil
}

func (cs *Store) importOriginalImage(ctx context.Context, c *Object, id api.PartID, input api.RepresentationInput) (*Part, *fault.Error) {
	if err := cs.ensureContentDir(c); err != nil {
		return nil, err
	}
	path := filepath.Join(c.Dir, string(id))
	digest, err := cs.CopyOriginalImage(ctx, path, input)
	if err != nil {
		return nil, err
	}
	return &Part{Path: path, SHA256: digest, Desc: api.PartDescriptor{
		ID: id, Kind: api.PartRepresentation, MIME: input.MIME, Size: input.Size,
	}}, nil
}

func (cs *Store) CopyOriginalImage(ctx context.Context, path string, input api.RepresentationInput) (string, *fault.Error) {
	hash := sha256.New()
	if err := cs.CopyIn(ctx, path, io.TeeReader(input.Reader, hash), input.Size); err != nil {
		return "", err
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fault.New(api.CodeUnavailable, "cannot validate the stored image")
	}
	defer func() { _ = f.Close() }()
	if err := ValidateOriginalImage(ctx, f, input.MIME, input.Size); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func ValidateOriginalImage(ctx context.Context, r io.Reader, mime string, size int64) *fault.Error {
	image := ContextReader{ctx, r}
	switch mime {
	case MimeWebP, MimeGIF, MimeHEIC, MimeHEIF:
		code := imagecapture.ValidateComplete(mime, image, size)
		if code == "" {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return fault.Context(err)
		}
		return fault.New(api.Code(code), "invalid original image container")
	case MimeJPEG:
		if _, err := jpeg.DecodeConfig(image); err == nil {
			return nil
		}
	case MimeTIFF:
		if validTIFFHeader(image, size) {
			return nil
		}
	}
	if err := ctx.Err(); err != nil {
		return fault.Context(err)
	}
	return fault.New(api.CodeInvalidArgument, "invalid original image")
}

// validTIFFHeader checks the first directory offset without decoding any image
// data or allocating from directory entries supplied by the sender.
func validTIFFHeader(r io.Reader, size int64) bool {
	var header [16]byte
	if _, err := io.ReadFull(r, header[:8]); err != nil {
		return false
	}
	var order binary.ByteOrder
	switch string(header[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return false
	}
	switch order.Uint16(header[2:4]) {
	case 42:
		offset := order.Uint32(header[4:8])
		return offset >= 8 && int64(offset) <= size-2
	case 43:
		if size < 24 || order.Uint16(header[4:6]) != 8 || order.Uint16(header[6:8]) != 0 {
			return false
		}
		if _, err := io.ReadFull(r, header[8:]); err != nil {
			return false
		}
		offset := order.Uint64(header[8:])
		return offset >= 16 && offset <= uint64(size-8)
	default:
		return false
	}
}

func ValidOriginalImageDigest(digest string) bool {
	if len(digest) != sha256.Size*2 {
		return false
	}
	for _, c := range digest {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
