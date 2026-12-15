package receive

import (
	"context"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/internal/store"
)

type hedgeIdentity struct{ sender, transfer string }

type hedgeReceive struct {
	view       string
	claim      sync.Mutex
	delivery   Delivery
	ctx        context.Context
	cancel     context.CancelFunc
	auditGen   int64
	catchupKey catchupReceiveKey // Held until all routes and any discard record finish.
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

func (s *Service) hasRecentDedup(k store.DedupKey) (bool, error) {
	return s.st.HasDedup(k, time.Now().UnixMilli(), s.pol.Resources.SyncDedupTTL.Milliseconds())
}

func (s *Service) openHedgeLocked(id hedgeIdentity, view string) (*hedgeReceive, receiveResult) {
	if len(s.hedgeReceives) >= maxHedgeReceives {
		return nil, receiveRejected
	}
	for k := range s.dedupInflight {
		if k.Source == id.sender && k.Transfer == id.transfer {
			return nil, receiveRejected
		}
	}
	commit, discard := hedgeCommitKey(id, view), hedgeDiscardKey(id, view)
	conflict, err := s.st.HasOtherDedupView(commit, discard.View, time.Now().UnixMilli(), s.pol.Resources.SyncDedupTTL.Milliseconds())
	if err != nil {
		return nil, receiveRejected
	}
	if conflict {
		return nil, receiveConflictingView
	}
	seen, commitErr := s.hasRecentDedup(commit)
	cancelled, discardErr := s.hasRecentDedup(discard)
	if commitErr != nil || discardErr != nil {
		return nil, receiveRejected
	}
	if cancelled {
		return nil, receiveExplicitlyDiscarded
	}
	ctx, cancel := context.WithCancel(context.Background())
	d := &hedgeReceive{view: view, ctx: ctx, cancel: cancel, auditGen: s.obs.Generation()}
	if seen {
		d.delivery.Seal()
	}
	if s.hedgeReceives == nil {
		s.hedgeReceives = make(map[hedgeIdentity]*hedgeReceive)
	}
	s.hedgeReceives[id] = d
	return d, receiveAdmitted
}

func (s *Service) claimHedgeLocked(id hedgeIdentity, view string, route uint8, owner *Route) (*hedgeReceive, receiveResult) {
	if owner.Discarded() {
		return nil, receiveExplicitlyDiscarded
	}
	d := s.hedgeReceives[id]
	if d == nil {
		var status receiveResult
		d, status = s.openHedgeLocked(id, view)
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

func (s *Service) releaseHedgeLocked(id hedgeIdentity, d *hedgeReceive) {
	if d.delivery.Releasable() && s.hedgeReceives[id] == d {
		delete(s.hedgeReceives, id)
		if d.catchupKey.sequence != 0 {
			s.catchup.releaseReceive(d.catchupKey)
		}
		d.cancel()
	}
}

func (s *Service) hedgeReplay(t *receiveTicket) (Outcome, error) {
	c := &t.claim
	seen, histCommitted, err := s.st.LookupDedup(c.key, time.Now().UnixMilli(), s.pol.Resources.SyncDedupTTL.Milliseconds())
	discarded, discardErr := s.hasRecentDedup(hedgeDiscardKey(c.identity(), c.hedge.view))
	switch {
	case t.route.Discarded() || discarded:
		return Discarded, errReceiveDiscarded
	case err != nil || discardErr != nil:
		return Unconfirmed, fault.New(api.CodeUnavailable, "receipt unavailable")
	case !seen:
		return Unconfirmed, nil
	}
	if _, _, ok := s.receiveBinding(t); !ok {
		return Unconfirmed, fault.New(api.CodeUnavailable, "receipt unavailable")
	}
	return Confirmed(histCommitted), nil
}

// HedgeResult implements delivery.PeerInbound.
func (s *Service) HedgeResult(peer, transfer, view string) string {
	id := hedgeIdentity{peer, transfer}
	s.rt.Lock()
	d := s.hedgeReceives[id]
	if d != nil {
		s.rt.Unlock()
		if d.view != view {
			return "unknown"
		}
		if !d.claim.TryLock() {
			return "pending"
		}
		defer d.claim.Unlock()
		s.rt.Lock()
	}
	defer s.rt.Unlock()
	if current := s.hedgeReceives[id]; current != nil {
		if current != d {
			return "pending"
		}
		if d.delivery.Discarded() {
			return "discarded"
		}
	}
	if ok, err := s.hasRecentDedup(hedgeCommitKey(id, view)); err == nil && ok {
		return "committed"
	}
	if ok, err := s.hasRecentDedup(hedgeDiscardKey(id, view)); err == nil && ok {
		return "discarded"
	}
	if s.hedgeReceives[id] != nil {
		return "pending"
	}
	return "unknown"
}

func (s *Service) discardHedge(id hedgeIdentity, backend api.PluginID) {
	s.rt.Lock()
	d := s.hedgeReceives[id]
	s.rt.Unlock()
	if d != nil {
		s.discardHedgeClaim(id, d, backend)
	}
}

func (s *Service) discardHedgeClaim(id hedgeIdentity, d *hedgeReceive, backend api.PluginID) {
	s.rt.Lock()
	if !d.delivery.BeginDiscardRecord() {
		s.rt.Unlock()
		return
	}
	d.cancel()
	s.rt.Unlock()
	d.claim.Lock()
	defer d.claim.Unlock()
	defer func() {
		s.rt.Lock()
		d.delivery.EndDiscardRecord()
		s.releaseHedgeLocked(id, d)
		s.rt.Unlock()
	}()
	if seen, err := s.hasRecentDedup(hedgeCommitKey(id, d.view)); err != nil || seen {
		return
	}
	if err := s.st.PutDedup(s.dedupRecord(hedgeDiscardKey(id, d.view))); err != nil {
		s.obs.LogPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backend), "unknown", api.CodeInternal)
	}
	s.sendHedgeNotice(backend, id, d.view, "discarded")
}

func (s *Service) sendHedgeNotice(backend api.PluginID, id hedgeIdentity, view, state string) {
	for peer := range s.links {
		if peer.ID() == backend {
			peer.SendHedgeNotice(id.sender, id.transfer, view, state)
		}
	}
}
