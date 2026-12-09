// Package imagecapture chooses one explicitly offered encoded clipboard image.
// It has no OS clipboard or Engine dependency.
package imagecapture

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"strings"
)

type Code string

const (
	InvalidArgument  Code = "invalid_argument"
	LimitExceeded    Code = "limit_exceeded"
	Unsupported      Code = "unsupported"
	PermissionDenied Code = "permission_denied"
	Unavailable      Code = "unavailable"
)

// Error carries only a stable code, never clipboard bytes or source paths.
type Error struct{ Code Code }

func (e *Error) Error() string { return string(e.Code) }

type Action string

const (
	ReadEncoded      Action = "read_encoded"
	DerivedBitmapPNG Action = "derived_bitmap_png"
	Reject           Action = "reject"
	None             Action = "none"
)

type Offer struct {
	Token string
}

type Request struct {
	Offers          []Offer
	Supported       []string
	OwnerOrdered    bool
	BitmapAvailable bool
	HostMaxBytes    int64 // zero uses the representation limit
}

type Decision struct {
	Action   Action
	MIME     string
	Token    string
	Rank     int // index in Offers; -1 when no encoded offer was selected
	MaxBytes int64
	Code     Code
}

// CanonicalMIME maps a platform offer to a candidate MIME. The caller must
// validate the selected bytes before treating this candidate as authoritative.
func CanonicalMIME(token string) string {
	token = strings.ToLower(strings.TrimSpace(strings.SplitN(token, ";", 2)[0]))
	switch token {
	case "image/png", "image/x-png", "public.png":
		return "image/png"
	case "image/jpeg", "image/jpg", "image/pjpeg", "public.jpeg", "public.jpg":
		return "image/jpeg"
	case "image/tiff", "image/x-tiff", "public.tiff", "nstiffpboardtype":
		return "image/tiff"
	case "image/webp", "public.webp", "org.webmproject.webp":
		return "image/webp"
	case "image/gif", "public.gif", "com.compuserve.gif":
		return "image/gif"
	case "image/heic", "public.heic", "public.heics":
		return "image/heic"
	case "image/heif", "public.heif", "public.heifs":
		return "image/heif"
	default:
		return ""
	}
}

func maxBytes(mime string) int64 {
	if mime == "image/png" {
		return 64 << 20
	}
	if CanonicalMIME(mime) != "" {
		return 128 << 20
	}
	return 0
}

func isImageOffer(token string) bool {
	normalized := strings.ToLower(strings.TrimSpace(token))
	return CanonicalMIME(normalized) != "" || strings.HasPrefix(normalized, "image/") || normalized == "public.image"
}

// Choose selects one supported encoded representation without reading bytes.
// A rejected encoded image never becomes a bitmap-derived PNG.
func Choose(req Request) Decision {
	if req.HostMaxBytes < 0 {
		return Decision{Action: Reject, Rank: -1, Code: InvalidArgument}
	}
	supported := make([]string, 0, len(req.Supported))
	for _, format := range req.Supported {
		if mime := CanonicalMIME(format); mime != "" && !slices.Contains(supported, mime) {
			supported = append(supported, mime)
		}
	}
	selected := Decision{Action: None, Rank: -1}
	hadImage := false
	for rank, offer := range req.Offers {
		if !isImageOffer(offer.Token) {
			continue
		}
		hadImage = true
		mime := CanonicalMIME(offer.Token)
		if mime == "" || !slices.Contains(supported, mime) {
			continue
		}
		if selected.Action == ReadEncoded && (req.OwnerOrdered || selected.MIME <= mime) {
			continue
		}
		limit := maxBytes(mime)
		if req.HostMaxBytes > 0 {
			limit = min(limit, req.HostMaxBytes)
		}
		selected = Decision{Action: ReadEncoded, MIME: mime, Token: offer.Token, Rank: rank, MaxBytes: limit}
	}
	if selected.Action == ReadEncoded {
		return selected
	}
	if hadImage {
		return Decision{Action: Reject, Rank: -1, Code: Unsupported}
	}
	if req.BitmapAvailable && slices.Contains(supported, "image/png") {
		limit := maxBytes("image/png")
		if req.HostMaxBytes > 0 {
			limit = min(limit, req.HostMaxBytes)
		}
		return Decision{Action: DerivedBitmapPNG, MIME: "image/png", Rank: -1, MaxBytes: limit}
	}
	return selected
}

// Validate identifies the bounded encoded container header and checks that it
// matches a declared offer. The importer still checks the complete stream size.
func Validate(declared string, r io.Reader, size int64) Code {
	mime := CanonicalMIME(declared)
	if mime == "" {
		return Unsupported
	}
	if size > maxBytes(mime) {
		return LimitExceeded
	}
	if size <= 0 {
		return InvalidArgument
	}
	header := make([]byte, min(size, HeaderBytes))
	if _, err := io.ReadFull(r, header); err != nil {
		return InvalidArgument
	}
	actual := HeaderMIME(header, size)
	if actual == "" {
		return InvalidArgument
	}
	if actual != mime {
		return InvalidArgument
	}
	return ""
}

// HeaderBytes bounds the input needed for a supported image container check.
const HeaderBytes = 4096

// HeaderMIME identifies a supported image container from its prefix and size.
// A match says nothing about whether the remaining bytes are decodable.
func HeaderMIME(data []byte, size int64) string {
	switch {
	case len(data) >= 24 && bytes.Equal(data[:8], []byte("\x89PNG\r\n\x1a\n")) &&
		binary.BigEndian.Uint32(data[8:12]) == 13 && bytes.Equal(data[12:16], []byte("IHDR")) &&
		binary.BigEndian.Uint32(data[16:20]) > 0 && binary.BigEndian.Uint32(data[20:24]) > 0:
		return "image/png"
	case len(data) >= 4 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff && data[3] != 0x00:
		return "image/jpeg"
	case validTIFFHeader(data, size):
		return "image/tiff"
	case len(data) >= 10 && (bytes.Equal(data[:6], []byte("GIF87a")) || bytes.Equal(data[:6], []byte("GIF89a"))) &&
		binary.LittleEndian.Uint16(data[6:8]) > 0 && binary.LittleEndian.Uint16(data[8:10]) > 0:
		return "image/gif"
	case len(data) >= 20 && bytes.Equal(data[:4], []byte("RIFF")) &&
		int64(binary.LittleEndian.Uint32(data[4:8]))+8 == size && bytes.Equal(data[8:12], []byte("WEBP")) &&
		(bytes.Equal(data[12:16], []byte("VP8 ")) || bytes.Equal(data[12:16], []byte("VP8L")) || bytes.Equal(data[12:16], []byte("VP8X"))):
		return "image/webp"
	default:
		return detectHEIFHeader(data, size)
	}
}

func validTIFFHeader(data []byte, size int64) bool {
	if len(data) < 8 {
		return false
	}
	var order binary.ByteOrder
	switch string(data[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return false
	}
	switch order.Uint16(data[2:4]) {
	case 42:
		offset := order.Uint32(data[4:8])
		return offset >= 8 && int64(offset) <= size-2
	case 43:
		if len(data) < 16 || size < 24 || order.Uint16(data[4:6]) != 8 || order.Uint16(data[6:8]) != 0 {
			return false
		}
		offset := order.Uint64(data[8:16])
		return offset >= 16 && offset <= uint64(size-8)
	default:
		return false
	}
}

func detectHEIFHeader(data []byte, size int64) string {
	if len(data) < 16 || !bytes.Equal(data[4:8], []byte("ftyp")) {
		return ""
	}
	boxSize := int64(binary.BigEndian.Uint32(data[:4]))
	if boxSize < 16 || boxSize > size || boxSize > int64(len(data)) || (boxSize-16)%4 != 0 {
		return ""
	}
	major := string(data[8:12])
	if major == "avif" || major == "avis" {
		return ""
	}
	hasHEIC, hasGeneric := false, false
	brands := append([]string{major}, brandsOf(data[16:boxSize])...)
	for _, brand := range brands {
		switch brand {
		case "heic", "heix", "hevc", "hevx":
			hasHEIC = true
		case "mif1", "msf1":
			hasGeneric = true
		}
	}
	if hasHEIC {
		return "image/heic"
	}
	if hasGeneric {
		return "image/heif"
	}
	return ""
}

func brandsOf(data []byte) []string {
	brands := make([]string, 0, len(data)/4)
	for len(data) >= 4 {
		brands = append(brands, string(data[:4]))
		data = data[4:]
	}
	return brands
}
