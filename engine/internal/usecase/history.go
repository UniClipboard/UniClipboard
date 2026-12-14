package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

type (
	HistoryKind       = history.Kind
	HistoryOriginKind = history.OriginKind
	preparedHistory   = history.Prepared
)

const (
	HistoryDirectory          = history.Directory
	HistoryDirectoryReference = history.DirectoryReference
	HistoryText               = history.Text
	HistoryImage              = history.Image
	HistoryFiles              = history.Files

	OriginKindLocalSystem  = history.LocalSystem
	OriginKindRemoteDevice = history.RemoteDevice
	OriginKindAction       = history.Action
	OriginKindExplicit     = history.Explicit
	OriginKindExternal     = history.External
	OriginKindMigration    = history.Migration
)

// ImportContent stores content so it can be sent and returns a lease.
func (e *Node) ImportContent(ctx context.Context, in content.Input) (content.Handle, error) {
	release, gerr := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if gerr != nil {
		return content.Handle{}, gerr
	}
	defer release()
	return e.importContent(ctx, in)
}

func (e *Node) importContent(ctx context.Context, in content.Input) (content.Handle, error) {
	e.lifetime.Lock()
	limit := e.settings.Limits.MaxTotalBytes
	e.lifetime.Unlock()
	return e.cs.Import(ctx, in, limit, e.evictHistory, e.deliv.WantsClipboardFileImageNow)
}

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

func (e *Node) commitPreparedHistoryLocked(ctx context.Context, pc *processedContent, prepared *preparedHistory, dedup *store.Dedup, detachRepBlobs bool) ([]historyEviction, *fault.Error) {
	evictions, err := e.hist.CommitPreparedLocked(ctx, e.retentionLocked(), pc.c, prepared, dedup, detachRepBlobs)
	if err != nil {
		return nil, err
	}
	pc.policy.Tags = prepared.Item.Tags
	return evictions, nil
}

func (e *Node) loadHistoryContent(id HistoryID) (*content.Object, *fault.Error) {
	return e.hist.LoadContent(string(id), false)
}

// ApplyHistoryRequest names a record to write to the system clipboard.
type ApplyHistoryRequest struct {
	UserRestore      bool
	HistoryID        HistoryID
	ExpectedEpoch    string
	ExpectedSequence uint64
}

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
	defer e.cs.Drop(c)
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
	e.lifetime.Workers.Add(1)
	auditGen := e.auditGeneration()
	e.lifetime.Unlock()
	defer e.lifetime.Workers.Done()
	expired := e.sweepHistory()
	e.auditExpiredHistory(auditGen, expired)
	e.cs.Cache.Reap()
	e.cleanupHistory()
	e.deliv.SweepLAN()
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

func (e *Node) recordHistoryUsed(id HistoryID) {
	if id == "" || e.hist == nil || e.st == nil {
		return
	}
	if e.hist.Touch(string(id)) {
		e.historyChanged(string(id))
	}
}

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
