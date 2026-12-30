package mobile

import (
	"context"
	"crypto/rand"
	"errors"
	"image"
	_ "image/jpeg"
	"image/png"
	"io"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/uniclipboard/unic/engine"
	engineapi "github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/internal/imagepreview"
	"github.com/uniclipboard/unic/internal/wire"
)

const (
	previewMaxFiles      = 120
	previewMaxBytes      = 100 << 20
	filePreviewMaxBytes  = 32 << 20
	filePreviewMaxPixels = 16_000_000
	imagePreviewStage    = ".image-preview-"
	exportMaxAge         = 24 * time.Hour
)

// ListKeyboardHistory keeps independent windows for regular items and image
// files. Ordinary files must not displace text or images in the keyboard.
func (m *Engine) ListKeyboardHistory(limit int, pinned bool) (string, error) {
	var tags []string
	if pinned {
		tags = []string{"pinned"}
	}
	if limit == 0 {
		limit = 50
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	files, err := m.e.SearchHistory(ctx, engineapi.HistorySearchRequest{
		Limit: limit,
		Query: engineapi.HistorySearchQuery{
			Types:      []engineapi.HistorySearchType{"files"},
			Extensions: []string{"png", "jpg", "jpeg"},
			Tags:       tags,
		},
	})
	if err == nil && len(files.Hits) > 0 {
		if page, ok := m.keyboardCandidates(ctx, tags, limit, files); ok {
			return marshalJSON(page)
		}
	}
	// Keep text and images available if search is busy or the revision changed.
	page, err := m.e.ListHistory(context.Background(), engineapi.ListHistoryRequest{
		Limit: limit,
		Filter: engineapi.HistoryFilter{
			Kinds: []engineapi.HistoryKind{engineapi.HistoryText, engineapi.HistoryImage},
			Tags:  tags,
		},
	})
	if err != nil {
		return "", wrapErr(err)
	}
	page.NextCursor = ""
	return marshalJSON(page)
}

// Read mixed items in Engine order. Wall times can tie or go backwards.
// A search hit may expire without a revision change. Include it only if the
// mixed listing still contains that particular file.
func (m *Engine) keyboardCandidates(ctx context.Context, tags []string, limit int, files engineapi.HistorySearchPage) (engineapi.HistoryPage, bool) {
	images := make(map[engineapi.HistoryID]bool, len(files.Hits))
	for _, hit := range files.Hits {
		item := hit.Item
		if len(item.Parts) == 1 && item.Parts[0].Kind == engineapi.PartFile && item.Parts[0].Available &&
			item.Parts[0].Size <= filePreviewMaxBytes {
			images[item.ID] = true
		}
	}
	if len(images) == 0 {
		return engineapi.HistoryPage{}, false
	}
	req := engineapi.ListHistoryRequest{
		Limit: min(200, limit+len(files.Hits)),
		Filter: engineapi.HistoryFilter{
			Kinds: []engineapi.HistoryKind{engineapi.HistoryText, engineapi.HistoryImage, engineapi.HistoryFiles},
			Tags:  tags,
		},
	}
	result := engineapi.HistoryPage{HistoryRevision: files.HistoryRevision}
	for ctx.Err() == nil {
		page, err := m.e.ListHistory(ctx, req)
		if err != nil || page.HistoryRevision != files.HistoryRevision {
			break
		}
		for _, item := range page.Items {
			if item.Kind == engineapi.HistoryFiles {
				if !images[item.ID] {
					continue
				}
				delete(images, item.ID)
				if len(item.Parts) == 1 && item.Parts[0].Available {
					result.Items = append(result.Items, item)
				}
			} else if limit > 0 {
				limit--
				result.Items = append(result.Items, item)
			}
			if limit == 0 && len(images) == 0 {
				return result, true
			}
		}
		if page.NextCursor == "" {
			return result, true
		}
		req.Cursor = page.NextCursor
	}
	return engineapi.HistoryPage{}, false
}

func (m *Engine) GetFileCacheState() (string, error) {
	state, err := m.e.GetFileCacheState(context.Background())
	if err != nil {
		return "", wrapErr(err)
	}
	return marshalJSON(map[string]int64{
		"stored_bytes": state.StoredBytes, "reserved_bytes": state.ReservedBytes,
	})
}

func (m *Engine) HistoryFileMetadata(historyID string) (string, error) {
	ctx := context.Background()
	handle, err := m.e.RetainHistoryContent(ctx, engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	defer m.e.ReleaseContent(ctx, handle.LeaseID)
	var files []engineapi.PartDescriptor
	for _, part := range handle.Content.Parts {
		if part.Kind == engineapi.PartFile {
			files = append(files, part)
		}
	}
	return marshalJSON(files)
}

type mobileFolderEntry struct {
	Path      string `json:"path"`
	Directory bool   `json:"directory"`
	Size      int64  `json:"size"`
}

func (m *Engine) ListHistoryFolder(historyID string, limit int) (string, error) {
	ctx := context.Background()
	id := engineapi.HistoryID(historyID)
	limit = min(max(limit, 1), 200)
	item, err := m.e.GetItem(ctx, id)
	if err != nil {
		return "", wrapErr(err)
	}
	entries := []mobileFolderEntry{}
	truncated := false
	switch item.Kind {
	case engineapi.HistoryDirectoryReference:
		children, more, err := m.e.ListHistoryFolder(ctx, id, limit)
		if err != nil {
			return "", wrapErr(err)
		}
		truncated = more
		for _, child := range children {
			entries = append(entries, mobileFolderEntry{child.Name, child.Directory, child.Size})
		}
	case engineapi.HistoryDirectory:
		handle, err := m.e.RetainHistoryContent(ctx, id)
		if err != nil {
			return "", wrapErr(err)
		}
		defer m.e.ReleaseContent(ctx, handle.LeaseID)
		for _, part := range handle.Content.Parts {
			if part.MIME != directory.MIME {
				continue
			}
			reader, err := m.e.ReadContent(ctx, handle.LeaseID, part.ID)
			if err != nil {
				return "", wrapErr(err)
			}
			defer reader.Close()
			data, err := io.ReadAll(io.LimitReader(reader, directory.MaxManifest+1))
			if err != nil {
				return "", wrapErr(err)
			}
			var sizes []int64
			for _, file := range handle.Content.Parts {
				if file.Kind == engineapi.PartFile {
					sizes = append(sizes, file.Size)
				}
			}
			manifest, err := directory.Decode(data, sizes)
			if err != nil {
				return "", wrapErr(err)
			}
			for _, entry := range manifest.Entries {
				if len(entries) == limit {
					truncated = true
					break
				}
				path := manifest.Roots[entry.Root].Name
				if entry.Path != "" {
					path += "/" + entry.Path
				}
				entries = append(entries, mobileFolderEntry{path, entry.Directory, entry.Size})
			}
			break
		}
	default:
		return "", wrapErr(&engine.Error{Code: engineapi.CodeInvalidArgument, Message: "not a directory record"})
	}
	return marshalJSON(map[string]any{"entries": entries, "truncated": truncated})
}

type mobileExportFile struct {
	Path string `json:"path"`
	Name string `json:"name"`
	MIME string `json:"mime"`
}

func exportExtension(mediaType string) string {
	switch mediaType {
	case "image/jpeg":
		return ".jpg"
	case "image/png":
		return ".png"
	case "image/heic", "image/heif", "image/gif", "image/webp", "image/avif", "image/tiff", "image/bmp":
		return "." + strings.TrimPrefix(mediaType, "image/")
	}
	if extensions, _ := mime.ExtensionsByType(mediaType); len(extensions) != 0 {
		return extensions[0]
	}
	return ".bin"
}

type exportMode uint8

const (
	shareCopy exportMode = iota
	saveByDescriptor
	saveByURL
)

// The picker can outlive the foreground Engine. Only a new app process may
// age out a URL still owned by a picker or Photos in this process.
var pickerSavePrefix = "save-" + rand.Text() + "-"

func (mode exportMode) prefix() string {
	switch mode {
	case saveByURL:
		return pickerSavePrefix
	case saveByDescriptor:
		return "save-"
	default:
		return "share-"
	}
}

// StageHistoryExport writes the original parts to a private, short-lived staging directory.
func (m *Engine) StageHistoryExport(historyID string, imagesOnly bool) (string, error) {
	return m.stageHistoryExport(historyID, imagesOnly, shareCopy)
}

// PrepareHistorySave returns native-only read inputs. When lease_id is set
// the host must release it after opening the inputs or finishing the save.
// Only directory belongs to the host for cleanup. Never share these paths.
func (m *Engine) PrepareHistorySave(historyID string) (string, error) {
	mode := saveByDescriptor
	if defaultMobileDeviceOS() == "ios" {
		mode = saveByURL
	}
	return m.stageHistoryExport(historyID, false, mode)
}

// Only mobile inbox references can be opened directly by the native picker.
// FileReference verifies the size and version while the lease pins the file.
func (m *Engine) receivedSavePath(ctx context.Context, lease engineapi.LeaseID, part engineapi.PartID) (string, error) {
	ref, err := m.e.FileReference(ctx, lease, part)
	if err != nil {
		return "", wrapErr(err)
	}
	name, ok := strings.CutPrefix(ref, mobileReceivedRef)
	if !ok {
		return "", nil
	}
	file, ok := m.files.received(name).(mobileReceivedFile)
	if !ok {
		return "", wrapErr(errMobileFileUnavailable)
	}
	return file.Path, nil
}

func exportName(part engineapi.PartDescriptor, isImage bool) string {
	if part.Name == "" {
		return "Unic" + exportExtension(part.MIME)
	}
	name := wire.SafeName(part.Name)
	if isImage && filepath.Ext(name) == "" {
		name += exportExtension(part.MIME)
	}
	return name
}

func (m *Engine) stageExportPart(lease engineapi.LeaseID, part engineapi.PartDescriptor, mode exportMode, dir, name string) (string, bool, error) {
	var source string
	if mode != shareCopy && part.Referenced {
		path, err := m.receivedSavePath(context.Background(), lease, part.ID)
		if err != nil {
			return "", false, err
		}
		if path != "" && mode == saveByDescriptor {
			return path, true, nil
		}
		source = path
	}
	partDir, err := os.MkdirTemp(dir, "part-")
	if err != nil {
		return "", false, wrapErr(err)
	}
	path := filepath.Join(partDir, name)
	if source != "" {
		// iOS opens the URL asynchronously, possibly after background shutdown
		// has dropped the lease. Give it a stable name for the same bytes.
		if err := os.Link(source, path); err != nil {
			return "", false, wrapErr(errMobileFileUnavailable)
		}
		return path, true, nil
	}
	_, err = m.ExportPartToFile(string(lease), string(part.ID), path)
	return path, false, err
}

func (m *Engine) stageHistoryExport(historyID string, imagesOnly bool, mode exportMode) (string, error) {
	ctx := context.Background()
	handle, err := m.e.RetainHistoryContent(ctx, engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	var direct, keep bool
	defer func() {
		if !direct || !keep {
			_ = m.e.ReleaseContent(ctx, handle.LeaseID)
		}
	}()
	root := filepath.Join(m.cacheDir, "exports")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", wrapErr(err)
	}
	pruneExpiredExports(root)
	dir, err := os.MkdirTemp(root, mode.prefix())
	if err != nil {
		return "", wrapErr(err)
	}
	defer func() {
		if !keep {
			_ = os.RemoveAll(dir)
		}
	}()
	var files []mobileExportFile
	for _, part := range handle.Content.Parts {
		isImage := strings.HasPrefix(part.MIME, "image/")
		if !isImage && (imagesOnly || part.Kind != engineapi.PartFile) {
			continue
		}
		name := exportName(part, isImage)
		path, pinned, err := m.stageExportPart(handle.LeaseID, part, mode, dir, name)
		if err != nil {
			return "", err
		}
		direct = direct || pinned
		files = append(files, mobileExportFile{path, name, part.MIME})
	}
	if len(files) == 0 {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "no exportable files"})
	}
	result := map[string]any{"directory": dir, "files": files}
	if direct {
		result["lease_id"] = string(handle.LeaseID)
	}
	out, err := marshalJSON(result)
	keep = err == nil
	return out, err
}

func pruneExpiredExports(root string) {
	_ = pruneExports(root, false)
}

func pruneExports(root string, startup bool) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	var failures []error
	if err != nil {
		failures = append(failures, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		abandonedSave := startup && strings.HasPrefix(name, "save-") && !strings.HasPrefix(name, pickerSavePrefix)
		if !abandonedSave && !strings.HasPrefix(name, "share-") && !strings.HasPrefix(name, "diagnostics-") {
			continue
		}
		info, err := entry.Info()
		if err == nil && time.Since(info.ModTime()) > exportMaxAge {
			err = os.RemoveAll(filepath.Join(root, name))
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// ImagePreviewEncoder renders a bounded PNG from a host-local HEIF file. It
// writes the complete thumbnail to destinationPath before returning.
type ImagePreviewEncoder interface {
	EncodeImagePreview(sourcePath, destinationPath string, maxEdge int) error
}

func (m *Engine) ExportHistoryImagePreview(historyID string) (string, error) {
	return m.ExportHistoryImagePreviewWithEncoder(historyID, nil)
}

func (m *Engine) ExportHistoryImagePreviewWithEncoder(historyID string, encoder ImagePreviewEncoder) (string, error) {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	ctx := context.Background()
	handle, err := m.e.RetainHistoryContent(ctx, engineapi.HistoryID(historyID))
	if err != nil {
		return "", wrapErr(err)
	}
	defer func() { _ = m.e.ReleaseContent(ctx, handle.LeaseID) }()
	for _, part := range handle.Content.Parts {
		previewMIME := part.MIME
		isFile := part.Kind == engineapi.PartFile
		if isFile {
			if len(handle.Content.Parts) != 1 {
				continue
			}
			ext := strings.ToLower(filepath.Ext(part.Name))
			switch {
			case ext == ".heic", ext == ".heif", part.MIME == "image/heic", part.MIME == "image/heif":
				if encoder == nil {
					return "", wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "HEIF preview is unavailable"})
				}
				return m.exportImageThumbnail(ctx, historyID, handle.LeaseID, part, filePreviewMaxBytes, encoder.EncodeImagePreview)
			case ext == ".png":
				previewMIME = "image/png"
			case ext == ".jpg", ext == ".jpeg":
				previewMIME = "image/jpeg"
			default:
				continue
			}
		} else if !strings.HasPrefix(previewMIME, "image/") {
			continue
		}
		if previewMIME == engine.MimeTIFF && part.Kind == engineapi.PartRepresentation {
			decodeCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			result, err := m.exportImageThumbnail(decodeCtx, historyID, handle.LeaseID, part, imagepreview.MaxSourceBytes,
				func(source, destination string, edge int) error {
					return renderTIFFThumbnail(decodeCtx, source, destination, edge)
				})
			cancel()
			return result, err
		}
		if part.Size > previewMaxBytes || (isFile && part.Size > filePreviewMaxBytes) {
			return "", wrapErr(&engine.Error{Code: engineapi.CodeLimitExceeded, Message: "image exceeds preview cache size"})
		}
		dir := filepath.Join(m.cacheDir, "previews")
		path := filepath.Join(dir, historyID+exportExtension(previewMIME))
		if info, err := os.Stat(path); err != nil || info.Size() != part.Size {
			if err := m.prunePreviews(1, part.Size, false); err != nil {
				return "", wrapErr(err)
			}
			if _, err := m.ExportPartToFile(string(handle.LeaseID), string(part.ID), path); err != nil {
				return "", err
			}
		}
		if isFile && !validFileImagePreview(path, previewMIME, filePreviewMaxPixels) {
			_ = os.Remove(path)
			return "", wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "invalid image file preview"})
		}
		now := time.Now()
		_ = os.Chtimes(path, now, now)
		part.MIME = previewMIME
		return marshalJSON(map[string]any{"part": part, "path": path})
	}
	return "", wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "no image part"})
}

func (m *Engine) exportImageThumbnail(ctx context.Context, historyID string, leaseID engineapi.LeaseID, part engineapi.PartDescriptor, sourceLimit int64, encode func(string, string, int) error) (string, error) {
	if part.Size > sourceLimit {
		return "", wrapErr(&engine.Error{Code: engineapi.CodeLimitExceeded, Message: "image exceeds preview cache size"})
	}

	dir := filepath.Join(m.cacheDir, "previews")
	path := filepath.Join(dir, historyID+".png")
	size := pngThumbnailBytes(path)
	if size == 0 {
		var err error
		size, err = m.renderImageThumbnail(ctx, dir, path, leaseID, part, encode)
		if err != nil {
			return "", err
		}
	}
	now := time.Now()
	_ = os.Chtimes(path, now, now)
	part.MIME = engine.MimePNG
	part.Size = size
	return marshalJSON(map[string]any{"part": part, "path": path})
}

func (m *Engine) renderImageThumbnail(ctx context.Context, dir, path string, leaseID engineapi.LeaseID, part engineapi.PartDescriptor, encode func(string, string, int) error) (int64, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return 0, wrapErr(err)
	}
	stage, err := os.MkdirTemp(dir, imagePreviewStage)
	if err != nil {
		return 0, wrapErr(err)
	}
	defer func() { _ = os.RemoveAll(stage) }()

	source, err := m.e.LocalFilePath(ctx, leaseID, part.ID)
	if err != nil {
		ext := ".heif"
		if part.Kind == engineapi.PartRepresentation {
			ext = exportExtension(part.MIME)
		}
		source = filepath.Join(stage, "source"+ext)
		if _, err := m.ExportPartToFile(string(leaseID), string(part.ID), source); err != nil {
			return 0, err
		}
	}
	thumbnail := filepath.Join(stage, "thumbnail.png")
	if err := encode(source, thumbnail, imagepreview.MaxEdge); err != nil {
		return 0, wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "could not decode image preview"})
	}
	size := pngThumbnailBytes(thumbnail)
	if size == 0 {
		return 0, wrapErr(&engine.Error{Code: engineapi.CodeUnsupported, Message: "invalid image preview thumbnail"})
	}
	if err := m.prunePreviews(1, size, false); err != nil {
		return 0, wrapErr(err)
	}
	if err := os.Rename(thumbnail, path); err != nil {
		return 0, wrapErr(err)
	}
	return size, nil
}

func renderTIFFThumbnail(ctx context.Context, source, destination string, edge int) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer func() { _ = input.Close() }()
	preview, _, err := imagepreview.Decode(ctx, input, engine.MimeTIFF, edge)
	if err != nil {
		return err
	}
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	encoder := png.Encoder{CompressionLevel: png.BestSpeed}
	return errors.Join(encoder.Encode(output, preview), output.Close())
}

func pngThumbnailBytes(path string) int64 {
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > filePreviewMaxBytes ||
		!validFileImagePreview(path, engine.MimePNG, imagepreview.MaxEdge) {
		return 0
	}
	return info.Size()
}

func validFileImagePreview(path, previewMIME string, maxEdge int) bool {
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	config, format, err := image.DecodeConfig(file)
	_ = file.Close()
	return err == nil && "image/"+format == previewMIME &&
		config.Width > 0 && config.Height > 0 && max(config.Width, config.Height) <= maxEdge &&
		config.Width <= filePreviewMaxPixels/config.Height
}

// ReconcileHistoryPreviews removes orphaned previews and stale export staging.
func (m *Engine) ReconcileHistoryPreviews() error {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	pruneExpiredExports(filepath.Join(m.cacheDir, "exports"))
	return wrapErr(m.prunePreviews(0, 0, true))
}

func (m *Engine) ClearHistoryPreviews() error {
	m.previewMu.Lock()
	defer m.previewMu.Unlock()
	var inboxErr error
	if m.collectInbox != nil {
		inboxErr = m.collectInbox()
	}
	exportErr := pruneExports(filepath.Join(m.cacheDir, "exports"), false)
	previewErr := os.RemoveAll(filepath.Join(m.cacheDir, "previews"))
	return wrapErr(errors.Join(inboxErr, exportErr, previewErr))
}

func (m *Engine) prunePreviews(reserved int, bytes int64, reconcile bool) error {
	dir := filepath.Join(m.cacheDir, "previews")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var files []os.FileInfo
	for _, entry := range entries {
		if reconcile && entry.IsDir() && (strings.HasPrefix(entry.Name(), imagePreviewStage) || strings.HasPrefix(entry.Name(), ".heif-preview-")) {
			if err := os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		name := info.Name()
		if reconcile {
			ext := filepath.Ext(name)
			id := strings.TrimSuffix(name, ext)
			_, err := m.e.GetItem(context.Background(), engineapi.HistoryID(id))
			var engineErr *engine.Error
			if ext == ".img" || strings.HasPrefix(name, ".unic-part-") ||
				(errors.As(err, &engineErr) && engineErr.Code == engineapi.CodeNotFound) {
				if err := os.Remove(filepath.Join(dir, name)); err != nil {
					return err
				}
				continue
			}
		}
		files = append(files, info)
		bytes += info.Size()
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().Before(files[j].ModTime()) })
	count := len(files) + reserved
	for _, info := range files {
		if count <= previewMaxFiles && bytes <= previewMaxBytes {
			break
		}
		if err := os.Remove(filepath.Join(dir, info.Name())); err != nil {
			return err
		}
		count--
		bytes -= info.Size()
	}
	return nil
}
