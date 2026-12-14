package usecase

import (
	"context"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

type hedgeIdentity struct{ sender, transfer string }

type hedgeReceive struct {
	view     string
	claim    sync.Mutex
	delivery receive.Delivery
	ctx      context.Context
	cancel   context.CancelFunc
	auditGen int64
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

func (e *Node) hasRecentDedup(k store.DedupKey) (bool, error) {
	return e.st.HasDedup(k, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
}

func (e *Node) openHedgeLocked(id hedgeIdentity, view string) (*hedgeReceive, receiveResult) {
	if len(e.hedgeReceives) >= maxHedgeReceives {
		return nil, receiveRejected
	}
	for k := range e.dedupInflight {
		if k.Source == id.sender && k.Transfer == id.transfer {
			return nil, receiveRejected
		}
	}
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
		d.delivery.Seal()
	}
	if e.hedgeReceives == nil {
		e.hedgeReceives = make(map[hedgeIdentity]*hedgeReceive)
	}
	e.hedgeReceives[id] = d
	return d, receiveAdmitted
}

func (e *Node) claimHedgeLocked(id hedgeIdentity, view string, route uint8, owner *receive.Route) (*hedgeReceive, receiveResult) {
	if owner.Discarded() {
		return nil, receiveExplicitlyDiscarded
	}
	d := e.hedgeReceives[id]
	if d == nil {
		var status receiveResult
		d, status = e.openHedgeLocked(id, view)
		if status != receiveAdmitted {
			return nil, status
		}
	}
	if d.view != view {
		return nil, receiveConflictingView
	}
	if d.delivery.Discarded() {
		return nil, receiveExplicitlyDiscarded
	}
	if !owner.Join(&d.delivery, route) {
		return nil, receiveInFlight
	}
	return d, receiveAdmitted
}

// Keep a discarded claim visible until the discard record has been attempted.
func (e *Node) releaseHedgeLocked(id hedgeIdentity, d *hedgeReceive) {
	if d.delivery.Releasable() && e.hedgeReceives[id] == d {
		delete(e.hedgeReceives, id)
		d.cancel()
	}
}

// Check the durable proof under the shared claim after body validation.
// Replays still require a trusted and enabled binding on this backend.
func (e *Node) hedgeReplay(t *receiveTicket) (receive.Outcome, error) {
	c := &t.claim
	seen, history, err := e.st.LookupDedup(c.key, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
	discarded, discardErr := e.hasRecentDedup(hedgeDiscardKey(c.identity(), c.hedge.view))
	switch {
	case t.route.Discarded() || discarded:
		return receive.Discarded, errReceiveDiscarded
	case err != nil || discardErr != nil:
		return receive.Unconfirmed, fault.New(fault.Unavailable, "receipt unavailable")
	case !seen:
		return receive.Unconfirmed, nil
	}
	if _, _, ok := e.receiveBinding(t); !ok {
		return receive.Unconfirmed, fault.New(fault.Unavailable, "receipt unavailable")
	}
	return receive.Confirmed(history), nil
}

func (e *Node) hedgeResult(id hedgeIdentity, view string) string {
	e.lifetime.Lock()
	d := e.hedgeReceives[id]
	if d != nil {
		e.lifetime.Unlock()
		if d.view != view {
			return "unknown"
		}
		if !d.claim.TryLock() {
			return "pending"
		}
		defer d.claim.Unlock()
		e.lifetime.Lock()
	}
	defer e.lifetime.Unlock()
	if current := e.hedgeReceives[id]; current != nil {
		if current != d {
			return "pending"
		}
		if d.delivery.Discarded() {
			return "discarded"
		}
	}
	if ok, err := e.hasRecentDedup(hedgeCommitKey(id, view)); err == nil && ok {
		return "committed"
	}
	if ok, err := e.hasRecentDedup(hedgeDiscardKey(id, view)); err == nil && ok {
		return "discarded"
	}
	if e.hedgeReceives[id] != nil {
		return "pending"
	}
	return "unknown"
}

func (e *Node) discardHedge(id hedgeIdentity, backend ids.Plugin) {
	e.lifetime.Lock()
	d := e.hedgeReceives[id]
	e.lifetime.Unlock()
	if d != nil {
		e.discardHedgeClaim(id, d, backend)
	}
}

func (e *Node) discardHedgeClaim(id hedgeIdentity, d *hedgeReceive, backend ids.Plugin) {
	e.lifetime.Lock()
	if !d.delivery.BeginDiscardRecord() {
		e.lifetime.Unlock()
		return
	}
	d.cancel()
	e.lifetime.Unlock()
	d.claim.Lock()
	defer d.claim.Unlock()
	defer func() {
		e.lifetime.Lock()
		d.delivery.EndDiscardRecord()
		e.releaseHedgeLocked(id, d)
		e.lifetime.Unlock()
	}()
	if seen, err := e.hasRecentDedup(hedgeCommitKey(id, d.view)); err != nil || seen {
		return
	}
	if err := e.st.PutDedup(e.dedupRecord(hedgeDiscardKey(id, d.view))); err != nil {
		e.logPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backend), "unknown", fault.Internal)
	}
	e.sendHedgeNotice(backend, id, d.view, "discarded")
}

func (e *Node) sendHedgeNotice(backend ids.Plugin, id hedgeIdentity, view, state string) {
	e.lifetime.Lock()
	backends := append([]*peerProcBackend(nil), e.peerProcs...)
	e.lifetime.Unlock()
	for _, b := range backends {
		if b.id != backend {
			continue
		}
		bridge, ok := b.pb.(hedgeBridge)
		if !ok {
			return
		}
		for _, s := range b.LiveTargets() {
			if s.Peer == id.sender && b.hedgeAuthorized(s) {
				bridge.SendHedgeControl(s.Peer, s.Connection, wire.HedgeControl{ID: id.transfer, View: view, State: state})
			}
		}
	}
}
