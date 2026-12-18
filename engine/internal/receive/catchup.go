package receive

import (
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

type catchupState struct {
	pending           map[api.DeviceID]catchupPending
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
	peer     api.DeviceID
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

func (s *catchupState) remember(peer api.DeviceID, request catchupPending, now time.Time) {
	if s.pending == nil {
		s.pending = make(map[api.DeviceID]catchupPending)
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

func (s *catchupState) request(peer api.DeviceID, sourceSequence uint64, now time.Time) catchupPending {
	request := s.pending[peer]
	if request.sourceSequence == sourceSequence && now.Before(request.expiresAt) {
		return request
	}
	return catchupPending{}
}

func (s *catchupState) forget(peer api.DeviceID) {
	delete(s.pending, peer)
}

func (s *catchupState) claimReceive(st *store.Store, owner *catchupReceiveKey, key catchupReceiveKey, candidateID, view string, now time.Time, ttl time.Duration) receiveResult {
	if candidateID != "" && s.request(key.peer, key.sequence, now).candidateID != candidateID {
		return receiveSuperseded
	}
	// Only routes admitted to the same verified hedge share an owner.
	if *owner == key {
		return receiveAdmitted
	}
	if owner.sequence != 0 {
		return receiveRejected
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
	*owner = key
	return receiveAdmitted
}

func (s *catchupState) releaseReceive(key catchupReceiveKey) {
	delete(s.inFlight, key)
}

// Both authenticated transports carry the same device sequence. A LAN
// commit must retire a cross-network catch-up for that copy, and vice versa.
func sequencedPeer(backend api.PluginID) bool {
	return backend == api.LANInstance || backend == api.BackendTailcat
}

func (req ReceiveRequest) catchupVersionedText() bool {
	return sequencedPeer(req.Backend) && req.Channel == "" && !req.Ephemeral && req.SendSeq != 0 &&
		req.SendIntent == wire.SendIntentAutomatic && len(req.Parts) == 1 && !req.Parts[0].File && req.Parts[0].MIME == clip.Text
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
		if r.Catchup && clipboard.ApplyCandidate(r.ApplyState, r.Expires, now) {
			s.deferCatchupApplicationLocked(r)
		}
	}
}
