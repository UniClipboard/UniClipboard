package engine

import (
	"time"

	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
)

// catchupState owns pending requests, receive claims, and the order of competing
// receives. Engine.mu serializes this state with receipt and clipboard updates.
type catchupState struct {
	pending           map[DeviceID]catchupPending
	inFlight          map[catchupReceiveKey]struct{}
	receiveGeneration uint64
}

type catchupPending struct {
	id        string
	sequence  uint64
	clipboard catchupClipboard
	traceID   string
	expires   time.Time
}

type catchupReceiveKey struct {
	peer     DeviceID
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

func (s *catchupState) remember(peer DeviceID, request catchupPending, now time.Time) {
	if s.pending == nil {
		s.pending = make(map[DeviceID]catchupPending)
	}
	for id, old := range s.pending {
		if !now.Before(old.expires) {
			delete(s.pending, id)
		}
	}
	if previous := s.request(peer, request.sequence, now); previous.id == request.id {
		request.clipboard = previous.clipboard
	}
	s.pending[peer] = request
}

func (s *catchupState) request(peer DeviceID, sequence uint64, now time.Time) catchupPending {
	request := s.pending[peer]
	if request.sequence == sequence && now.Before(request.expires) {
		return request
	}
	return catchupPending{}
}

func (s *catchupState) forget(peer DeviceID) {
	delete(s.pending, peer)
}

// A receive claim covers the shared source version across wire attempts. The
// transport still authenticates and acknowledges its own envelope.
func (s *catchupState) claimReceive(st *store.Store, key catchupReceiveKey, candidateID, view string, now time.Time) receiveResult {
	if candidateID != "" && s.request(key.peer, key.sequence, now).id != candidateID {
		return receiveSuperseded
	}
	if _, busy := s.inFlight[key]; busy {
		return receiveInFlight
	}
	seen, err := st.PeerReceivedSequence(string(key.peer), key.sequence, view)
	if err != nil {
		return receiveRejected
	}
	if seen {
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
