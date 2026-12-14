package usecase

import (
	"cmp"
	"context"
	"io"
	"os"
	"path/filepath"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// HistoryImportRequest is one immutable record from a local archive. Source
// and RecordID must be opaque identifiers, never paths or user content.
// Import is offline, durable, idempotent, and never invokes processors or sync.
type HistoryImportRequest struct {
	Source, RecordID         string
	CreatedAtMs, UpdatedAtMs int64
	Tags                     []string
	Content                  content.Input
}
type HistoryImportResult struct {
	HistoryID       HistoryID `json:"history_id"`
	AlreadyImported bool      `json:"already_imported"`
}

func (e *Node) LookupHistoryImport(ctx context.Context, source, record string) (HistoryID, bool, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return "", false, err
	}
	defer release()
	id, known, serr := e.hist.LookupImport(source, record)
	if serr != nil {
		return "", false, serr
	}
	return HistoryID(id), known, nil
}

func (e *Node) ImportHistory(ctx context.Context, req HistoryImportRequest) (HistoryImportResult, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if err != nil {
		return HistoryImportResult{}, err
	}
	defer release()
	if !e.opts.MigrationMode {
		return HistoryImportResult{}, fault.New(fault.InvalidState, "history import requires an offline migration session")
	}
	h := e.hist
	h.Writer.Lock()
	defer h.Writer.Unlock()
	old, known, lookupErr := h.CheckImportLocked(req.Source, req.RecordID, req.CreatedAtMs, req.UpdatedAtMs)
	if lookupErr != nil {
		return HistoryImportResult{}, lookupErr
	}
	if known {
		return HistoryImportResult{HistoryID: HistoryID(old), AlreadyImported: true}, nil
	}
	tags, err := history.NormalizeTags(req.Tags)
	if err != nil {
		return HistoryImportResult{}, err
	}
	prepared := history.Prepared{Item: store.HistoryItem{
		ID: ids.Hex(16), Kind: string(HistoryText), OriginKind: string(OriginKindMigration),
		CreatedMs: req.CreatedAtMs, UpdatedMs: max(req.CreatedAtMs, req.UpdatedAtMs), Tags: tags,
		SyncState: string(delivery.HistorySyncNotRequested), ImportSource: req.Source, ImportRecord: req.RecordID,
	}}
	it := &prepared.Item
	if err := describeArchive(it, req.Content); err != nil {
		return HistoryImportResult{}, err
	}
	defer prepared.Discard(h.Dir)
	for i := range it.Parts {
		if err := ctx.Err(); err != nil {
			return HistoryImportResult{}, fault.Context(err)
		}
		var reader io.Reader
		if i < len(req.Content.Representations) {
			reader = req.Content.Representations[i].Reader
		} else {
			reader = req.Content.Files[i-len(req.Content.Representations)].Reader
		}
		if err := e.importHistoryPart(ctx, &it.Parts[i], reader); err != nil {
			return HistoryImportResult{}, err
		}
	}
	if content.SyncDirectory(h.Dir) != nil {
		return HistoryImportResult{}, fault.New(fault.Unavailable, "cannot persist imported content")
	}
	if ctx.Err() != nil {
		return HistoryImportResult{}, fault.Context(ctx.Err())
	}
	if err := h.ImportLocked(it); err != nil {
		return HistoryImportResult{}, err
	}
	prepared.Published = true
	e.historyChanged(it.ID)
	return HistoryImportResult{HistoryID: HistoryID(it.ID)}, nil
}

// Validate the entire archive record before consuming any of its readers.
func describeArchive(it *store.HistoryItem, in content.Input) *fault.Error {
	count := len(in.Representations) + len(in.Files)
	if count == 0 || count > wire.MaxParts {
		return fault.New(fault.LimitExceeded, "invalid number of imported parts")
	}
	it.Parts = make([]store.HistoryPart, 0, count)
	formats, err := content.RepresentationFormats(in.Representations, false)
	if err != nil {
		return fault.New(fault.InvalidArgument, "invalid imported representation")
	}
	for i, rep := range in.Representations {
		m := formats[i]
		if content.IsImageRepresentation(m) {
			it.Kind = string(HistoryImage)
		}
		it.Parts = append(it.Parts, store.HistoryPart{Kind: "rep", MIME: m, Size: rep.Size})
		it.TotalBytes += rep.Size
	}
	for _, file := range in.Files {
		if file.Source != nil || file.Reader == nil || file.Name == "" || len(file.Name) > 255 || file.Size < 0 || file.Size > wire.MaxFileBytes {
			return fault.New(fault.InvalidArgument, "invalid imported file")
		}
		it.Kind = string(HistoryFiles)
		it.Parts = append(it.Parts, store.HistoryPart{Kind: "file", Name: wire.SafeName(file.Name), MIME: cmp.Or(file.MIME, content.DefaultFileMIME), Size: file.Size})
		it.TotalBytes += file.Size
	}
	if it.TotalBytes > wire.MaxTotal {
		return fault.New(fault.LimitExceeded, "imported history is too large")
	}
	return nil
}

func (e *Node) importHistoryPart(ctx context.Context, p *store.HistoryPart, reader io.Reader) *fault.Error {
	if history.InlinePart(*p) {
		b, err := content.ReadInput(ctx, reader, p.Size)
		p.Inline = b
		return err
	}
	name := ids.Hex(16)
	dir := filepath.Join(e.hist.Dir, name)
	if os.Mkdir(dir, 0o700) != nil {
		return fault.New(fault.Unavailable, "cannot prepare imported content")
	}
	p.Blob = name
	path := filepath.Join(dir, history.BlobName(*p))
	if p.Kind == "rep" && clip.IsOriginalImage(p.MIME) {
		digest, err := e.cs.CopyOriginalImage(ctx, path, content.RepresentationInput{MIME: p.MIME, Size: p.Size, Reader: reader})
		if err != nil {
			return err
		}
		p.Version = digest
	} else if err := e.cs.CopyIn(ctx, path, reader, p.Size); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fault.New(fault.Unavailable, "cannot persist imported content")
	}
	syncErr := f.Sync()
	if closeErr := f.Close(); syncErr != nil || closeErr != nil || content.SyncDirectory(dir) != nil {
		return fault.New(fault.Unavailable, "cannot persist imported content")
	}
	return nil
}

// ImportHistoryTags preserves definitions even when no recoverable history
// currently refers to them. Existing associations are never changed.
func (e *Node) ImportHistoryTags(ctx context.Context, names []string) error {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if err != nil {
		return err
	}
	defer release()
	if !e.opts.MigrationMode {
		return fault.New(fault.InvalidState, "tag import requires an offline migration session")
	}
	return e.hist.ImportTags(names)
}

func (e *Node) ListHistoryTags(ctx context.Context) ([]string, error) {
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if err != nil {
		return nil, err
	}
	defer release()
	return e.hist.Tags()
}
