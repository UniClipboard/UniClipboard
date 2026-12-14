package history

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
)

const InlineMaxBytes = 256 << 10

// PrepareInput supplies immutable processed metadata for durable staging.
type PrepareInput struct {
	Object           *content.Object
	ContentType      string
	OriginKind       string
	DeviceID         string
	PluginID         string
	CatchupCandidate store.CatchupCandidate
	CatchupInstance  string
	SyncBlocked      bool
	ExpireAfter      time.Duration
	Tags             []string
}

// Prepared holds staged blobs and the normalized HistoryItem ready for one
// atomic commit. Its part list is the ownership record for rollback.
type Prepared struct {
	Item      store.HistoryItem
	Stored    int64
	Published bool
}

// Discard removes unpublished staged blobs. Safe to call after CommitLocked.
func (p *Prepared) Discard(dir string) {
	if p == nil || p.Published {
		return
	}
	for _, part := range p.Item.Parts {
		if part.Blob != "" {
			_ = os.RemoveAll(filepath.Join(dir, part.Blob))
		}
	}
}

// InlinePart reports whether a part is stored inline in SQLite rather than as
// an external history blob file.
func InlinePart(p store.HistoryPart) bool {
	return p.Kind == "rep" && p.Size <= InlineMaxBytes && !clip.IsOriginalImage(p.MIME)
}

// BlobName returns the filename used inside a history blob directory.
func BlobName(p store.HistoryPart) string {
	if p.Kind == "file" {
		return p.Name
	}
	return "data"
}

// PersistentRef returns the persistent reference for a file part, if any.
func PersistentRef(p *content.Part) string {
	if p.Cache != "" {
		return "cache:" + p.Cache
	}
	if ps, ok := p.Source.(content.PersistentFileSource); ok {
		return ps.PersistentRef()
	}
	return ""
}

// WriteBlob copies one content part into a newly allocated history blob dir.
func (h *Records) WriteBlob(ctx context.Context, p *content.Part, fname string) (string, *fault.Error) {
	rc, oerr := content.OpenPart(ctx, p)
	if oerr != nil {
		return "", oerr
	}
	defer func() { _ = rc.Close() }()
	name := ids.Hex(16)
	tmp := filepath.Join(h.Dir, "tmp-"+name)
	if err := os.Mkdir(tmp, 0o700); err != nil {
		return "", fault.New(fault.Unavailable, "cannot store the history item")
	}
	if eerr := h.content.CopyIn(ctx, filepath.Join(tmp, fname), rc, p.Desc.Size); eerr != nil {
		_ = os.RemoveAll(tmp)
		if eerr.Code == fault.InvalidArgument {
			return "", fault.New(fault.SourceChanged, "the file changed while it was saved")
		}
		return "", eerr
	}
	if err := os.Rename(tmp, filepath.Join(h.Dir, name)); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fault.New(fault.Unavailable, "cannot store the history item")
	}
	return name, nil
}

// Prepare stages blobs and indexes search text outside the publication lock.
func (h *Records) Prepare(ctx context.Context, in PrepareInput) (result *Prepared, failure *fault.Error) {
	c := in.Object
	metadata := c.Source.Encode()
	prepared := &Prepared{Stored: int64(len(metadata))}
	it := &prepared.Item
	it.Parts = make([]store.HistoryPart, len(c.Parts))
	for i, part := range c.Parts {
		p := &it.Parts[i]
		p.Kind, p.MIME, p.Size = "rep", part.Desc.MIME, part.Desc.Size
		if part.Desc.Kind == content.PartFile {
			p.Kind, p.Name, p.Ref = "file", part.Desc.Name, PersistentRef(part)
		} else if clip.IsOriginalImage(p.MIME) {
			p.Version = part.SHA256
		}
		if p.Ref == "" {
			prepared.Stored += p.Size
		} else {
			p.Version = part.Meta.Version
		}
	}
	if prepared.Stored > h.MaxBytes {
		return nil, fault.New(fault.ResourceExhausted, "the item is larger than the history allows")
	}
	now := Now()
	it.ID, it.Kind, it.OriginKind = ids.Hex(16), string(KindOf(in.ContentType)), in.OriginKind
	it.DeviceID, it.PluginID = in.DeviceID, in.PluginID
	it.CreatedMs, it.TotalBytes, it.SourceApplication = now.UnixMilli(), c.Total, metadata
	it.CatchupCandidate, it.CatchupInstance = in.CatchupCandidate, in.CatchupInstance
	it.SyncBlocked = in.SyncBlocked
	if in.ExpireAfter > 0 {
		it.ExpiresMs = now.Add(in.ExpireAfter).UnixMilli()
	}
	tags, terr := NormalizeTags(in.Tags)
	if terr != nil {
		return nil, terr
	}
	it.Tags = tags
	defer func() {
		if result == nil {
			prepared.Discard(h.Dir)
		}
	}()
	for i, part := range c.Parts {
		p := &it.Parts[i]
		switch {
		case p.Ref != "":
			// Persistent files remain owned by their host or cache.
		case InlinePart(*p) && part.Data != nil:
			p.Inline = slices.Clone(part.Data)
		default:
			blob, err := h.WriteBlob(ctx, part, BlobName(*p))
			if err != nil {
				return nil, err
			}
			p.Blob = blob
		}
		if len(part.TreeRoots) > 0 {
			roots, _ := json.Marshal(part.TreeRoots)
			p.Ref = string(roots)
		}
	}
	h.Index(it, h.content.Limit())
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	return prepared, nil
}

// CommitPreparedLocked commits a prepared item under History's Writer lock,
// transferring blob ownership and releasing retired blobs and cache entries.
func (h *Records) CommitPreparedLocked(ctx context.Context, r Retention, c *content.Object, prepared *Prepared, dedup *store.Dedup, detachRepBlobs bool) ([]Eviction, *fault.Error) {
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	sharedNeeded := h.content.ReplacementShortfall(c, prepared.Stored)
	historyNeeded := h.Bytes.Load() + prepared.Stored - h.MaxBytes
	changes, err := r.CommitLocked(ctx, prepared.Item, dedup, historyNeeded, sharedNeeded)
	if err != nil {
		return nil, err
	}
	prepared.Published = true
	if detachRepBlobs {
		var attached []content.BlobRef
		var detachedBytes int64
		for index, part := range prepared.Item.Parts {
			if part.Kind != "rep" || part.Blob == "" {
				continue
			}
			c.Parts[index].Path = filepath.Join(h.Dir, part.Blob, "data")
			c.Parts[index].Data = nil
			attached = append(attached, content.BlobRef{Name: part.Blob, Size: part.Size})
			detachedBytes += part.Size
		}
		h.content.Blobs.Attach(c, attached)
		h.content.DetachOwned(c, detachedBytes)
	}
	h.ReleaseChangesLocked(&changes)
	return changes.Evictions, nil
}
