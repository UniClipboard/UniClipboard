package usecase

import (
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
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

func (e *Node) loadHistoryContent(id HistoryID) (*content.Object, *fault.Error) {
	return e.hist.LoadContent(string(id), false)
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

func (e *Node) historyChanged(historyIDs ...string) {
	e.lifetime.Lock()
	e.commitObjsLocked(historyRefs(historyIDs), EventHistory)
	e.lifetime.Unlock()
}
