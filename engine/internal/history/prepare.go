package history

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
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

// RichEcho binds an automatic plain-text observation to the paired receipt
// that matched it. A processor changing the observed text invalidates the hint.
type RichEcho struct {
	ID    api.HistoryID
	Plain [sha256.Size]byte
}

// PrepareInput supplies immutable processed metadata for durable staging.
type PrepareInput struct {
	RichEcho         *RichEcho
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
	AppleHandoff bool // Preserve observation origin even when reusing a rich peer row.
	Item         store.HistoryItem
	Stored       int64
	Published    bool
	checked      map[int64][]os.FileInfo // nil value rejects this row for this occurrence
	richID       string
	imageDebug   bool
	imageSkip    string

	// Valid only while the publication writer is held.
	excess    int
	lookupErr error
	match     *store.HistoryItem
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
func (h *Records) WriteBlob(ctx context.Context, p *content.Part, fname string, digest io.Writer) (string, *fault.Error) {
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
	if eerr := h.content.CopyIn(ctx, filepath.Join(tmp, fname), io.TeeReader(rc, digest), p.Desc.Size); eerr != nil {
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
	var header content.ImageHeader
	single := len(c.Parts) == 1 && len(c.Parts[0].TreeRoots) == 0
	digests := make([]string, len(c.Parts))
	for i, part := range c.Parts {
		p := &it.Parts[i]
		switch {
		case p.Ref != "":
			// Only the Engine cache verified bytes during promotion.
			if part.Cache != "" {
				digests[i] = part.SHA256
				if digests[i] == "" {
					digests[i], _ = h.storedDigest(ctx, *p)
				}
			}
		case InlinePart(*p) && part.Data != nil:
			p.Inline = slices.Clone(part.Data)
			digests[i] = inlineDigest(p.Inline)
		default:
			digest := sha256.New()
			var sink io.Writer = digest
			if single && (content.IsImageRepresentation(p.MIME) || p.MIME == content.DefaultFileMIME) && part.PNGWidth == 0 {
				sink = io.MultiWriter(digest, &header)
			}
			blob, err := h.WriteBlob(ctx, part, BlobName(*p), sink)
			if err != nil {
				return nil, err
			}
			p.Blob = blob
			digests[i] = hex.EncodeToString(digest.Sum(nil))
		}
		if len(part.TreeRoots) > 0 {
			roots, _ := json.Marshal(part.TreeRoots)
			p.Ref = string(roots)
			digests[i] = ""
		}
	}
	if single {
		part := c.Parts[0]
		switch {
		case part.PNGWidth > 0:
			it.ImageWidth, it.ImageHeight = part.PNGWidth, part.PNGHeight
		case part.Desc.Kind == api.PartFile && part.FileWidth > 0:
			it.ImageWidth, it.ImageHeight = part.FileWidth, part.FileHeight
		case it.Parts[0].Inline != nil && content.IsImageRepresentation(part.Desc.MIME):
			it.ImageWidth, it.ImageHeight = content.ImageHeader(part.Data).Dimensions(it.TotalBytes)
		default:
			it.ImageWidth, it.ImageHeight = header.Dimensions(it.TotalBytes)
		}
	}
	it.ContentKey = snapshotKey(it, digests)
	if len(it.ContentKey) > 0 {
		if echo := in.RichEcho; echo != nil && len(it.Parts) == 1 && it.Parts[0].Kind == "rep" &&
			it.Parts[0].MIME == clip.Text && digests[0] == hex.EncodeToString(echo.Plain[:]) {
			prepared.richID = string(echo.ID)
		}
		if err := h.indexOlder(ctx, it); err != nil {
			return nil, StoreError(err)
		}
		if slices.ContainsFunc(it.Parts, onDisk) {
			if err := h.verifyPayloads(ctx, prepared, it.CreatedMs); err != nil {
				return nil, StoreError(err)
			}
		}
	}
	h.Index(it, h.content.Limit())
	if err := ctx.Err(); err != nil {
		return nil, fault.Context(err)
	}
	return prepared, nil
}

// LockPublication returns with visibility and, for persistent content, the
// writer held. A concurrent commit may have added a disk match after staging.
// Release both locks before hashing that new candidate and then select again.
func (m *Maintainer) LockPublication(ctx context.Context, p *Prepared) {
	for {
		m.hist.Visibility.Lock()
		if p == nil {
			return
		}
		m.hist.Writer.Lock()
		if p.lookupErr != nil {
			return
		}
		now := Now().UnixMilli()
		p.lookupErr = m.RetentionLocked().resolve(p, now)
		if p.match == nil || !slices.ContainsFunc(p.match.Parts, onDisk) {
			return
		}
		if _, ok := p.checked[p.match.Seq]; ok {
			return
		}
		m.hist.Writer.Unlock()
		m.hist.Visibility.Unlock()
		p.lookupErr = m.hist.verifyPayloads(ctx, p, now)
	}
}

// Resolve the target without replacing staged metadata. The match may
// expire while publication waits for the runtime lock or plans evictions.
func (r Retention) resolve(p *Prepared, now int64) error {
	p.match = nil
	if len(p.Item.ContentKey) > 0 {
		match, err := r.Records.match(p, now)
		if err != nil {
			return err
		}
		if match.Seq != 0 {
			p.match = &match
			return nil
		}
	}
	if r.AutoCleanup && r.MaxItems > 0 {
		var err error
		p.excess, err = r.excessCount(&p.Item)
		return err
	}
	return nil
}

func (m *Maintainer) BeginPublication(ctx context.Context, p *Prepared) func() {
	m.LockPublication(ctx, p)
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
	if prepared.lookupErr != nil {
		return nil, StoreError(prepared.lookupErr)
	}
	evictions, err := r.commitLocked(ctx, prepared, dedup, c)
	if err != nil {
		return nil, err
	}
	prepared.Published = prepared.Item.Seq == 0
	if detachRepBlobs {
		h.attachRepresentations(c, prepared)
	}
	return evictions, nil
}

// A receipt outlives staging. Bind its representations by MIME, because
// the original snapshot can have a different part order or storage layout.
func (h *Records) attachRepresentations(c *content.Object, p *Prepared) {
	var detachedBytes int64
	for i, part := range p.Item.Parts {
		if part.Kind != "rep" || part.Blob == "" {
			continue
		}
		if p.match != nil {
			for _, stored := range p.match.Parts {
				if stored.MIME == part.MIME && stored.Kind == "rep" {
					part = stored
					break
				}
			}
		}
		if part.Blob == "" {
			c.Parts[i].Path, c.Parts[i].Data = "", part.Inline
			continue
		}
		c.Parts[i].Path = filepath.Join(h.Dir, part.Blob, "data")
		c.Parts[i].Data = nil
		h.content.Blobs.Attach(c, content.PayloadRef{Blob: part.Blob}, part.Size)
		detachedBytes += part.Size
	}
	h.content.DetachOwned(c, detachedBytes)
}

// PrepareProcessed builds the durable history staging transaction for a processed pc.Item.
func (m *Maintainer) PrepareProcessed(ctx context.Context, pc *plugins.ProcessedContent, candidate store.CatchupCandidate, echo *RichEcho) (*Prepared, *fault.Error) {
	prepared, err := m.hist.Prepare(ctx, PrepareInput{
		RichEcho:         echo,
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
	if err == nil {
		prepared.enableImageLog(m.obs.Logger())
	}
	return prepared, err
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
	prepared.logDecision(m.obs.Logger())
	item := &prepared.Item
	if item.Seq != 0 {
		m.notifyObservers(plugin.EventUpdated, item.ID)
		return
	}
	m.enricher.EnqueueCommit(generation, item.ID, item.Kind, item.Tags)
	m.notifyObservers(plugin.EventCommitted, item.ID)
}
