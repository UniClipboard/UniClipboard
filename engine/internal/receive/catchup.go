package receive

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

type catchupState struct {
	pending           map[ids.Device]catchupPending
	inFlight          map[catchupReceiveKey]struct{}
	receiveGeneration uint64
}

type catchupPending struct {
	candidateID         string
	sourceSequence      uint64
	clipboardCheckpoint operations.CatchupClipboard
	requestTraceID      string
	expiresAt           time.Time
}

type catchupReceiveKey struct {
	peer     ids.Device
	sequence uint64
}

func (s *catchupState) checkpoint(epoch string, seq uint64) operations.CatchupClipboard {
	return operations.CatchupClipboard{Epoch: epoch, Sequence: seq, ReceiveGeneration: s.receiveGeneration}
}

func (s *catchupState) advanceReceive() {
	s.receiveGeneration++
}

func catchupDeferReason(checkpoint, current operations.CatchupClipboard) string {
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

func (req ReceiveRequest) catchupVersionedText() bool {
	return req.Backend == delivery.BackendTailcat && req.Channel == "" && !req.Ephemeral && req.SendSeq != 0 &&
		req.SendIntent == wire.SendIntentAutomatic && len(req.Parts) == 1 && !req.Parts[0].File && req.Parts[0].MIME == clip.Text
}

func (s *Service) claimCatchupReceive(req ReceiveRequest, sequencedText bool) (func(), receiveResult) {
	if !sequencedText {
		if req.CatchupID != "" {
			return nil, receiveRejected
		}
		return nil, receiveAdmitted
	}
	s.rt.Lock()
	defer s.rt.Unlock()
	key := catchupReceiveKey{peer: req.Source, sequence: req.SendSeq}
	if result := s.catchup.claimReceive(s.st, key, req.CatchupID, req.View, time.Now(), s.pol.Resources.SyncDedupTTL); result != receiveAdmitted {
		return nil, result
	}
	return func() {
		s.rt.Lock()
		s.catchup.releaseReceive(key)
		s.rt.Unlock()
	}, receiveAdmitted
}

func (s *Service) catchupApplyReasonLocked(r *Receipt) string {
	if !r.Catchup || r.CatchupManualReason != "" {
		return r.CatchupManualReason
	}
	current := s.catchup.checkpoint(s.clip.CheckpointLocked())
	return catchupDeferReason(r.CatchupClipboard, current)
}

func (s *Service) deferCatchupApplicationLocked(r *Receipt) bool {
	if r.CatchupManualReason != "" {
		return true
	}
	reason := s.catchupApplyReasonLocked(r)
	if reason == "" {
		return false
	}
	r.CatchupManualReason = reason
	s.obs.RecordCatchupApplyDeferred(r.AuditTraceID, reason)
	return true
}

// DeferCatchupApplicationsLocked implements clipboard.ReceiptSource.
func (s *Service) DeferCatchupApplicationsLocked() {
	now := time.Now()
	for _, r := range s.inbox.Items() {
		if r.Catchup && r.ApplyState.Candidate(r.Expires, now) {
			s.deferCatchupApplicationLocked(r)
		}
	}
}
