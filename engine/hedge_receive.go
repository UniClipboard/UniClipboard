package engine

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

type hedgeIdentity struct{ sender, transfer string }

type hedgeReceive struct {
	view            string
	routes          uint8 // guarded by Engine.mu
	discardRecorded bool  // guarded by Engine.mu
	claim           sync.Mutex
	discarded       atomic.Bool
	committed       atomic.Bool
	ctx             context.Context
	cancel          context.CancelFunc
	auditGen        int64
}

const (
	hedgeReceiveP2P   uint8 = 1
	hedgeReceiveRelay uint8 = 2
	maxHedgeReceives        = 64
	hedgeViewPrefix         = "hedge:"
)

func hedgeCommitKey(id hedgeIdentity, view string) store.DedupKey {
	return store.DedupKey{Source: id.sender, Transfer: id.transfer, View: hedgeViewPrefix + view}
}

func hedgeDiscardKey(id hedgeIdentity, view string) store.DedupKey {
	return store.DedupKey{Source: id.sender, Transfer: id.transfer, View: "hedge-discard:" + view}
}

func (e *Engine) hasRecentDedup(k store.DedupKey) (bool, error) {
	return e.st.HasDedup(k, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
}

func (e *Engine) claimHedge(id hedgeIdentity, view string, route uint8) (*hedgeReceive, func(), receiveResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.receives.hedged[id]
	if d == nil {
		if len(e.receives.hedged) >= maxHedgeReceives {
			return nil, nil, receiveRejected
		}
		for k := range e.receives.ordinary {
			if k.Source == id.sender && k.Transfer == id.transfer {
				return nil, nil, receiveRejected
			}
		}
		commit, discard := hedgeCommitKey(id, view), hedgeDiscardKey(id, view)
		conflict, err := e.st.HasOtherDedupView(commit, discard.View, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
		if err != nil {
			return nil, nil, receiveRejected
		}
		if conflict {
			return nil, nil, receiveConflictingView
		}
		seen, commitErr := e.hasRecentDedup(commit)
		cancelled, discardErr := e.hasRecentDedup(discard)
		if commitErr != nil || discardErr != nil {
			return nil, nil, receiveRejected
		}
		if cancelled {
			return nil, nil, receiveExplicitlyDiscarded
		}
		ctx, cancel := context.WithCancel(context.Background())
		d = &hedgeReceive{view: view, ctx: ctx, cancel: cancel, auditGen: e.auditGeneration()}
		d.committed.Store(seen)
		if e.receives.hedged == nil {
			e.receives.hedged = make(map[hedgeIdentity]*hedgeReceive)
		}
		e.receives.hedged[id] = d
	}
	if d.view != view {
		return nil, nil, receiveConflictingView
	}
	if d.discarded.Load() {
		return nil, nil, receiveExplicitlyDiscarded
	}
	if d.routes&route != 0 {
		return nil, nil, receiveInFlight
	}
	d.routes |= route
	return d, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		d.routes &^= route
		if d.routes == 0 && (!d.discarded.Load() || d.discardRecorded) {
			delete(e.receives.hedged, id)
			d.cancel()
		}
	}, receiveAdmitted
}

func (e *Engine) hedgeResult(id hedgeIdentity, view string) string {
	e.mu.Lock()
	d := e.receives.hedged[id]
	if d != nil {
		e.mu.Unlock()
		if d.view != view {
			return "unknown"
		}
		if !d.claim.TryLock() {
			return "pending"
		}
		defer d.claim.Unlock()
		e.mu.Lock()
	}
	defer e.mu.Unlock()
	if current := e.receives.hedged[id]; current != nil {
		if current != d {
			return "pending"
		}
		if d.discarded.Load() {
			return "discarded"
		}
	}
	if ok, err := e.hasRecentDedup(hedgeCommitKey(id, view)); err == nil && ok {
		return "committed"
	}
	if ok, err := e.hasRecentDedup(hedgeDiscardKey(id, view)); err == nil && ok {
		return "discarded"
	}
	if e.receives.hedged[id] != nil {
		return "pending"
	}
	return "unknown"
}

func (e *Engine) discardHedge(id hedgeIdentity, backend PluginID) {
	e.mu.Lock()
	d := e.receives.hedged[id]
	e.mu.Unlock()
	if d != nil {
		e.discardHedgeClaim(id, d, backend)
	}
}

func (e *Engine) discardHedgeClaim(id hedgeIdentity, d *hedgeReceive, backend PluginID) {
	e.mu.Lock()
	if d.committed.Load() || d.discardRecorded {
		e.mu.Unlock()
		return
	}
	d.discarded.Store(true)
	d.cancel()
	e.mu.Unlock()
	d.claim.Lock()
	defer d.claim.Unlock()
	defer func() {
		e.mu.Lock()
		d.discardRecorded = true
		if d.routes == 0 && e.receives.hedged[id] == d {
			delete(e.receives.hedged, id)
		}
		e.mu.Unlock()
	}()
	if seen, err := e.hasRecentDedup(hedgeCommitKey(id, d.view)); err != nil || seen {
		return
	}
	if err := e.st.PutDedup(e.dedupRecord(hedgeDiscardKey(id, d.view))); err != nil {
		e.logPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backend), "unknown", CodeInternal)
	}
	e.sendHedgeNotice(backend, id, d.view, "discarded")
}

func (e *Engine) sendHedgeNotice(backend PluginID, id hedgeIdentity, view, state string) {
	e.mu.Lock()
	backends := append([]*peerProcBackend(nil), e.pluginRegistry.peerBackends...)
	e.mu.Unlock()
	for _, b := range backends {
		if b.id != backend {
			continue
		}
		bridge, ok := b.pb.(hedgeBridge)
		if !ok {
			return
		}
		for _, s := range b.liveTargets() {
			if s.peerID == id.sender && b.hedgeAuthorized(s) {
				bridge.SendHedgeControl(s.peerID, s.conn, wire.HedgeControl{ID: id.transfer, View: view, State: state})
			}
		}
	}
}
