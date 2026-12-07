package imagecapture

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"io"
)

// ValidateComplete checks the complete container structure of the new image
// formats without decoding pixels. The reader must start at byte zero.
func ValidateComplete(declared string, r io.Reader, size int64) Code {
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
	if mime != "image/gif" && mime != "image/webp" && mime != "image/heic" && mime != "image/heif" {
		return Validate(declared, r, size)
	}
	c := containerCursor{r: bufio.NewReaderSize(io.LimitReader(r, size+1), 4096), left: size}
	valid := false
	switch mime {
	case "image/gif":
		valid = validGIF(&c)
	case "image/webp":
		valid = validWebP(&c, size)
	case "image/heic", "image/heif":
		valid = validHEIF(&c, size, mime)
	}
	if !valid || !c.finished() {
		return InvalidArgument
	}
	return ""
}

type containerCursor struct {
	r    *bufio.Reader
	left int64
}

func (c *containerCursor) take(dst []byte) bool {
	if int64(len(dst)) > c.left {
		return false
	}
	if _, err := io.ReadFull(c.r, dst); err != nil {
		return false
	}
	c.left -= int64(len(dst))
	return true
}

func (c *containerCursor) skip(n int64) bool {
	if n < 0 || n > c.left {
		return false
	}
	if _, err := io.CopyN(io.Discard, c.r, n); err != nil {
		return false
	}
	c.left -= n
	return true
}

func (c *containerCursor) byte() (byte, bool) {
	var b [1]byte
	if !c.take(b[:]) {
		return 0, false
	}
	return b[0], true
}

func (c *containerCursor) finished() bool {
	if c.left != 0 {
		return false
	}
	_, err := c.r.Peek(1)
	return err == io.EOF
}

func gifSubblocks(c *containerCursor) (bool, bool) {
	hasData := false
	for {
		n, ok := c.byte()
		if !ok {
			return false, false
		}
		if n == 0 {
			return hasData, true
		}
		hasData = true
		if !c.skip(int64(n)) {
			return false, false
		}
	}
}

func validGIF(c *containerCursor) bool {
	var header [13]byte
	if !c.take(header[:]) ||
		(string(header[:6]) != "GIF87a" && string(header[:6]) != "GIF89a") ||
		binary.LittleEndian.Uint16(header[6:8]) == 0 || binary.LittleEndian.Uint16(header[8:10]) == 0 {
		return false
	}
	if header[10]&0x80 != 0 && !c.skip(int64(3<<((header[10]&7)+1))) {
		return false
	}
	hasImage := false
	for c.left > 0 {
		block, _ := c.byte()
		switch block {
		case 0x21: // extension
			if !validGIFExtension(c) {
				return false
			}
		case 0x2c: // image descriptor
			if !validGIFImage(c) {
				return false
			}
			hasImage = true
		case 0x3b: // trailer
			return hasImage && c.left == 0
		default:
			return false
		}
	}
	return false
}

func validGIFExtension(c *containerCursor) bool {
	if _, ok := c.byte(); !ok {
		return false
	}
	_, ok := gifSubblocks(c)
	return ok
}

func validGIFImage(c *containerCursor) bool {
	var descriptor [9]byte
	if !c.take(descriptor[:]) || binary.LittleEndian.Uint16(descriptor[4:6]) == 0 ||
		binary.LittleEndian.Uint16(descriptor[6:8]) == 0 {
		return false
	}
	if descriptor[8]&0x80 != 0 && !c.skip(int64(3<<((descriptor[8]&7)+1))) {
		return false
	}
	minCodeSize, ok := c.byte()
	if !ok || minCodeSize < 2 || minCodeSize > 8 {
		return false
	}
	data, complete := gifSubblocks(c)
	return complete && data
}

func validWebP(c *containerCursor, size int64) bool {
	if !validWebPRiff(c, size) {
		return false
	}
	var hasVP8X, animated, hasStill, hasAnim, hasFrame bool
	chunks := 0
	for c.left > 0 {
		var chunk [8]byte
		if !c.take(chunk[:]) {
			return false
		}
		length := int64(binary.LittleEndian.Uint32(chunk[4:8]))
		padded := length + length%2
		if padded > c.left {
			return false
		}
		kind := string(chunk[:4])
		if chunks == 0 && !webPImageKind(kind) && kind != "VP8X" {
			return false
		}
		chunks++
		switch kind {
		case "VP8X":
			var ok bool
			animated, ok = validWebPExtendedHeader(c, chunks, hasVP8X, length)
			if !ok {
				return false
			}
			hasVP8X = true
		case "VP8 ", "VP8L":
			if length == 0 || !c.skip(padded) {
				return false
			}
			hasStill = true
		case "ANIM":
			if !validWebPAnimationHeader(c, hasVP8X, animated, hasAnim, length) {
				return false
			}
			hasAnim = true
		case "ANMF":
			if !validWebPAnimationFrame(c, length, hasAnim) {
				return false
			}
			hasFrame = true
		default:
			if !c.skip(padded) {
				return false
			}
		}
	}
	return (animated && hasAnim && hasFrame) || (!animated && hasStill)
}

func validWebPRiff(c *containerCursor, size int64) bool {
	var header [12]byte
	return c.take(header[:]) && bytes.Equal(header[:4], []byte("RIFF")) &&
		bytes.Equal(header[8:], []byte("WEBP")) && int64(binary.LittleEndian.Uint32(header[4:8]))+8 == size
}

func webPImageKind(kind string) bool {
	return kind == "VP8 " || kind == "VP8L"
}

func validWebPAnimationFrame(c *containerCursor, length int64, hasAnim bool) bool {
	return hasAnim && length >= 24 && validWebPFrame(c, length) && c.skip(length%2)
}

func validWebPExtendedHeader(c *containerCursor, chunks int, hasVP8X bool, length int64) (bool, bool) {
	if chunks != 1 || hasVP8X || length != 10 {
		return false, false
	}
	return validWebPHeader(c)
}

func validWebPAnimationHeader(c *containerCursor, hasVP8X, animated, hasAnim bool, length int64) bool {
	return hasVP8X && animated && !hasAnim && length == 6 && c.skip(length)
}

func validWebPHeader(c *containerCursor) (bool, bool) {
	var flags [10]byte
	if !c.take(flags[:]) {
		return false, false
	}
	width := uint64(flags[4]) | uint64(flags[5])<<8 | uint64(flags[6])<<16
	height := uint64(flags[7]) | uint64(flags[8])<<8 | uint64(flags[9])<<16
	return flags[0]&0x02 != 0, (width+1)*(height+1) < 1<<32
}

func validWebPFrame(c *containerCursor, length int64) bool {
	if !c.skip(16) {
		return false
	}
	left := length - 16
	hasImage := false
	for left > 0 {
		var chunk [8]byte
		if left < 8 || !c.take(chunk[:]) {
			return false
		}
		n := int64(binary.LittleEndian.Uint32(chunk[4:8]))
		padded := n + n%2
		if padded > left-8 || !c.skip(padded) {
			return false
		}
		if (bytes.Equal(chunk[:4], []byte("VP8 ")) || bytes.Equal(chunk[:4], []byte("VP8L"))) && n > 0 {
			hasImage = true
		}
		left -= 8 + padded
	}
	return hasImage
}

func validHEIF(c *containerCursor, size int64, mime string) bool {
	box, payload, used, ok := bmffBox(c, size)
	if !ok || box != "ftyp" {
		return false
	}
	brand, ok := heifBrand(c, payload)
	if !ok || brand != mime {
		return false
	}
	left := size - used
	hasMeta, hasData := false, false
	for left > 0 {
		box, payload, used, ok = bmffBox(c, left)
		if !ok {
			return false
		}
		switch box {
		case "meta":
			if hasMeta {
				return false
			}
			hasMeta = true
			idat, valid := heifMeta(c, payload)
			if !valid {
				return false
			}
			hasData = hasData || idat
		case "mdat":
			hasData = hasData || payload > 0
			if !c.skip(payload) {
				return false
			}
		default:
			if !c.skip(payload) {
				return false
			}
		}
		left -= used
	}
	return hasMeta && hasData
}

func bmffBox(c *containerCursor, left int64) (string, int64, int64, bool) {
	var header [8]byte
	if left < 8 || !c.take(header[:]) {
		return "", 0, 0, false
	}
	size := int64(binary.BigEndian.Uint32(header[:4]))
	headerSize := int64(8)
	switch size {
	case 1:
		var extended [8]byte
		if left < 16 || !c.take(extended[:]) {
			return "", 0, 0, false
		}
		value := binary.BigEndian.Uint64(extended[:])
		if value > uint64(left) {
			return "", 0, 0, false
		}
		size = int64(value)
		headerSize = 16
	case 0:
		size = left
	}
	if size < headerSize || size > left {
		return "", 0, 0, false
	}
	return string(header[4:8]), size - headerSize, size, true
}

func heifBrand(c *containerCursor, payload int64) (string, bool) {
	var fields [8]byte
	if payload < 8 || (payload-8)%4 != 0 || !c.take(fields[:]) {
		return "", false
	}
	heic, generic, avif := false, false, false
	classifyHEIFBrand(string(fields[:4]), &heic, &generic, &avif)
	for i := int64(8); i < payload; i += 4 {
		var brand [4]byte
		if !c.take(brand[:]) {
			return "", false
		}
		classifyHEIFBrand(string(brand[:]), &heic, &generic, &avif)
	}
	if avif {
		return "", false
	}
	if heic {
		return "image/heic", true
	}
	if generic {
		return "image/heif", true
	}
	return "", false
}

func classifyHEIFBrand(brand string, heic, generic, avif *bool) {
	switch brand {
	case "heic", "heix", "hevc", "hevx":
		*heic = true
	case "mif1", "msf1":
		*generic = true
	case "avif", "avis":
		*avif = true
	}
}

func heifMeta(c *containerCursor, payload int64) (bool, bool) {
	if payload < 4 || !c.skip(4) {
		return false, false
	}
	left := payload - 4
	hasData := false
	for left > 0 {
		box, body, used, ok := bmffBox(c, left)
		if !ok || !c.skip(body) {
			return false, false
		}
		if box == "idat" && body > 0 {
			hasData = true
		}
		left -= used
	}
	return hasData, true
}
