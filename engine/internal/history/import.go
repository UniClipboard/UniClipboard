package history

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// ImportRequest is one immutable record from a local archive.
type ImportRequest struct {
	Source, RecordID         string
	CreatedAtMs, UpdatedAtMs int64
	Tags                     []string
	Content                  content.Input
}

// Import durably imports one offline archive record without running processors or sync.
func (h *Records) Import(ctx context.Context, req ImportRequest) (api.HistoryImportResult, *fault.Error) {
	if !h.hooks.MigrationMode {
		return api.HistoryImportResult{}, fault.New(api.CodeInvalidState, "history import requires an offline migration session")
	}
	h.Writer.Lock()
	defer h.Writer.Unlock()
	old, known, lookupErr := h.CheckImportLocked(req.Source, req.RecordID, req.CreatedAtMs, req.UpdatedAtMs)
	if lookupErr != nil {
		return api.HistoryImportResult{}, lookupErr
	}
	if known {
		return api.HistoryImportResult{HistoryID: api.HistoryID(old), AlreadyImported: true}, nil
	}
	tags, err := NormalizeTags(req.Tags)
	if err != nil {
		return api.HistoryImportResult{}, err
	}
	prepared := Prepared{Item: store.HistoryItem{
		ID: ids.Hex(16), Kind: string(api.HistoryText), OriginKind: string(api.OriginKindMigration),
		CreatedMs: req.CreatedAtMs, UpdatedMs: max(req.CreatedAtMs, req.UpdatedAtMs), Tags: tags,
		SyncState: "not_requested", ImportSource: req.Source, ImportRecord: req.RecordID,
	}}
	it := &prepared.Item
	if err := describeArchive(it, req.Content); err != nil {
		return api.HistoryImportResult{}, err
	}
	defer prepared.Discard(h.Dir)
	for i := range it.Parts {
		if err := ctx.Err(); err != nil {
			return api.HistoryImportResult{}, fault.Context(err)
		}
		var reader io.Reader
		if i < len(req.Content.Representations) {
			reader = req.Content.Representations[i].Reader
		} else {
			reader = req.Content.Files[i-len(req.Content.Representations)].Reader
		}
		if err := h.importPart(ctx, &it.Parts[i], reader); err != nil {
			return api.HistoryImportResult{}, err
		}
	}
	if content.SyncDirectory(h.Dir) != nil {
		return api.HistoryImportResult{}, fault.New(api.CodeUnavailable, "cannot persist imported content")
	}
	if ctx.Err() != nil {
		return api.HistoryImportResult{}, fault.Context(ctx.Err())
	}
	if err := h.ImportLocked(it); err != nil {
		return api.HistoryImportResult{}, err
	}
	prepared.Published = true
	h.hooks.OnChanged(it.ID)
	return api.HistoryImportResult{HistoryID: api.HistoryID(it.ID)}, nil
}

func describeArchive(it *store.HistoryItem, in content.Input) *fault.Error {
	count := len(in.Representations) + len(in.Files)
	if count == 0 || count > wire.MaxParts {
		return fault.New(api.CodeLimitExceeded, "invalid number of imported parts")
	}
	it.Parts = make([]store.HistoryPart, 0, count)
	formats, err := content.RepresentationFormats(in.Representations, false)
	if err != nil {
		return fault.New(api.CodeInvalidArgument, "invalid imported representation")
	}
	for i, rep := range in.Representations {
		m := formats[i]
		if content.IsImageRepresentation(m) {
			it.Kind = string(api.HistoryImage)
		}
		it.Parts = append(it.Parts, store.HistoryPart{Kind: "rep", MIME: m, Size: rep.Size})
		it.TotalBytes += rep.Size
	}
	for _, file := range in.Files {
		if file.Source != nil || file.Reader == nil || file.Name == "" || len(file.Name) > 255 || file.Size < 0 || file.Size > wire.MaxFileBytes {
			return fault.New(api.CodeInvalidArgument, "invalid imported file")
		}
		it.Kind = string(api.HistoryFiles)
		it.Parts = append(it.Parts, store.HistoryPart{Kind: "file", Name: wire.SafeName(file.Name), MIME: cmp.Or(file.MIME, content.DefaultFileMIME), Size: file.Size})
		it.TotalBytes += file.Size
	}
	if it.TotalBytes > wire.MaxTotal {
		return fault.New(api.CodeLimitExceeded, "imported history is too large")
	}
	return nil
}

func (h *Records) importPart(ctx context.Context, p *store.HistoryPart, reader io.Reader) *fault.Error {
	if InlinePart(*p) {
		b, err := content.ReadInput(ctx, reader, p.Size)
		p.Inline = b
		return err
	}
	name := ids.Hex(16)
	dir := filepath.Join(h.Dir, name)
	if os.Mkdir(dir, 0o700) != nil {
		return fault.New(api.CodeUnavailable, "cannot prepare imported content")
	}
	p.Blob = name
	path := filepath.Join(dir, BlobName(*p))
	if p.Kind == "rep" && clip.IsOriginalImage(p.MIME) {
		digest, err := h.content.CopyOriginalImage(ctx, path, api.RepresentationInput{MIME: p.MIME, Size: p.Size, Reader: reader})
		if err != nil {
			return err
		}
		p.Version = digest
	} else if err := h.content.CopyIn(ctx, path, reader, p.Size); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fault.New(api.CodeUnavailable, "cannot persist imported content")
	}
	syncErr := f.Sync()
	if closeErr := f.Close(); syncErr != nil || closeErr != nil || content.SyncDirectory(dir) != nil {
		return fault.New(api.CodeUnavailable, "cannot persist imported content")
	}
	return nil
}
