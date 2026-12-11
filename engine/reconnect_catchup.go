package engine

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

// The checkpoint uses local clipboard observations and receive order only.
type catchupClipboard struct {
	epoch             string
	sequence          uint64
	receiveGeneration uint64
}

type catchupPending struct {
	id        string
	sequence  uint64
	clipboard catchupClipboard
	traceID   string
	expires   time.Time
}

type catchupSend struct {
	id         string
	connection string
}

type catchupReceiveKey struct {
	peer     DeviceID
	sequence uint64
}

func (e *Engine) catchupClipboardLocked() catchupClipboard {
	return catchupClipboard{e.obs.epoch, e.obs.seq, e.receiveGeneration}
}

func (e *Engine) catchupApplyReasonLocked(checkpoint catchupClipboard) string {
	if checkpoint.epoch == "" || checkpoint.epoch != e.obs.epoch {
		return "clipboard_baseline_unavailable"
	}
	if checkpoint.sequence != e.obs.seq {
		return "local_clipboard_changed"
	}
	if checkpoint.receiveGeneration != e.receiveGeneration {
		return "superseded"
	}
	return ""
}

func (b *peerProcBackend) catchupSession(peer, conn, token string) (session, bool) {
	b.am.Lock()
	defer b.am.Unlock()
	s := b.sess[conn]
	if s == nil || !s.connected || !s.reconnect || !s.ended.IsZero() || s.peerID != peer ||
		subtle.ConstantTimeCompare([]byte(s.token), []byte(token)) != 1 {
		return session{}, false
	}
	return *s, true
}

func (b *peerProcBackend) canQueryCatchup(peer, conn, token string) bool {
	_, ok := b.catchupSession(peer, conn, token)
	return ok
}

func (b *peerProcBackend) catchupBinding(peer, conn, token string) (session, store.Binding, string) {
	s, ok := b.catchupSession(peer, conn, token)
	if !ok {
		return session{}, store.Binding{}, "session_ended"
	}
	bd, rev, allowed := b.trustedBinding(peer)
	if !allowed || rev != s.trustRev || bd.ID != s.bindingID || bd.AuthRevision != s.bindingAuthRev {
		return session{}, store.Binding{}, "permission_denied"
	}
	return s, bd, ""
}

func (b *peerProcBackend) offerCatchup(ctx context.Context, peer, conn, token string) (plugin.PeerCatchupCandidate, string) {
	e := b.e
	release, err := e.enter(ctx)
	if err != nil {
		return plugin.PeerCatchupCandidate{}, "session_ended"
	}
	defer release()
	_, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return plugin.PeerCatchupCandidate{}, reason
	}
	if reason := b.catchupSendRestriction(binding); reason != "" {
		e.auditCatchupDecision(DeviceID(peer), reason)
		return plugin.PeerCatchupCandidate{}, reason
	}
	c, errLookup := e.catchupCandidate(ctx, binding)
	if errLookup != nil {
		e.auditCatchupDecision(DeviceID(peer), "failed")
		return plugin.PeerCatchupCandidate{}, "failed"
	}
	if c.ID == "" {
		return plugin.PeerCatchupCandidate{}, "no_candidate"
	}
	return plugin.PeerCatchupCandidate{ID: c.ID, Sequence: c.Sequence}, ""
}

func (b *peerProcBackend) requestCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	e := b.e
	release, err := e.enter(ctx)
	if err != nil {
		return "session_ended"
	}
	defer release()
	s, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return reason
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !binding.SyncEnabled || !e.settings.Value.Sync.Enabled || e.life != LifecycleRunning || e.runtime != RuntimeActive {
		return "sync_disabled"
	}
	if !applyBindingReceivePolicy(e.policyLocked(b.id), fromStoreBindingPolicy(binding.Policy)).Text {
		return "policy_blocked"
	}
	seq, serr := e.st.PeerReceiveSequence(peer)
	switch {
	case serr != nil:
		return "failed"
	case seq == c.Sequence:
		return "already_received"
	case seq > c.Sequence:
		return "superseded"
	}
	now := time.Now()
	if e.catchupPending == nil {
		e.catchupPending = make(map[DeviceID]catchupPending)
	}
	for id, old := range e.catchupPending {
		if !now.Before(old.expires) {
			delete(e.catchupPending, id)
		}
	}
	device := DeviceID(peer)
	clipboard := s.catchupClipboard
	if previous := e.catchupRequestLocked(device, c.Sequence); previous.id == c.ID {
		clipboard = previous.clipboard
	}
	e.catchupPending[device] = catchupPending{
		id: c.ID, sequence: c.Sequence, clipboard: clipboard, traceID: e.auditCatchupDecision(device, "requested"),
		expires: now.Add(e.res.ReceivedTTL),
	}
	return "requested"
}

func (e *Engine) reportCatchupLookup(peer, result string, elapsed time.Duration) {
	e.logReconnectCatchup(result, elapsed)
	switch result {
	case "timeout", "write_failed", "failed", "policy_blocked", "permission_denied", "sync_disabled":
		e.auditCatchupDecision(DeviceID(peer), result)
	}
}

func (b *peerProcBackend) resendCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	e := b.e
	res := b.queueCatchup(ctx, peer, conn, token, c)
	if res != "accepted" {
		e.auditCatchupDecision(DeviceID(peer), res)
	}
	return res
}

func (b *peerProcBackend) queueCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	e := b.e
	release, err := e.enter(ctx)
	if err != nil {
		return "session_ended"
	}
	defer release()
	e.commitGate.RLock()
	defer e.commitGate.RUnlock()
	_, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return reason
	}
	if reason := b.catchupSendRestriction(binding); reason != "" {
		return reason
	}
	candidate, serr := e.catchupCandidate(ctx, binding)
	if serr != nil {
		return "failed"
	}
	if candidate.ID != c.ID || candidate.Sequence != c.Sequence {
		return "candidate_unavailable"
	}
	history := HistoryID(candidate.HistoryID)
	body, failure := e.loadHistoryContentFor(history, true)
	if failure != nil {
		return "candidate_unavailable"
	}
	defer e.cs.unref(body)
	req := SubmitRequest{
		Origin: OriginClipboard, history: history, reconnectCatchup: true,
		RequestID: RequestID(wire.NewID()), BackendIDs: []PluginID{b.id}, DeviceIDs: []DeviceID{DeviceID(peer)},
	}
	trace, attempt := e.auditStartSubmission(e.auditGeneration(), req, body)
	pc := &processedContent{
		c: body, policy: pipelinePolicy{Sync: true}, sendSequence: c.Sequence,
		reconnectCatchup: catchupSend{id: c.ID, connection: conn},
	}
	id, disposition, _, syncErr, commitErr := e.dispatchProcessed(ctx, req, sha256.Sum256([]byte(req.RequestID)), pc, trace, attempt)
	if id != "" {
		return "accepted"
	}
	if commitErr != nil {
		disposition, syncErr = SyncFailed, commitErr
	}
	e.auditRecordSyncSkipped(trace, attempt, req, disposition, syncErr, "")
	return "failed"
}

func (b *peerProcBackend) authorizeCatchupSend(ctx context.Context, peer string, v backendView) *Error {
	if v.reconnectCatchup.id == "" {
		return nil
	}
	b.am.Lock()
	s := b.sess[v.reconnectCatchup.connection]
	current := s != nil && s.peerID == peer && s.connected && s.ended.IsZero()
	b.am.Unlock()
	if !current {
		return newErr(CodeUnavailable, "catch-up request session ended")
	}
	binding, _, ok := b.trustedBinding(peer)
	if !ok || !binding.SyncEnabled {
		return newErr(CodePermissionDenied, "catch-up peer is no longer authorized")
	}
	if b.catchupSendRestriction(binding) != "" {
		return newErr(CodeSyncDisabled, "automatic text sync is paused")
	}
	candidate, err := b.e.catchupCandidate(ctx, binding)
	if err != nil || candidate.ID != v.reconnectCatchup.id || candidate.Sequence != v.sendSeq {
		return newErr(CodeConflict, "catch-up candidate is unavailable")
	}
	return nil
}

func (b *peerProcBackend) catchupSendRestriction(binding store.Binding) string {
	e := b.e
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.settings.Value.Sync
	if e.needRunningLocked() != nil || !s.Enabled || !s.Automatic || !binding.SyncEnabled {
		return "sync_disabled"
	}
	if !applyBindingSendPolicy(e.policyLocked(b.id), fromStoreBindingPolicy(binding.Policy)).Text {
		return "policy_blocked"
	}
	return ""
}

// Different attempts have different wire IDs so Relay receipts can still
// authenticate the exact envelope. The local claim covers their shared version.
func (req receiveRequest) catchupVersionedText() bool {
	return req.backend == BackendTailcat && req.channel == "" && !req.ephemeral && req.sendSeq != 0 &&
		req.sendIntent == wire.SendIntentAutomatic && len(req.parts) == 1 && !req.parts[0].file && req.parts[0].mime == clip.Text
}

func (e *Engine) claimCatchupReceive(req receiveRequest, sequencedText bool) (func(), receiveResult) {
	if !sequencedText {
		if req.catchupID != "" {
			return nil, receiveRejected
		}
		return nil, receiveAdmitted
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if req.catchupID != "" && e.catchupRequestLocked(req.source, req.sendSeq).id != req.catchupID {
		return nil, receiveSuperseded
	}
	key := catchupReceiveKey{peer: req.source, sequence: req.sendSeq}
	if _, busy := e.catchupInFlight[key]; busy {
		return nil, receiveInFlight
	}
	seen, err := e.st.PeerReceivedSequence(string(req.source), req.sendSeq, req.view)
	if err != nil {
		return nil, receiveRejected
	}
	if seen {
		// The existing receipt applies to another wire transfer. Discard
		// this body without claiming a commit for its different envelope.
		return nil, receiveLogicalDuplicate
	}
	if req.catchupID != "" {
		seq, seqErr := e.st.PeerReceiveSequence(string(req.source))
		if seqErr != nil {
			return nil, receiveRejected
		}
		if seq >= req.sendSeq {
			return nil, receiveSuperseded
		}
	}
	if e.catchupInFlight == nil {
		e.catchupInFlight = make(map[catchupReceiveKey]struct{})
	}
	e.catchupInFlight[key] = struct{}{}
	return func() {
		e.mu.Lock()
		delete(e.catchupInFlight, key)
		e.mu.Unlock()
	}, receiveAdmitted
}

func (e *Engine) catchupRequestLocked(peer DeviceID, seq uint64) catchupPending {
	request := e.catchupPending[peer]
	if request.sequence == seq && time.Now().Before(request.expires) {
		return request
	}
	return catchupPending{}
}

func (e *Engine) catchupManualOnlyLocked(r *receipt) bool {
	if !r.catchup {
		return false
	}
	if r.catchupManualReason == "" {
		if reason := e.catchupApplyReasonLocked(r.catchupClipboard); reason != "" {
			r.catchupManualReason = reason
			e.auditCatchupApplyDeferred(r.auditTraceID, reason)
		}
	}
	return r.catchupManualReason != ""
}
