package clipboard

import (
	"cmp"
	"crypto/sha256"
	"strconv"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/fault"
)

const maxCopyID = 128

// An applying receipt remains visible past its deadline. It must not arm
// another expiry timer until invalidation or completion releases it.
func ApplyCandidate(a api.ApplyState, expires, now time.Time) bool {
	return a == api.ApplyAvailable && now.Before(expires)
}

func validateApplyResult(r api.ApplyResult) *fault.Error {
	switch r.Outcome {
	case api.ApplyOutcomeApplied, api.ApplyOutcomeFailed, api.ApplyOutcomeDeferred:
	default:
		return fault.New(api.CodeInvalidArgument, "unknown outcome")
	}
	if r.Token == "" || len(r.ErrorCode) > 64 || len(r.CopyID) > maxCopyID || (r.CopyID != "" && r.Outcome != api.ApplyOutcomeApplied) {
		return fault.New(api.CodeInvalidArgument, "invalid apply result")
	}
	return nil
}

func applyIdentity(r api.ApplyResult) [sha256.Size]byte {
	return sha256.Sum256([]byte(string(r.Outcome) + "\x00" + string(r.BaselineLeaseID) + "\x00" + r.Epoch + "\x00" +
		strconv.FormatUint(r.Sequence, 10) + "\x00" + r.ErrorCode + "\x00" + r.CopyID))
}

// Host keeps receipt and instrumentation references with their originating
// write. No reference to them survives in the replay or ordering state.
type Write struct {
	Host          ApplyDetails
	Token         api.ApplyToken
	HistoryID     string
	fileImage     bool
	restoreOrigin api.DeviceID
	InvalidatedAt time.Time
	changed       bool
	automaticPeer string
	sendSequence  uint64
}

func (w *Write) Invalidated() bool { return !w.InvalidatedAt.IsZero() }

type writes struct {
	active *Write
	last   struct {
		token   api.ApplyToken
		params  [sha256.Size]byte
		restore string
		origin  api.DeviceID
	}
	autoApplied map[string]uint64
}

func (s *writes) Current() *Write { return s.active }

// CheckWrite is shared by history and received content. A host without an
// observer quotes the empty epoch and has no sequence.
func (s *State) CheckWrite(ability api.Ability, paused bool, epoch string, sequence uint64) *fault.Error {
	switch ability {
	case api.AbilityAvailable:
	case api.AbilityPermissionRequired:
		return fault.New(api.CodePermissionDenied, "the system denies writing the clipboard")
	case api.AbilityUnavailable:
		return fault.Retryable(fault.New(api.CodeUnavailable, "the host cannot write the clipboard now"))
	default:
		return fault.New(api.CodeUnsupported, "the host cannot write the clipboard")
	}
	switch {
	case paused:
		return fault.New(api.CodeSyncDisabled, "sync is paused")
	case s.active != nil:
		return fault.New(api.CodeInUse, "another application is under way")
	case epoch != s.epoch || (epoch != "" && sequence != s.sequence):
		return fault.New(api.CodeConflict, "the clipboard changed since the last observation")
	}
	return nil
}

// Begin follows CheckWrite under the same publication lock, once the
// receipt, content and independent lease have been acquired.
func (s *writes) Begin(w *Write, token api.ApplyToken, peer string, sequence uint64) {
	w.Token, w.automaticPeer, w.sendSequence = token, peer, sequence
	s.active = w
}

// Invalidate releases the receipt immediately but leaves the slot occupied.
// Pausing sync alone does not prevent writing an already local history item.
func (s *writes) Invalidate(syncPaused bool) *Write {
	w := s.active
	if w == nil || w.Invalidated() || syncPaused && w.HistoryID != "" {
		return nil
	}
	w.InvalidatedAt = time.Now()
	return w
}

// A matching replay has no effects and requires no live read-back lease.
func (s *State) Reporting(r api.ApplyResult) (*Write, *fault.Error) {
	if s.active != nil && s.active.Token == r.Token {
		return s.active, nil
	}
	if s.last.token == r.Token && s.last.params == applyIdentity(r) {
		return nil, nil
	}
	return nil, fault.New(api.CodeConflict, "that apply token is not current")
}

type Completion struct {
	State      api.ApplyState
	Diagnostic string
	Code       api.Code
}

func (s *State) Finish(r api.ApplyResult, key string) (Completion, *fault.Error) {
	w := s.active
	s.active = nil
	s.last.token, s.last.params = w.Token, applyIdentity(r)
	s.last.restore, s.last.origin = "", ""

	var conflict *fault.Error
	if r.Outcome == api.ApplyOutcomeApplied && (w.changed || w.Invalidated() || r.Epoch != s.epoch || (r.Epoch != "" && r.Sequence <= s.sequence)) {
		conflict = fault.New(api.CodeConflict, "the clipboard changed while the content was being applied")
	}
	switch {
	case w.Invalidated():
		return Completion{Diagnostic: "cancelled", Code: api.CodeCancelled}, conflict
	case conflict != nil:
		return Completion{api.ApplyFailed, "failed", api.CodeConflict}, conflict
	case r.Outcome == api.ApplyOutcomeFailed:
		return Completion{api.ApplyFailed, "failed", cmp.Or(api.Code(r.ErrorCode), api.CodeInternal)}, nil
	case r.Outcome == api.ApplyOutcomeDeferred:
		return Completion{api.ApplyDeferred, "deferred", api.Code(r.ErrorCode)}, nil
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
	// A repeat can update the row's device before the host consumes this token.
	if !w.fileImage {
		s.last.restore, s.last.origin = w.HistoryID, w.restoreOrigin
	}
	return Completion{api.ApplyApplied, "succeeded", ""}, nil
}

func (s *writes) AppliedAfter(peer string, sequence uint64) bool {
	return s.autoApplied[peer] > sequence
}

func (s *writes) ForgetPeer(peer string) { delete(s.autoApplied, peer) }

// TakeRestore consumes permission even when sync is disabled or fails.
// Replaying the last report cannot grant a second dispatch.
func (s *writes) TakeRestore(token api.ApplyToken) (string, api.DeviceID, *fault.Error) {
	if token != s.last.token || s.last.restore == "" {
		return "", "", fault.New(api.CodeConflict, "no successful unsent history restore for this token")
	}
	history, origin := s.last.restore, s.last.origin
	s.last.restore, s.last.origin = "", ""
	return history, origin, nil
}
