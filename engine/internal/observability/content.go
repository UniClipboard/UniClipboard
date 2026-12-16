// Package observability derives bounded diagnostics and local audit evidence
// from Engine facts. It has no exporters or business lifecycle of its own.
package observability

import (
	"strings"

	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/audit"
)

// Content aggregates representation metadata without retaining any part.
type Content struct {
	kind         string
	hasDirectory bool
	size         int64
	files, parts int
}

// Add reports whether the diagnostic kind can no longer change.
func (c *Content) Add(file bool, mime string, size int64) bool {
	c.size += size
	c.parts++
	if file {
		c.files++
	}
	if mime == directory.ReferenceMIME || mime == directory.MIME {
		c.hasDirectory = true
	}
	if c.kind == "mixed" {
		return true
	}
	kind := "text"
	switch {
	case file || mime == directory.MIME:
		kind = "files"
	case strings.HasPrefix(mime, "image/"):
		kind = "image"
	}
	if c.kind == "" {
		c.kind = kind
	} else if c.kind != kind {
		c.kind = "mixed"
		return true
	}
	return false
}

func (c Content) Kind() string {
	if c.kind == "" {
		return "unknown"
	}
	return c.kind
}

// Directory is a local audit category only. For files, count each file
// once even when the copy has additional representations.
func (c Content) Describe(t *audit.TraceSummary) {
	t.ContentType, t.SizeBytes, t.ItemCount = c.Kind(), c.size, c.parts
	if c.hasDirectory {
		t.ContentType = "directory"
	}
	if c.files != 0 {
		t.ItemCount = c.files
	}
}
