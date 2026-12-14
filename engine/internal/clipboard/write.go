package clipboard

import (
	"crypto/sha256"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
)

const maxCopyID = 128

type ApplyToken string
type ApplyState string

const (
	Available ApplyState = "available"
	Applying  ApplyState = "applying"
	Applied   ApplyState = "applied"
	Failed    ApplyState = "failed"
	Deferred  ApplyState = "deferred"
)

// An applying receipt remains visible past its deadline. It must not arm
// another expiry timer until invalidation or completion releases it.
func (a ApplyState) Candidate(expires, now time.Time) bool {
	return a == Available && now.Before(expires)
}

type ApplyResult[L ~string] struct {
	Token           ApplyToken
	Outcome         ApplyState
	BaselineLeaseID L
	Epoch           string
	Sequence        uint64
	CopyID          string `json:",omitempty"`
	ErrorCode       string
}

func (r ApplyResult[L]) Validate() *fault.Error {
	switch r.Outcome {
	case Applied, Failed, Deferred:
	default:
		return fault.New(fault.InvalidArgument, "unknown outcome")
	}
	if r.Token == "" || len(r.ErrorCode) > 64 || len(r.CopyID) > maxCopyID || (r.CopyID != "" && r.Outcome != Applied) {
		return fault.New(fault.InvalidArgument, "invalid apply result")
	}
	return nil
}

func (r ApplyResult[L]) identity() [sha256.Size]byte {
	return sha256.Sum256([]byte(string(r.Outcome) + "\x00" + string(r.BaselineLeaseID) + "\x00" + r.Epoch + "\x00" +
		strconv.FormatUint(r.Sequence, 10) + "\x00" + r.ErrorCode + "\x00" + r.CopyID))
}

// Host keeps receipt and instrumentation references with their originating
// write. No reference to them survives in the replay or ordering state.
type Write[T any] struct {
	Host          T
	Token         ApplyToken
	HistoryID     string
	InvalidatedAt time.Time
	changed       bool
	automaticPeer string
	sendSequence  uint64
}

func (w *Write[T]) Invalidated() bool { return !w.InvalidatedAt.IsZero() }

type writes[T any] struct {
	active *Write[T]
	last   struct {
		token   ApplyToken
		params  [sha256.Size]byte
		restore string
	}
	autoApplied map[string]uint64
}

func (s *writes[T]) Current() *Write[T] { return s.active }

// CheckWrite is shared by history and received content. A host without an
// observer quotes the empty epoch and has no sequence.
func (s *State[L, T]) CheckWrite(ability string, paused bool, epoch string, sequence uint64) *fault.Error {
	switch ability {
	case "available":
	case "permission_required":
		return fault.New(fault.PermissionDenied, "the system denies writing the clipboard")
	case "unavailable":
		return fault.Retryable(fault.New(fault.Unavailable, "the host cannot write the clipboard now"))
	default:
		return fault.New(fault.Unsupported, "the host cannot write the clipboard")
	}
	switch {
	case paused:
		return fault.New(fault.SyncDisabled, "sync is paused")
	case s.active != nil:
		return fault.New(fault.InUse, "another application is under way")
	case epoch != s.epoch || (epoch != "" && sequence != s.sequence):
		return fault.New(fault.Conflict, "the clipboard changed since the last observation")
	}
	return nil
}

// Begin follows CheckWrite under the same publication lock, once the
// receipt, content and independent lease have been acquired.
func (s *writes[T]) Begin(w *Write[T], token ApplyToken, peer string, sequence uint64) {
	w.Token, w.automaticPeer, w.sendSequence = token, peer, sequence
	s.active = w
}

// Invalidate releases the receipt immediately but leaves the slot occupied.
// Pausing sync alone does not prevent writing an already local history item.
func (s *writes[T]) Invalidate(syncPaused bool) *Write[T] {
	w := s.active
	if w == nil || w.Invalidated() || syncPaused && w.HistoryID != "" {
		return nil
	}
	w.InvalidatedAt = time.Now()
	return w
}

// A matching replay has no effects and requires no live read-back lease.
func (s *State[L, T]) Reporting(r ApplyResult[L]) (*Write[T], *fault.Error) {
	if s.active != nil && s.active.Token == r.Token {
		return s.active, nil
	}
	if s.last.token == r.Token && s.last.params == r.identity() {
		return nil, nil
	}
	return nil, fault.New(fault.Conflict, "that apply token is not current")
}

type Completion struct {
	State      ApplyState
	Diagnostic string
	Code       fault.Code
}

func (s *State[L, T]) Finish(r ApplyResult[L], key string) (Completion, *fault.Error) {
	w := s.active
	s.active = nil
	s.last.token, s.last.params, s.last.restore = w.Token, r.identity(), ""

	var conflict *fault.Error
	if r.Outcome == Applied && (w.changed || w.Invalidated() || r.Epoch != s.epoch || (r.Epoch != "" && r.Sequence <= s.sequence)) {
		conflict = fault.New(fault.Conflict, "the clipboard changed while the content was being applied")
	}
	switch {
	case w.Invalidated():
		return Completion{Diagnostic: "cancelled", Code: fault.Cancelled}, conflict
	case conflict != nil:
		return Completion{Failed, "failed", fault.Conflict}, conflict
	case r.Outcome == Failed:
		code := fault.Code(r.ErrorCode)
		if code == "" {
			code = fault.Internal
		}
		return Completion{Failed, "failed", code}, nil
	case r.Outcome == Deferred:
		return Completion{Deferred, "deferred", fault.Code(r.ErrorCode)}, nil
	}

	if r.Epoch != "" {
		s.observations = observations{epoch: r.Epoch, sequence: r.Sequence, baseline: snapshot{key: key, copyID: r.CopyID}}
	}
	if w.automaticPeer != "" && w.sendSequence > s.autoApplied[w.automaticPeer] {
		if s.autoApplied == nil {
			s.autoApplied = make(map[string]uint64)
		}
		s.autoApplied[w.automaticPeer] = w.sendSequence
	}
	s.last.restore = w.HistoryID
	return Completion{Applied, "succeeded", ""}, nil
}

func (s *writes[T]) AppliedAfter(peer string, sequence uint64) bool {
	return s.autoApplied[peer] > sequence
}

func (s *writes[T]) ForgetPeer(peer string) { delete(s.autoApplied, peer) }

// TakeRestore consumes permission even when sync is disabled or fails.
// Replaying the last report cannot grant a second dispatch.
func (s *writes[T]) TakeRestore(token ApplyToken) (string, *fault.Error) {
	if token != s.last.token || s.last.restore == "" {
		return "", fault.New(fault.Conflict, "no successful unsent history restore for this token")
	}
	history := s.last.restore
	s.last.restore = ""
	return history, nil
}
