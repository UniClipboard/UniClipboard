package usecase

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/sourceapp"
)

// Imported records may raise both capacity floors across restarts. Respect a
// configured limit above the floor and reject oversized history before opening.
func (o *Options) historyCapacity(st *store.Store) (int64, *fault.Error) {
	_, bytesFloor, storedFloor, err := st.HistoryImportLimits()
	if err != nil {
		return 0, fault.New(fault.Unavailable, "cannot read history capacity")
	}
	if o.History.MaxBytes < 0 {
		return 0, fault.New(fault.InvalidArgument, "history options must not be negative")
	}
	maxStored := max(o.Resources.MaxStoredBytes, storedFloor)
	if o.History.MaxBytes == 0 {
		o.History.MaxBytes = maxStored
	}
	if storedFloor > 0 {
		o.History.MaxBytes = max(o.History.MaxBytes, bytesFloor)
	}
	if o.History.MaxBytes > maxStored {
		return 0, fault.New(fault.InvalidArgument, "history MaxBytes must not exceed MaxStoredBytes")
	}
	o.Resources.MaxStoredBytes = maxStored
	return storedFloor, nil
}

func toHistoryItem(it store.HistoryItem) HistoryItem {
	out := HistoryItem{
		ID: HistoryID(it.ID), Revision: it.Revision, Kind: HistoryKind(it.Kind),
		Origin:            HistoryOrigin{Kind: HistoryOriginKind(it.OriginKind), DeviceID: ids.Device(it.DeviceID), PluginID: ids.Plugin(it.PluginID)},
		SourceApplication: sourceapp.Decode(it.SourceApplication),
		CreatedAtMs:       it.CreatedMs, UpdatedAtMs: it.UpdatedMs, LastUsedAtMs: it.LastUsedMs, ExpiresAtMs: it.ExpiresMs,
		Tags: append([]string{}, it.Tags...), TotalBytes: it.TotalBytes, SyncState: delivery.HistorySyncState(it.SyncState),
		Parts:             make([]HistoryPartSummary, len(it.Parts)),
		BackendSyncStates: []HistoryBackendSyncState{},
		SyncTargets:       []HistoryTargetSyncState{},
	}
	for b, st := range it.BackendStates {
		out.BackendSyncStates = append(out.BackendSyncStates, HistoryBackendSyncState{
			BackendID: ids.Plugin(b), State: delivery.HistorySyncState(st.State), Disposition: delivery.BackendDisposition(st.Disposition), ErrorCode: fault.Code(st.ErrorCode)})
	}
	sort.Slice(out.BackendSyncStates, func(i, j int) bool { return out.BackendSyncStates[i].BackendID < out.BackendSyncStates[j].BackendID })
	for _, t := range it.SyncTargets {
		item := HistoryTargetSyncState{
			BackendID:      ids.Plugin(t.BackendID),
			TargetKind:     delivery.SyncTargetKind(t.TargetKind),
			TargetID:       t.TargetID,
			State:          delivery.TargetState(t.State),
			ReceiptStage:   delivery.ReceiptStage(t.ReceiptStage),
			TransportRoute: delivery.TransportRoute(t.TransportRoute),
			ErrorCode:      fault.Code(t.ErrorCode),
			UpdatedAtMs:    t.UpdatedMs,
		}
		if item.TargetKind == delivery.TargetDevice && item.TargetID != "" {
			item.PeerID = ids.Device(item.TargetID)
		}
		out.SyncTargets = append(out.SyncTargets, item)
	}
	for i, p := range it.Parts {
		k := content.PartRepresentation
		if p.Kind == "file" {
			k = content.PartFile
		}
		out.Parts[i] = HistoryPartSummary{Kind: k, MIME: p.MIME, Size: p.Size}
	}
	return out
}

// ---- commit-time persistence ----

type preparedHistory = history.Prepared

func (e *Node) prepareHistory(ctx context.Context, pc *processedContent) (*preparedHistory, *fault.Error) {
	return e.hist.Prepare(ctx, history.PrepareInput{
		Object:           pc.c,
		ContentType:      pc.item.Type,
		OriginKind:       pc.item.Origin.kind,
		DeviceID:         string(pc.item.Origin.deviceID),
		PluginID:         pc.item.Origin.pluginID,
		CatchupCandidate: pc.catchupCandidate,
		CatchupInstance:  string(BackendTailcat),
		SyncBlocked:      !pc.policy.Sync,
		ExpireAfter:      pc.policy.ExpireAfter,
		Tags:             pc.policy.Tags,
	})
}

// commitPreparedHistoryLocked delegates durable commit, blob transfer, and
// retired-blob/cache release to History under its single Writer lock.
func (e *Node) commitPreparedHistoryLocked(ctx context.Context, pc *processedContent, prepared *preparedHistory, dedup *store.Dedup, detachRepBlobs bool) ([]historyEviction, *fault.Error) {
	evictions, err := e.hist.CommitPreparedLocked(ctx, e.retentionLocked(), pc.c, prepared, dedup, detachRepBlobs)
	if err != nil {
		return nil, err
	}
	pc.policy.Tags = prepared.Item.Tags
	return evictions, nil
}

func (e *Node) GetItem(ctx context.Context, id HistoryID) (HistoryItem, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return HistoryItem{}, gerr
	}
	defer release()
	it, err := e.hist.Metadata(string(id))
	if err != nil {
		return HistoryItem{}, err
	}
	return e.historyItem(it), nil
}

func (e *Node) ListHistory(ctx context.Context, req ListHistoryRequest) (HistoryPage, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitQuery)
	if gerr != nil {
		return HistoryPage{}, gerr
	}
	defer release()
	items, err := req.Filter.List(e.hist, req.Cursor, req.Limit)
	if err != nil {
		return HistoryPage{}, err
	}
	page := HistoryPage{Items: make([]HistoryItem, len(items.Items)), NextCursor: items.NextCursor, HistoryRevision: items.Revision}
	for i, it := range items.Items {
		page.Items[i] = e.historyItem(it)
	}
	return page, nil
}

// loadHistoryContent materializes a record as content with one reference held
// by the caller, who turns it into a lease or releases it.
func (e *Node) loadHistoryContent(id HistoryID) (*content.Object, *fault.Error) {
	return e.loadHistoryContentFor(id, false)
}

func (e *Node) loadHistoryContentFor(id HistoryID, send bool) (*content.Object, *fault.Error) {
	h := e.hist
	h.Visibility.RLock()
	h.Writer.Lock()
	c, refs, err := e.retainHistoryPartsLocked(id, send)
	h.Writer.Unlock()
	h.Visibility.RUnlock()
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		if e.opts.ResolveFileRef != nil {
			if source := e.opts.ResolveFileRef(ref.key); source != nil {
				ref.part.Source = source
			}
		}
	}
	e.cs.Adopt(c, 0)
	return c, nil
}

type unresolvedHistoryFile struct {
	part *content.Part
	key  string
}

// retainHistoryPartsLocked pins storage before the caller resolves host references.
func (e *Node) retainHistoryPartsLocked(id HistoryID, send bool) (_ *content.Object, _ []unresolvedHistoryFile, failure *fault.Error) {
	h := e.hist
	it, err := h.Get(string(id), true)
	if err != nil {
		return nil, nil, err
	}
	if send && it.SyncBlocked {
		return nil, nil, fault.New(fault.SyncDisabled, "history synchronization is prohibited")
	}
	c := e.cs.NewObject()
	c.Source, c.Total = sourceapp.Decode(it.SourceApplication), it.TotalBytes
	defer func() {
		if failure != nil {
			e.cs.Cache.Release(c.Parts)
		}
	}()
	var refs []unresolvedHistoryFile
	var blobs []string
	for index, sp := range it.Parts {
		p := &content.Part{Desc: content.PartDescriptor{ID: content.PartID("p" + strconv.Itoa(index+1)), Kind: content.PartRepresentation, MIME: sp.MIME, Size: sp.Size}}
		c.Parts = append(c.Parts, p)
		if sp.Kind == "file" {
			p.Desc.Kind, p.Desc.Name = content.PartFile, sp.Name
		}
		cacheID, cached := strings.CutPrefix(sp.Ref, "cache:")
		switch {
		case sp.Kind == "file" && cached:
			path, ok := e.cs.Cache.Hold(cacheID)
			if !ok {
				return nil, nil, fault.New(fault.ResourceExpired, "cached file content is unavailable")
			}
			p.Cache, p.Path = cacheID, path
		case sp.Kind == "file" && sp.Ref != "":
			p.Desc.Referenced, p.Source = true, content.MissingSource{}
			p.Meta = content.FileMeta{Size: sp.Size, Version: sp.Version}
			refs = append(refs, unresolvedHistoryFile{part: p, key: sp.Ref})
		case sp.Blob != "" || sp.Kind == "file":
			p.Path = filepath.Join(h.Dir, sp.Blob, history.BlobName(sp))
			if err := validateHistoryBlob(p, sp); err != nil {
				return nil, nil, err
			}
			blobs = append(blobs, sp.Blob)
		default:
			p.Data = sp.Inline
		}
		if sp.MIME == directory.MIME && sp.Ref != "" {
			if json.Unmarshal([]byte(sp.Ref), &p.TreeRoots) != nil {
				return nil, nil, fault.New(fault.InvalidArgument, "invalid stored directory roots")
			}
		}
	}
	e.cs.Blobs.Attach(c, blobs)
	return c, refs, nil
}

func validateHistoryBlob(p *content.Part, stored store.HistoryPart) *fault.Error {
	if stored.Kind == "file" {
		return nil // File parts are opened lazily by the reader.
	}
	info, err := os.Stat(p.Path)
	if err != nil {
		return fault.New(fault.ResourceExpired, "the stored content is gone")
	}
	if info.Size() < stored.Size {
		return fault.New(fault.ResourceExpired, "the stored content is damaged")
	}
	if clip.IsOriginalImage(stored.MIME) {
		if info.Size() != stored.Size || !content.ValidOriginalImageDigest(stored.Version) {
			return fault.New(fault.ResourceExpired, "the stored image is damaged")
		}
		p.SHA256 = stored.Version
	}
	return nil
}

// RetainHistoryContent opens a record's content for reading and returns a
// lease on it. The content keeps its blobs alive until released, even if the
// record is deleted meanwhile.
func (e *Node) RetainHistoryContent(ctx context.Context, id HistoryID) (content.Handle, error) {
	return e.retainHistoryContent(ctx, id, false)
}

// RetainHistoryForSend retains a record's content unless its processors prohibited sync.
func (e *Node) RetainHistoryForSend(ctx context.Context, id HistoryID) (content.Handle, error) {
	return e.retainHistoryContent(ctx, id, true)
}

func (e *Node) retainHistoryContent(ctx context.Context, id HistoryID, send bool) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryContent)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	c, lerr := e.loadHistoryContentFor(id, send)
	if lerr != nil {
		return content.Handle{}, lerr
	}
	out := e.cs.Give(c)
	return out, nil
}

// ApplyHistoryRequest names a record to write to the system clipboard, with
// the observation position the host last reported (as for BeginApply).
type ApplyHistoryRequest struct {
	// UserRestore distinguishes explicit history restoration from Action application.
	UserRestore      bool
	HistoryID        HistoryID
	ExpectedEpoch    string
	ExpectedSequence uint64
}

// BeginApplyHistory starts writing a stored record to the host clipboard. It
// shares BeginApply's single slot, host-ability and observation checks and the
// ReportApplyResult protocol, but needs neither network nor enabled sync nor
// trust in the original device: the record is already local. It never reruns
// processors, creates history or syncs.
func (e *Node) BeginApplyHistory(ctx context.Context, req ApplyHistoryRequest) (ApplyTicket, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return ApplyTicket{}, gerr
	}
	defer release()
	if req.HistoryID == "" {
		return ApplyTicket{}, fault.New(fault.InvalidArgument, "HistoryID is required")
	}
	c, lerr := e.loadHistoryContent(req.HistoryID)
	if lerr != nil {
		return ApplyTicket{}, lerr
	}
	defer e.cs.Drop(c) // the ticket's lease holds its own reference
	// Freeze source classification from the selected stored record before taking
	// the application ticket; deletion later does not change the event source.
	item, sourceErr := e.hist.Get(string(req.HistoryID), false)
	if sourceErr != nil {
		return ApplyTicket{}, sourceErr
	}
	return e.beginApply(ctx, ApplyRequest{ExpectedEpoch: req.ExpectedEpoch, ExpectedSequence: req.ExpectedSequence}, c,
		&applyTicket{HistoryID: string(req.HistoryID), Host: applyDetails{userRestore: req.UserRestore, sourceKind: productSource(item.OriginKind)}})
}

func (e *Node) sweepHistory() []string {
	e.hist.Writer.Lock()
	defer e.hist.Writer.Unlock()
	expired, retired := e.hist.ExpireLocked()
	e.hist.DropRetiredBlobs(retired)
	return expired
}

func (e *Node) sweepTick() {
	e.lifetime.Lock()
	if e.lifetime.Phase() != LifecycleRunning {
		e.lifetime.Unlock()
		return
	}
	e.lifetime.Workers.Add(1) // admitted together with Stop, which waits for it
	auditGen := e.auditGeneration()
	e.lifetime.Unlock()
	defer e.lifetime.Workers.Done()
	expired := e.sweepHistory()
	e.auditExpiredHistory(auditGen, expired)
	e.cs.Cache.Reap()
	e.cleanupHistory()
	e.sweepLAN()
	e.lifetime.Lock()
	if len(expired) > 0 {
		e.commitObjsLocked(historyRefs(expired), EventHistory)
	}
	if e.lifetime.Phase() == LifecycleRunning {
		e.hist.Schedule(e.sweepTick)
	}
	e.lifetime.Unlock()
	e.notifyObservers(plugin.EventExpired, expired...)
	e.retryCandidates()
}

func historyRefs(historyIDs []string) []ObjectRef {
	refs := make([]ObjectRef, len(historyIDs))
	for i, id := range historyIDs {
		refs[i] = ObjectRef{Type: "history", ID: id}
	}
	return refs
}

// recordHistoryUsed persists the recent-use timestamp after a stored history
// entry is successfully applied to the host clipboard.
func (e *Node) recordHistoryUsed(id HistoryID) {
	if id == "" || e.hist == nil || e.st == nil {
		return
	}
	if e.hist.Touch(string(id)) {
		e.historyChanged(string(id))
	}
}

// historyChanged announces changed records after their database commit.
func (e *Node) historyChanged(historyIDs ...string) {
	e.lifetime.Lock()
	e.commitObjsLocked(historyRefs(historyIDs), EventHistory)
	e.lifetime.Unlock()
}

func (e *Node) publishHistoryLocked(id HistoryID, evictions []historyEviction) {
	refs := make([]ObjectRef, 1+len(evictions))
	refs[0] = ObjectRef{Type: "history", ID: string(id)}
	for i, eviction := range evictions {
		refs[i+1] = ObjectRef{Type: "history", ID: eviction.ID}
	}
	e.commitObjsLocked(refs, EventHistory)
}

// UpdateItem changes tags and/or expiry of a record when ExpectedRevision
// matches. Content is immutable. Setting the values it already has succeeds
// without a new revision or event.
func (e *Node) UpdateItem(ctx context.Context, req UpdateItemRequest) (HistoryItem, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return HistoryItem{}, gerr
	}
	defer release()
	it, changed, err := e.hist.Update(string(req.ID), req.ExpectedRevision, req.Tags, req.ExpiresAtMs)
	if err != nil {
		return HistoryItem{}, err
	}
	if changed {
		e.historyChanged(string(req.ID))
		e.notifyObservers(plugin.EventUpdated, string(req.ID))
	}
	return toHistoryItem(it), nil
}

// DeleteItem removes a record. Readers, leases and applications that already
// hold its content keep it until they finish; new requests get not_found.
func (e *Node) DeleteItem(ctx context.Context, req DeleteItemRequest) error {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return gerr
	}
	defer release()
	auditGen := e.auditGeneration()
	e.hist.Writer.Lock()
	changes, err := e.hist.DeleteLocked(string(req.ID), req.ExpectedRevision)
	if err == nil {
		e.hist.ReleaseChangesLocked(changes)
	}
	e.hist.Writer.Unlock()
	if err != nil {
		return err
	}
	e.historyChanged(string(req.ID))
	e.notifyObservers(plugin.EventDeleted, string(req.ID))
	e.auditHistoryRemoval(e.auditHistoryTrace(auditGen, req.ID, nil), "")
	return nil
}

func (e *Node) historyItem(it store.HistoryItem) HistoryItem {
	out := toHistoryItem(it)
	for i, p := range it.Parts {
		out.Parts[i].Available = true
		if id, cached := strings.CutPrefix(p.Ref, "cache:"); cached {
			out.Parts[i].Available = e.cs.Cache != nil && e.cs.Cache.Available(id)
		}
	}
	return out
}
