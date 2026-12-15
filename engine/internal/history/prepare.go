package history

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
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

	// Valid only while the publication writer is held.
	excess   int
	countErr error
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
	if ps, ok := p.Source.(api.PersistentFileSource); ok {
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
		return "", fault.New(api.CodeUnavailable, "cannot store the history item")
	}
	if eerr := h.content.CopyIn(ctx, filepath.Join(tmp, fname), rc, p.Desc.Size); eerr != nil {
		_ = os.RemoveAll(tmp)
		if eerr.Code == api.CodeInvalidArgument {
			return "", fault.New(api.CodeSourceChanged, "the file changed while it was saved")
		}
		return "", eerr
	}
	if err := os.Rename(tmp, filepath.Join(h.Dir, name)); err != nil {
		_ = os.RemoveAll(tmp)
		return "", fault.New(api.CodeUnavailable, "cannot store the history item")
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
		if part.Desc.Kind == api.PartFile {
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
		return nil, fault.New(api.CodeResourceExhausted, "the item is larger than the history allows")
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

// LockWriter serializes history mutations and settings updates. Count eligible
// rows before taking the runtime lock. Admission and live holds are checked
// later, so a revoked receive never publishes or exposes a storage error.
func (m *Maintainer) LockWriter(p *Prepared) {
	m.hist.Writer.Lock()
	r := m.RetentionLocked()
	if r.AutoCleanup && r.MaxItems > 0 {
		p.excess, p.countErr = r.excessCount(&p.Item)
	}
}

func (m *Maintainer) BeginPublication(p *Prepared) func() {
	m.hist.Visibility.Lock()
	m.LockWriter(p)
	return func() {
		m.hist.Writer.Unlock()
		m.hist.Visibility.Unlock()
	}
}

// CommitPreparedLocked commits a prepared item under History's Writer lock,
// transferring blob ownership and releasing retired blobs and cache entries.
func (h *Records) CommitPreparedLocked(ctx context.Context, r Retention, c *content.Object, prepared *Prepared, dedup *store.Dedup, detachRepBlobs bool) ([]Eviction, *fault.Error) {
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	if prepared.countErr != nil {
		return nil, StoreError(prepared.countErr)
	}
	sharedNeeded := h.content.ReplacementShortfall(c, prepared.Stored)
	historyNeeded := h.Bytes.Load() + prepared.Stored - h.MaxBytes
	evictions, err := r.CommitLocked(ctx, prepared, dedup, historyNeeded, sharedNeeded)
	if err != nil {
		return nil, err
	}
	prepared.Published = true
	if detachRepBlobs {
		var detachedBytes int64
		for index, part := range prepared.Item.Parts {
			if part.Kind != "rep" || part.Blob == "" {
				continue
			}
			c.Parts[index].Path = filepath.Join(h.Dir, part.Blob, "data")
			c.Parts[index].Data = nil
			h.content.Blobs.Attach(c, content.PayloadRef{Blob: part.Blob}, part.Size)
			detachedBytes += part.Size
		}
		h.content.DetachOwned(c, detachedBytes)
	}
	return evictions, nil
}

// PrepareProcessed builds the durable history staging transaction for a processed pc.Item.
func (m *Maintainer) PrepareProcessed(ctx context.Context, pc *plugins.ProcessedContent, candidate store.CatchupCandidate) (*Prepared, *fault.Error) {
	return m.hist.Prepare(ctx, PrepareInput{
		Object:           pc.Content,
		ContentType:      pc.Item.Type,
		OriginKind:       pc.Item.Origin.Kind,
		DeviceID:         string(pc.Item.Origin.DeviceID),
		PluginID:         pc.Item.Origin.PluginID,
		CatchupCandidate: candidate,
		CatchupInstance:  string(api.BackendTailcat),
		SyncBlocked:      !pc.Policy.Sync,
		ExpireAfter:      pc.Policy.ExpireAfter,
		Tags:             pc.Policy.Tags,
	})
}

// CommitLocked uses the current retention rules and exposes normalized tags
// only after a successful transaction. Callers hold the publication locks.
func (m *Maintainer) CommitLocked(ctx context.Context, pc *plugins.ProcessedContent, prepared *Prepared, dedup *store.Dedup, detachRepBlobs bool) ([]Eviction, *fault.Error) {
	evictions, err := m.hist.CommitPreparedLocked(ctx, m.RetentionLocked(), pc.Content, prepared, dedup, detachRepBlobs)
	if err != nil {
		return nil, err
	}
	pc.Policy.Tags = prepared.Item.Tags
	return evictions, nil
}

// PublishLocked emits the history change event for id and any evicted records.
func (m *Maintainer) PublishLocked(id api.HistoryID, evictions []Eviction) {
	refs := make([]api.ObjectRef, 1+len(evictions))
	refs[0] = api.ObjectRef{Type: "history", ID: string(id)}
	for i, eviction := range evictions {
		refs[i+1] = api.ObjectRef{Type: "history", ID: eviction.ID}
	}
	m.ev.Publish(refs, api.EventHistory)
}

// NotifyCommitted runs after releasing publication locks and recording evictions.
// LAN Direct records its transfer audit between those two notifications.
func (m *Maintainer) NotifyCommitted(generation int64, prepared *Prepared) {
	item := &prepared.Item
	m.enricher.EnqueueCommit(generation, item.ID, item.Kind, item.Tags)
	m.notifyObservers(plugin.EventCommitted, item.ID)
}
