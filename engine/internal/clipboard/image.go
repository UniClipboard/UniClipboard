package clipboard

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/internal/clip"
)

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

// Only a verified native write establishes ownership. Never infer it
// from dimensions, byte counts or an extension alone.
type imageWrite struct {
	marker, mime, pngCRCs string
	size                  int64
	width, height         int
}

func bindImageWrite(marker string, c *content.Object) *imageWrite {
	var image *imageWrite
	for _, p := range c.Parts {
		d := &p.Desc
		if d.Kind == api.PartRepresentation && d.MIME == clip.Text && imagePath(p.Data) {
			continue
		}
		if image != nil || d.Size <= 0 {
			return nil
		}
		if d.Kind == api.PartFile {
			if len(c.Parts) != 1 || !clip.ImageExtension(d.Name) || d.Size > clip.MaxFileImageBytes {
				return nil
			}
		} else if !content.IsImageRepresentation(d.MIME) {
			return nil
		}
		image = &imageWrite{marker: marker, mime: d.MIME, size: d.Size, width: p.PNGWidth, height: p.PNGHeight, pngCRCs: p.PNGChunkCRCs}
		if d.Kind == api.PartFile {
			image.mime = ""
		} else if d.MIME == clip.PNG && p.PNGWidth == 0 {
			// A host can use the received lease itself as its baseline.
			// That lease did not pass through local import validation.
			image.pngCRCs = clip.PNGChunkCRCs(p.Data)
		}
	}
	return image
}

func (w *imageWrite) matches(c *content.Object) bool {
	next := bindImageWrite(w.marker, c)
	if next == nil {
		return false
	}
	if next.mime != "" && w.mime != "" && next.mime != w.mime {
		return false
	}
	if next.mime == clip.PNG && w.mime == clip.PNG {
		if next.width != 0 && w.width != 0 && (next.width != w.width || next.height != w.height) {
			return false
		}
		// A different image chunk can be an edit or a re-encode.
		// The write marker alone cannot distinguish the two.
		return w.pngCRCs != "" && next.pngCRCs == w.pngCRCs
	}
	return w.size == next.size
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
