package content

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/clip"
)

// HashParts computes the same SHA-256 digest as clip.Snapshot.Hash
// without loading disk-backed representation blobs into memory.
func HashParts(parts []*Part) string { return hashParts(parts, false) }

func hashParts(parts []*Part, observation bool) string {
	if len(parts) == 0 {
		return ""
	}
	var reps []*Part
	var files []*Part
	for _, p := range parts {
		if p.Desc.Kind == api.PartFile {
			files = append(files, p)
		} else {
			reps = append(reps, p)
		}
	}
	sort.Slice(reps, func(i, j int) bool { return reps[i].Desc.MIME < reps[j].Desc.MIME })
	sort.Slice(files, func(i, j int) bool { return files[i].Desc.Name < files[j].Desc.Name })
	h := sha256.New()
	for _, p := range reps {
		switch {
		case observation && IsImageRepresentation(p.Desc.MIME):
			_, _ = fmt.Fprintf(h, "I%d:%s:%d:%d:%d:", len(p.Desc.MIME), p.Desc.MIME, p.Desc.Size, p.PNGWidth, p.PNGHeight)
			_, _ = fmt.Fprint(h, p.PNGChunkCRCs)
		case clip.IsOriginalImage(p.Desc.MIME):
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.Desc.MIME), p.Desc.MIME, p.Desc.Size)
			digest := clip.ImageDigest(p.Data, p.SHA256)
			h.Write(digest[:])
		case p.Data != nil:
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.Desc.MIME), p.Desc.MIME, len(p.Data))
			h.Write(p.Data)
		case p.Path != "":
			_, _ = fmt.Fprintf(h, "P%d:%s:%d:", len(p.Desc.MIME), p.Desc.MIME, p.Desc.Size)
			if f, err := os.Open(p.Path); err == nil {
				_, _ = io.CopyN(h, f, p.Desc.Size)
				_ = f.Close()
			}
		default:
			_, _ = fmt.Fprintf(h, "P%d:%s:0:", len(p.Desc.MIME), p.Desc.MIME)
		}
	}
	for _, f := range files {
		_, _ = fmt.Fprintf(h, "F%d:%s:%d:", len(f.Desc.Name), f.Desc.Name, f.Desc.Size)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// ObservationKey is local. Keep the transport and storage hashes unchanged.
func ObservationKey(c *Object) string {
	if c == nil {
		return ""
	}
	h := hashParts(c.Parts, true)
	if DirectoryReference(c) {
		return h + "/copy/" + c.CopyID
	}
	if len(c.FileImagePNG) > 0 {
		return h + "/image/" + strconv.Itoa(len(c.FileImagePNG))
	}
	return h
}

// Key identifies content for de-duplication: equal content gives an
// equal key on every device. Files count by name and size only.
func Key(c *Object) string {
	if c == nil {
		return ""
	}
	h := HashParts(c.Parts)
	if DirectoryReference(c) {
		return h + "/copy/" + c.CopyID
	}
	if len(c.FileImagePNG) > 0 {
		return h + "/image/" + fmt.Sprintf("%x", sha256.Sum256(c.FileImagePNG))
	}
	return h
}
