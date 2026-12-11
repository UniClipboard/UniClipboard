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

// markDiscard orders user discard against publication under Engine.mu.
func (d *hedgeReceive) markDiscard() bool {
	if d.committed.Load() {
		return false
	}
	d.discarded.Store(true)
	return true
}

// beginDiscard cancels the routes while a durable discard is being recorded.
func (d *hedgeReceive) beginDiscard() bool {
	if d.discardRecorded || !d.markDiscard() {
		return false
	}
	d.cancel()
	return true
}

func (d *hedgeReceive) markCommitted() {
	d.committed.Store(true)
}

func (s *receiveState) hedge(id hedgeIdentity) *hedgeReceive {
	return s.hedged[id]
}

func (s *receiveState) hedgeCount() int {
	return len(s.hedged)
}

// claimHedge joins an existing claim or checks for a durable outcome before
// opening one. The caller holds Engine.mu through both checks.
func (s *receiveState) claimHedge(id hedgeIdentity, view string, route uint8, open func() (*hedgeReceive, receiveResult)) (*hedgeReceive, receiveResult) {
	d := s.hedge(id)
	if d == nil {
		if s.hedgeCount() >= maxHedgeReceives {
			return nil, receiveRejected
		}
		for k := range s.ordinary {
			if k.Source == id.sender && k.Transfer == id.transfer {
				return nil, receiveRejected
			}
		}
		var result receiveResult
		d, result = open()
		if result != receiveAdmitted {
			return nil, result
		}
		if s.hedged == nil {
			s.hedged = make(map[hedgeIdentity]*hedgeReceive)
		}
		s.hedged[id] = d
	}
	if d.view != view {
		return nil, receiveConflictingView
	}
	if d.discarded.Load() {
		return nil, receiveExplicitlyDiscarded
	}
	if d.routes&route != 0 {
		return nil, receiveInFlight
	}
	d.routes |= route
	return d, receiveAdmitted
}

func (s *receiveState) releaseHedge(id hedgeIdentity, d *hedgeReceive, route uint8) {
	d.routes &^= route
	if s.removeFinishedHedge(id, d) {
		d.cancel()
	}
}

func (s *receiveState) finishHedgeDiscard(id hedgeIdentity, d *hedgeReceive) {
	d.discardRecorded = true
	s.removeFinishedHedge(id, d)
}

func (s *receiveState) removeFinishedHedge(id hedgeIdentity, d *hedgeReceive) bool {
	if d.routes != 0 || (d.discarded.Load() && !d.discardRecorded) || s.hedge(id) != d {
		return false
	}
	delete(s.hedged, id)
	return true
}

func (e *Engine) openHedge(id hedgeIdentity, view string) (*hedgeReceive, receiveResult) {
	commit, discard := hedgeCommitKey(id, view), hedgeDiscardKey(id, view)
	conflict, err := e.st.HasOtherDedupView(commit, discard.View, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
	if err != nil {
		return nil, receiveRejected
	}
	if conflict {
		return nil, receiveConflictingView
	}
	seen, commitErr := e.hasRecentDedup(commit)
	cancelled, discardErr := e.hasRecentDedup(discard)
	if commitErr != nil || discardErr != nil {
		return nil, receiveRejected
	}
	if cancelled {
		return nil, receiveExplicitlyDiscarded
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &hedgeReceive{view: view, ctx: ctx, cancel: cancel, auditGen: e.auditGeneration()}
	if seen {
		d.markCommitted()
	}
	return d, receiveAdmitted
}

func (e *Engine) claimHedge(id hedgeIdentity, view string, route uint8) (*hedgeReceive, func(), receiveResult) {
	e.mu.Lock()
	defer e.mu.Unlock()
	d, result := e.receives.claimHedge(id, view, route, func() (*hedgeReceive, receiveResult) {
		return e.openHedge(id, view)
	})
	if result != receiveAdmitted {
		return nil, nil, result
	}
	return d, func() {
		e.mu.Lock()
		e.receives.releaseHedge(id, d, route)
		e.mu.Unlock()
	}, receiveAdmitted
}

func (e *Engine) hedgeResult(id hedgeIdentity, view string) string {
	e.mu.Lock()
	d := e.receives.hedge(id)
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
	if current := e.receives.hedge(id); current != nil {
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
	if e.receives.hedge(id) != nil {
		return "pending"
	}
	return "unknown"
}

func (e *Engine) discardHedge(id hedgeIdentity, backend PluginID) {
	e.mu.Lock()
	d := e.receives.hedge(id)
	e.mu.Unlock()
	if d != nil {
		e.discardHedgeClaim(id, d, backend)
	}
}

func (e *Engine) discardHedgeClaim(id hedgeIdentity, d *hedgeReceive, backend PluginID) {
	e.mu.Lock()
	if !d.beginDiscard() {
		e.mu.Unlock()
		return
	}
	e.mu.Unlock()
	d.claim.Lock()
	defer d.claim.Unlock()
	defer func() {
		e.mu.Lock()
		e.receives.finishHedgeDiscard(id, d)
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
