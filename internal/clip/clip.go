// Package clip models a clipboard snapshot independently of the system
// clipboard, so the sync logic can be tested without a GUI session.
package clip

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/sourceapp"
)

// Common format names. They match mygo's transfer package (MIME types).
const (
	Text = "text/plain"
	HTML = "text/html"
	PNG  = "image/png"
	TIFF = "image/tiff"
	JPEG = "image/jpeg"
	WebP = "image/webp"
	GIF  = "image/gif"
	HEIC = "image/heic"
	HEIF = "image/heif"
)

// Part is a representation. A staged original image carries a private path,
// byte count, and SHA-256 instead of holding its complete body in memory.
type Part struct {
	Format string
	Data   []byte
	Path   string `json:"-"`
	Size   int64  `json:"-"`
	SHA256 string `json:"-"`
}

// MaxOriginalImageBytes limits the decoded transport body, not its pixels.
const MaxOriginalImageBytes = 128 << 20

func IsV2OriginalImage(format string) bool {
	switch format {
	case WebP, GIF, HEIC, HEIF:
		return true
	default:
		return false
	}
}

func IsOriginalImage(format string) bool {
	return format == TIFF || format == JPEG || IsV2OriginalImage(format)
}

func ImageDigest(data []byte, encoded string) [sha256.Size]byte {
	if encoded == "" {
		return sha256.Sum256(data)
	}
	var digest [sha256.Size]byte
	_, _ = hex.Decode(digest[:], []byte(encoded))
	return digest
}

// File is a file on the clipboard. Path is absolute and local to this device.
type File struct {
	Name      string // base name, as the sender called it
	Path      string
	Size      int64
	Directory bool
}

// WriteMarkerSize is the length of a random base32 label from crypto/rand.Text.
const WriteMarkerSize = 26

// ImageWritePrefix identifies a local CopyID containing a write marker and generation.
const ImageWritePrefix = "unic-image-write:"

// OLEFileCopy is a native observation of the Windows Shell file object.
// Only the private clipboard reader pipe carries these values. Never send
// them with content, store them in history, or use them as window handles.
type OLEFileCopy struct {
	Generation uint32
	Owner      uint32
	Object     uint32
}

// Continues reports the observed transitions of one OLE data object. A fresh
// OleSetClipboard republishes the formats, even for the same owner and paths.
func (next *OLEFileCopy) Continues(prev *OLEFileCopy) bool {
	if prev == nil || next == nil || prev.Owner == 0 {
		return false
	}
	delta := next.Generation - prev.Generation
	switch next.Owner {
	case prev.Owner:
		// OleFlushClipboard clears the live DataObject reference.
		return delta == 2 && prev.Object == prev.Owner && next.Object == 0
	case 0:
		// Owner teardown preserves the reference, or can follow an unobserved flush.
		return delta == 1 && next.Object == prev.Object || delta == 3 && prev.Object == prev.Owner && next.Object == 0
	default:
		return false
	}
}

// Snapshot is the content of the clipboard at one moment.
type Snapshot struct {
	AppleHandoff      bool                   `json:"-"` // Local pasteboard hint, never part of content or its hash.
	OLEFile           *OLEFileCopy           `json:"-"`
	SourceApplication *sourceapp.Application `json:"source_application,omitempty"`
	WriteMarker       string                 `json:",omitempty"` // native metadata only, excluded from content and transfers
	CopyID            string                 `json:",omitempty"` // local observation marker, excluded from Hash
	Parts             []Part
	Files             []File
	FileImagePNG      []byte `json:"-"` // host-local image alternative for one selected file
}

// ImageCandidate only selects optional native metadata. The Engine verifies
// actual bytes before associating a file with an image write.
func (s Snapshot) ImageCandidate() bool {
	if len(s.Files) == 1 && !s.Files[0].Directory {
		return ImageExtension(s.Files[0].Name)
	}
	for _, p := range s.Parts {
		if p.Format == PNG || IsOriginalImage(p.Format) {
			return true
		}
	}
	return false
}

func ImageExtension(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".tif", ".tiff", ".webp", ".gif", ".heic", ".heif":
		return true
	}
	return false
}

// MaxFileImageBytes bounds the optional encoded clipboard image alternative.
const MaxFileImageBytes = 16 << 20

// Empty reports whether the snapshot carries nothing.
func (s Snapshot) Empty() bool { return len(s.Parts) == 0 && len(s.Files) == 0 }

// ReleaseOriginalImages removes the staging files owned by this snapshot.
func (s Snapshot) ReleaseOriginalImages() {
	for _, part := range s.Parts {
		if IsOriginalImage(part.Format) && part.Path != "" {
			_ = os.Remove(part.Path)
		}
	}
}

// Hash identifies the content: equal content gives an equal hash on every
// device, which is how echoes are told apart from real changes. Files are
// identified by name and size, not by content, to keep polling cheap.
func (s Snapshot) Hash() string { return s.hash(false) }

func (s Snapshot) hash(observation bool) string {
	if s.Empty() {
		return ""
	}
	parts := append([]Part(nil), s.Parts...)
	sort.Slice(parts, func(i, j int) bool { return parts[i].Format < parts[j].Format })
	h := sha256.New()
	for _, p := range parts {
		if observation && (p.Format == PNG || IsOriginalImage(p.Format)) {
			size := int64(len(p.Data))
			if p.Path != "" {
				size = p.Size
			}
			_, _ = fmt.Fprintf(h, "I%d:%s:%d:", len(p.Format), p.Format, size)
			if p.Format == PNG && s.CopyID == "" {
				_, _ = fmt.Fprint(h, PNGChunkCRCs(p.Data))
			}
			continue
		}
		if IsOriginalImage(p.Format) {
			size := int64(len(p.Data))
			if p.Path != "" {
				size = p.Size
			}
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.Format), p.Format, size)
			digest := ImageDigest(p.Data, p.SHA256)
			h.Write(digest[:])
			continue
		}
		_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.Format), p.Format, len(p.Data))
		h.Write(p.Data)
	}
	files := append([]File(nil), s.Files...)
	sort.Slice(files, func(i, j int) bool { return files[i].Name < files[j].Name })
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "F%d:%s:%d:", len(f.Name), f.Name, f.Size)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Summary is a short human-readable description for logs, CLI and GUI.
func (s Snapshot) Summary() string {
	if len(s.Files) > 0 {
		if len(s.Files) == 1 {
			return "file " + s.Files[0].Name
		}
		return fmt.Sprintf("%d files", len(s.Files))
	}
	for _, p := range s.Parts {
		if p.Format == PNG || IsOriginalImage(p.Format) {
			size := int64(len(p.Data))
			if p.Path != "" {
				size = p.Size
			}
			return fmt.Sprintf("image (%d bytes)", size)
		}
	}
	for _, p := range s.Parts {
		if p.Format == Text {
			r := []rune(string(p.Data))
			if len(r) > 40 {
				return fmt.Sprintf("text %q…", string(r[:40]))
			}
			return fmt.Sprintf("text %q", string(r))
		}
	}
	if len(s.Parts) > 0 {
		return s.Parts[0].Format
	}
	return "empty"
}

// PNGChunkCRCs returns the encoder-supplied image chunk checksums from an
// in-memory PNG. Jump over each chunk body using its declared length. Never
// read or decompress its payload, recompute a CRC, or open a backing file.
// Missing or excessive metadata cannot confirm a marked rewrite.
func PNGChunkCRCs(png []byte) string {
	return PNGChunkCRCsAt(bytes.NewReader(png), int64(len(png)))
}

// PNGReadback transfers a private, immutable renderer output to a read-back
// lease. Its creator must finish writing before import and never modify it.
type PNGReadback struct{ *os.File }

// PNGChunkCRCsAt reads only headers and CRCs, including for a file-backed lease.
func PNGChunkCRCsAt(src io.ReaderAt, size int64) string {
	var header [8]byte
	if size < 8 {
		return ""
	}
	if _, err := src.ReadAt(header[:], 0); err != nil || string(header[:]) != "\x89PNG\r\n\x1a\n" {
		return ""
	}
	var crcs strings.Builder
	var crc [4]byte
	hasData := false
	offset := int64(8)
	for i := 0; i < 1024 && size-offset >= 12; i++ {
		if _, err := src.ReadAt(header[:], offset); err != nil {
			return ""
		}
		n := int64(binary.BigEndian.Uint32(header[:4]))
		if n > size-offset-12 {
			return ""
		}
		offset += 8 + n
		// Pixel indices alone cannot identify a palette or transparency edit.
		switch string(header[4:]) {
		case "IHDR", "PLTE", "tRNS", "IDAT", "cHRM", "gAMA", "iCCP", "sRGB", "cICP", "acTL", "fcTL", "fdAT":
			if _, err := src.ReadAt(crc[:], offset); err != nil {
				return ""
			}
			hasData = hasData || string(header[4:]) == "IDAT"
			crcs.Write(header[4:])
			crcs.Write(crc[:])
		case "IEND":
			if !hasData {
				return ""
			}
			return crcs.String()
		}
		offset += 4
	}
	return ""
}

// ObservationHash tracks copy actions without walking directory contents.
func (s Snapshot) ObservationHash() string {
	h := s.hash(true)
	if len(s.FileImagePNG) > 0 {
		return h + "/image/" + strconv.Itoa(len(s.FileImagePNG))
	}
	for _, f := range s.Files {
		if f.Directory {
			return h + "/copy/" + s.CopyID
		}
	}
	return h
}
