//go:build !unic_client

package builtinpreview

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"

	"github.com/klauspost/compress/zstd"

	"github.com/uniclipboard/unic/plugin"
)

const (
	// ArchiveAnnotation is the versioned Smart Preview annotation for archive files.
	ArchiveAnnotation = "archive_preview.v1"

	maxStreamArchiveBytes = 16 << 20 // fallback cap when OpenPart is not io.ReaderAt
	maxTarScanBytes       = 4 << 20  // compressed byte budget for sequential tar streams
	maxZipScanEntries     = 10000    // central directory scan cap
	maxTarScanEntries     = 500      // tar header scan cap
	maxArchiveTopEntries  = 30       // top-level entries persisted in annotation
	maxArchiveNameRunes   = 120
)

// ArchiveEntry describes one top-level file or directory inside an archive.
type ArchiveEntry struct {
	Name       string `json:"name"`
	IsDir      bool   `json:"is_dir,omitempty"`
	Size       int64  `json:"size,omitempty"`
	ChildCount int    `json:"child_count,omitempty"`
}

// ArchivePreview holds lightweight, top-level-only metadata for a compressed
// archive file without extracting any payload to disk.
type ArchivePreview struct {
	Filename          string         `json:"filename,omitempty"`
	Format            string         `json:"format"`
	TotalFiles        int            `json:"total_files,omitempty"`
	TotalDirs         int            `json:"total_dirs,omitempty"`
	CompressedBytes   int64          `json:"compressed_bytes,omitempty"`
	UncompressedBytes int64          `json:"uncompressed_bytes,omitempty"`
	Entries           []ArchiveEntry `json:"entries,omitempty"`
	Truncated         bool           `json:"truncated,omitempty"`
	FileCount         int            `json:"file_count,omitempty"`
	ArchiveCount      int            `json:"archive_count,omitempty"`
}

// Equal reports whether two ArchivePreview values carry identical metadata.
func (a ArchivePreview) Equal(o ArchivePreview) bool {
	return a.Filename == o.Filename &&
		a.Format == o.Format &&
		a.TotalFiles == o.TotalFiles &&
		a.TotalDirs == o.TotalDirs &&
		a.CompressedBytes == o.CompressedBytes &&
		a.UncompressedBytes == o.UncompressedBytes &&
		a.Truncated == o.Truncated &&
		a.FileCount == o.FileCount &&
		a.ArchiveCount == o.ArchiveCount &&
		slices.Equal(a.Entries, o.Entries)
}

// ParseArchivePreview decodes an archive_preview.v1 payload and validates it.
func ParseArchivePreview(payload []byte) (ArchivePreview, bool) {
	if len(payload) == 0 {
		return ArchivePreview{}, false
	}
	var ap ArchivePreview
	if err := json.Unmarshal(payload, &ap); err != nil {
		return ArchivePreview{}, false
	}
	if strings.TrimSpace(ap.Format) == "" {
		return ArchivePreview{}, false
	}
	return ap, true
}

// SearchTerms returns concise keywords for history search indexing.
func (a ArchivePreview) SearchTerms() string {
	var parts []string
	if a.Format != "" {
		parts = append(parts, a.Format, strings.ToLower(a.Format))
	}
	parts = append(parts, "archive", "压缩包")
	for i, e := range a.Entries {
		if i >= 16 {
			break
		}
		if e.Name != "" {
			parts = append(parts, e.Name)
		}
	}
	return strings.Join(parts, " ")
}

type archivePreviewProvider struct{}

func (archivePreviewProvider) AnnotationType() string          { return ArchiveAnnotation }
func (archivePreviewProvider) RequiredTags() []string          { return nil }
func (archivePreviewProvider) Enabled(s resolvedSettings) bool { return s.archivePreview }

func (archivePreviewProvider) Enrich(ctx context.Context, item plugin.Item, source plugin.ActionSource, _ resolvedSettings, _ bool) (providerOutput, bool, error) {
	if item.Type != "files" {
		return providerOutput{}, false, nil
	}
	parts := source.Parts()
	if len(parts) == 0 {
		return providerOutput{}, false, nil
	}

	var fileCount, archiveCount int
	firstIdx := -1
	firstFormat := ""
	for i, p := range parts {
		if !p.File {
			continue
		}
		fileCount++
		if format := archiveFormatForPart(p); format != "" {
			archiveCount++
			if firstIdx < 0 {
				firstIdx = i
				firstFormat = format
			}
		}
	}
	if firstIdx < 0 {
		return providerOutput{}, false, nil
	}

	part := parts[firstIdx]
	r, err := source.OpenPart(ctx, firstIdx)
	if err != nil {
		return providerOutput{}, false, err
	}
	defer func() { _ = r.Close() }()

	var ap ArchivePreview
	var ok bool
	switch firstFormat {
	case "ZIP":
		ap, ok = inspectZipTopLevel(r, part.Size)
	case "TAR", "TAR.GZ", "TAR.ZST":
		ap, ok = inspectTarTopLevel(r, firstFormat, part.Size)
	}
	if !ok {
		return providerOutput{}, false, nil
	}

	ap.Filename = strings.TrimSpace(part.Name)
	ap.Format = firstFormat
	ap.CompressedBytes = part.Size
	ap.FileCount = fileCount
	ap.ArchiveCount = archiveCount

	payload, err := json.Marshal(ap)
	if err != nil {
		return providerOutput{}, false, err
	}
	out := providerOutput{
		annotation: plugin.EnrichmentAnnotation{
			Type:        ArchiveAnnotation,
			PayloadJSON: payload,
		},
	}
	if terms := ap.SearchTerms(); terms != "" {
		out.searchDocs = []plugin.EnrichmentSearchDoc{{
			Kind: "archive_meta",
			Text: terms,
		}}
	}
	return out, true, nil
}

func archiveFormatForPart(p plugin.ActionPart) string {
	lower := strings.ToLower(strings.TrimSpace(p.Name))
	switch {
	case strings.HasSuffix(lower, ".tar.gz"), strings.HasSuffix(lower, ".tgz"):
		return "TAR.GZ"
	case strings.HasSuffix(lower, ".tar.zst"), strings.HasSuffix(lower, ".tzst"):
		return "TAR.ZST"
	case strings.HasSuffix(lower, ".tar"):
		return "TAR"
	case strings.HasSuffix(lower, ".zip"):
		return "ZIP"
	}
	switch strings.ToLower(strings.TrimSpace(p.MIME)) {
	case "application/zip", "application/x-zip-compressed":
		return "ZIP"
	case "application/x-tar":
		return "TAR"
	}
	return ""
}

type archiveTopAcc struct {
	entries           map[string]*ArchiveEntry
	totalFiles        int
	totalDirs         int
	uncompressedBytes int64
	truncated         bool
}

func newArchiveTopAcc() *archiveTopAcc {
	return &archiveTopAcc{entries: make(map[string]*ArchiveEntry)}
}

func (a *archiveTopAcc) add(rawPath string, isDir bool, size int64) {
	cleaned := strings.ReplaceAll(strings.TrimSpace(rawPath), "\\", "/")
	for strings.HasPrefix(cleaned, "./") || strings.HasPrefix(cleaned, "/") {
		cleaned = strings.TrimPrefix(cleaned, "./")
		cleaned = strings.TrimPrefix(cleaned, "/")
	}
	cleaned = strings.TrimSuffix(cleaned, "/")
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return
	}
	top, rest, hasSlash := strings.Cut(cleaned, "/")
	if top == "" || top == "." || top == ".." || top == "__MACOSX" {
		return
	}
	if filepath.Base(cleaned) == ".DS_Store" {
		return
	}
	top = truncateRunes(top, maxArchiveNameRunes)

	if hasSlash || isDir {
		entry, exists := a.entries[top]
		if !exists {
			entry = &ArchiveEntry{Name: top, IsDir: true}
			a.entries[top] = entry
			a.totalDirs++
		} else if !entry.IsDir {
			entry.IsDir = true
			a.totalDirs++
		}
		if hasSlash && !isDir {
			entry.ChildCount++
			if size > 0 {
				entry.Size += size
				a.uncompressedBytes += size
			}
			a.totalFiles++
		}
		return
	}

	if _, exists := a.entries[top]; !exists {
		a.entries[top] = &ArchiveEntry{Name: top, IsDir: false, Size: max(size, 0)}
	}
	a.totalFiles++
	if size > 0 {
		a.uncompressedBytes += size
	}
	_ = rest
}

func (a *archiveTopAcc) build() ArchivePreview {
	list := make([]ArchiveEntry, 0, len(a.entries))
	for _, e := range a.entries {
		list = append(list, *e)
	}
	slices.SortFunc(list, func(x, y ArchiveEntry) int {
		if x.IsDir != y.IsDir {
			if x.IsDir {
				return -1
			}
			return 1
		}
		return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
	})
	truncated := a.truncated
	if len(list) > maxArchiveTopEntries {
		list = list[:maxArchiveTopEntries]
		truncated = true
	}
	return ArchivePreview{
		TotalFiles:        a.totalFiles,
		TotalDirs:         a.totalDirs,
		UncompressedBytes: a.uncompressedBytes,
		Entries:           list,
		Truncated:         truncated,
	}
}

func openZipReader(r io.Reader, size, maxStream int64) (*zip.Reader, bool) {
	if ra, ok := r.(io.ReaderAt); ok && size > 0 {
		zr, err := zip.NewReader(ra, size)
		if err != nil {
			return nil, false
		}
		return zr, true
	}
	if size > maxStream {
		return nil, false
	}
	data, err := io.ReadAll(io.LimitReader(r, maxStream+1))
	if err != nil || int64(len(data)) > maxStream || len(data) == 0 {
		return nil, false
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, false
	}
	return zr, true
}

func inspectZipTopLevel(r io.Reader, size int64) (ArchivePreview, bool) {
	zr, ok := openZipReader(r, size, maxStreamArchiveBytes)
	if !ok {
		return ArchivePreview{}, false
	}
	acc := newArchiveTopAcc()
	for i, f := range zr.File {
		if i >= maxZipScanEntries {
			acc.truncated = true
			break
		}
		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
		var uncompressed int64
		if f.UncompressedSize64 <= uint64(1<<62) {
			uncompressed = int64(f.UncompressedSize64)
		}
		acc.add(f.Name, isDir, uncompressed)
	}
	return acc.build(), true
}

func inspectTarTopLevel(r io.Reader, format string, partSize int64) (ArchivePreview, bool) {
	lr := &io.LimitedReader{R: r, N: maxTarScanBytes}
	var stream io.Reader = lr
	var closer func()

	switch format {
	case "TAR.GZ":
		gz, err := gzip.NewReader(lr)
		if err != nil {
			return ArchivePreview{}, false
		}
		stream = gz
		closer = func() { _ = gz.Close() }
	case "TAR.ZST":
		dec, err := zstd.NewReader(lr, zstd.WithDecoderMaxMemory(8<<20))
		if err != nil {
			return ArchivePreview{}, false
		}
		stream = dec
		closer = dec.Close
	}
	if closer != nil {
		defer closer()
	}

	tr := tar.NewReader(stream)
	acc := newArchiveTopAcc()
	scanned := 0
	for {
		if scanned >= maxTarScanEntries {
			acc.truncated = true
			break
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			if scanned == 0 {
				return ArchivePreview{}, false
			}
			// Hit the compressed-byte limit mid-stream; keep partial top-level summary.
			acc.truncated = true
			break
		}
		scanned++
		if hdr.Typeflag == tar.TypeXHeader || hdr.Typeflag == tar.TypeXGlobalHeader || hdr.Typeflag == tar.TypeGNULongName {
			continue
		}
		acc.add(hdr.Name, hdr.Typeflag == tar.TypeDir, hdr.Size)
	}
	if partSize > maxTarScanBytes && lr.N == 0 {
		acc.truncated = true
	}
	if scanned == 0 {
		return ArchivePreview{}, false
	}
	return acc.build(), true
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return s[:i] + "…"
		}
		n++
	}
	return s
}
