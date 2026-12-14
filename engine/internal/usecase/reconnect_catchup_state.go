package usecase

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

type catchupClipboard = operations.CatchupClipboard

// catchupState owns pending requests, receive claims, and the order of competing
// receives. Runtime.Lock serializes this state with receipt and clipboard updates.
type catchupState struct {
	pending           map[ids.Device]catchupPending
	inFlight          map[catchupReceiveKey]struct{}
	receiveGeneration uint64
}

type catchupPending struct {
	candidateID         string
	sourceSequence      uint64
	clipboardCheckpoint catchupClipboard
	requestTraceID      string
	expiresAt           time.Time
}

type catchupReceiveKey struct {
	peer     ids.Device
	sequence uint64
}

func (s *catchupState) checkpoint(epoch string, seq uint64) catchupClipboard {
	return catchupClipboard{Epoch: epoch, Sequence: seq, ReceiveGeneration: s.receiveGeneration}
}

func (s *catchupState) advanceReceive() {
	s.receiveGeneration++
}

func catchupDeferReason(checkpoint, current catchupClipboard) string {
	switch {
	case checkpoint.Epoch == "" || checkpoint.Epoch != current.Epoch:
		return audit.ReasonClipboardBaseline
	case checkpoint.Sequence != current.Sequence:
		return audit.ReasonLocalClipboardChanged
	case checkpoint.ReceiveGeneration != current.ReceiveGeneration:
		return audit.ReasonSuperseded
	default:
		return ""
	}
}

func (s *catchupState) remember(peer ids.Device, request catchupPending, now time.Time) {
	if s.pending == nil {
		s.pending = make(map[ids.Device]catchupPending)
	}
	for sourceDevice, old := range s.pending {
		if !now.Before(old.expiresAt) {
			delete(s.pending, sourceDevice)
		}
	}
	if previous := s.request(peer, request.sourceSequence, now); previous.candidateID == request.candidateID {
		request.clipboardCheckpoint = previous.clipboardCheckpoint
	}
	s.pending[peer] = request
}

func (s *catchupState) request(peer ids.Device, sourceSequence uint64, now time.Time) catchupPending {
	request := s.pending[peer]
	if request.sourceSequence == sourceSequence && now.Before(request.expiresAt) {
		return request
	}
	return catchupPending{}
}

func (s *catchupState) forget(peer ids.Device) {
	delete(s.pending, peer)
}

func (s *catchupState) claimReceive(st *store.Store, key catchupReceiveKey, candidateID, view string, now time.Time, ttl time.Duration) receiveResult {
	if candidateID != "" && s.request(key.peer, key.sequence, now).candidateID != candidateID {
		return receiveSuperseded
	}
	if _, busy := s.inFlight[key]; busy {
		return receiveInFlight
	}
	seen, historyCommitted, err := st.LookupPeerDelivery(string(key.peer), key.sequence, view, now.Add(-ttl).UnixMilli())
	if err != nil {
		return receiveRejected
	}
	if seen {
		if !historyCommitted {
			return receiveAlreadyProcessed
		}
		return receiveLogicalDuplicate
	}
	if candidateID != "" {
		seq, err := st.PeerReceiveSequence(string(key.peer))
		if err != nil {
			return receiveRejected
		}
		if seq >= key.sequence {
			return receiveSuperseded
		}
	}
	if s.inFlight == nil {
		s.inFlight = make(map[catchupReceiveKey]struct{})
	}
	s.inFlight[key] = struct{}{}
	return receiveAdmitted
}

func (s *catchupState) releaseReceive(key catchupReceiveKey) {
	delete(s.inFlight, key)
}

func (req receiveRequest) catchupVersionedText() bool {
	return req.backend == BackendTailcat && req.channel == "" && !req.ephemeral && req.sendSeq != 0 &&
		req.sendIntent == wire.SendIntentAutomatic && len(req.parts) == 1 && !req.parts[0].file && req.parts[0].mime == clip.Text
}

func (e *Node) claimCatchupReceive(req receiveRequest, sequencedText bool) (func(), receiveResult) {
	if !sequencedText {
		if req.catchupID != "" {
			return nil, receiveRejected
		}
		return nil, receiveAdmitted
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	key := catchupReceiveKey{peer: req.source, sequence: req.sendSeq}
	if result := e.catchup.claimReceive(e.st, key, req.catchupID, req.view, time.Now(), e.res.SyncDedupTTL); result != receiveAdmitted {
		return nil, result
	}
	return func() {
		e.lifetime.Lock()
		e.catchup.releaseReceive(key)
		e.lifetime.Unlock()
	}, receiveAdmitted
}

func (e *Node) catchupApplyReasonLocked(r *receipt) string {
	if !r.catchup || r.catchupManualReason != "" {
		return r.catchupManualReason
	}
	current := e.catchup.checkpoint(e.clipboardLifecycle.Checkpoint())
	return catchupDeferReason(r.catchupClipboard, current)
}

func (e *Node) deferCatchupApplicationLocked(r *receipt) bool {
	if r.catchupManualReason != "" {
		return true
	}
	reason := e.catchupApplyReasonLocked(r)
	if reason == "" {
		return false
	}
	r.catchupManualReason = reason
	e.auditCatchupApplyDeferred(r.auditTraceID, reason)
	return true
}

func (e *Node) deferCatchupApplicationsLocked() {
	now := time.Now()
	for _, r := range e.inbox.Items() {
		if r.catchup && r.ApplyState.Candidate(r.expires, now) {
			e.deferCatchupApplicationLocked(r)
		}
	}
}
