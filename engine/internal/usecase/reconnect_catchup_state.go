package usecase

import (
	"time"

	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
)

// catchupState owns pending requests, receive claims, and the order of competing
// receives. Engine.mu serializes this state with receipt and clipboard updates.
type catchupState struct {
	pending           map[ids.Device]catchupPending
	inFlight          map[catchupReceiveKey]struct{}
	receiveGeneration uint64
}

// catchupPending records the receiver's request for a remote candidate.
// catchupState keeps at most one pending request per source device.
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

// The checkpoint uses local clipboard observations and receive order only.
type catchupClipboard struct {
	epoch             string
	sequence          uint64
	receiveGeneration uint64
}

func (s *catchupState) checkpoint(epoch string, seq uint64) catchupClipboard {
	return catchupClipboard{epoch, seq, s.receiveGeneration}
}

func (s *catchupState) advanceReceive() {
	s.receiveGeneration++
}

func (checkpoint catchupClipboard) deferReason(current catchupClipboard) string {
	switch {
	case checkpoint.epoch == "" || checkpoint.epoch != current.epoch:
		return audit.ReasonClipboardBaseline
	case checkpoint.sequence != current.sequence:
		return audit.ReasonLocalClipboardChanged
	case checkpoint.receiveGeneration != current.receiveGeneration:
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

// A receive claim covers the shared source version across wire attempts. The
// transport still authenticates and acknowledges its own envelope.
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
