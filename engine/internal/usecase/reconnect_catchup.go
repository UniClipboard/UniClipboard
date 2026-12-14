package usecase

import (
	"context"
	"time"

	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"

	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

type catchupSend = delivery.CatchupSend

func (b *peerProcBackend) catchupSession(peer, conn, token string) (session, bool) {
	s, err := b.Authenticated(conn, token)
	if err != nil || !s.Active() || !s.Reconnect || s.Peer != peer {
		return session{}, false
	}
	return s, true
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
	bd, rev, allowed := b.TrustedBinding(peer)
	if !allowed || rev != s.Trust || bd.ID != s.Binding || bd.AuthRevision != s.BindingRevision {
		return session{}, store.Binding{}, "permission_denied"
	}
	return s, bd, ""
}

func (b *peerProcBackend) offerCatchup(ctx context.Context, peer, conn, token string) (plugin.PeerCatchupCandidate, string) {
	e := b.e
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return plugin.PeerCatchupCandidate{}, "session_ended"
	}
	defer release()
	_, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return plugin.PeerCatchupCandidate{}, reason
	}
	if reason := b.catchupSendRestriction(binding); reason != "" {
		e.auditCatchupDecision(ids.Device(peer), reason)
		return plugin.PeerCatchupCandidate{}, reason
	}
	c, errLookup := e.catchupCandidate(ctx, binding)
	if errLookup != nil {
		e.auditCatchupDecision(ids.Device(peer), "failed")
		return plugin.PeerCatchupCandidate{}, "failed"
	}
	if c.ID == "" {
		return plugin.PeerCatchupCandidate{}, "no_candidate"
	}
	return plugin.PeerCatchupCandidate{ID: c.ID, Sequence: c.Sequence}, ""
}

func (b *peerProcBackend) requestCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	e := b.e
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return "session_ended"
	}
	defer release()
	s, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return reason
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if !binding.SyncEnabled || !e.settings.Sync.Enabled || !e.lifetime.Active() {
		return "sync_disabled"
	}
	if !e.policyLocked(b.id).ForBinding(syncpolicy.Receive, binding.Policy).Text {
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
	device := ids.Device(peer)
	e.catchup.remember(device, catchupPending{
		candidateID:         c.ID,
		sourceSequence:      c.Sequence,
		clipboardCheckpoint: s.Baseline,
		requestTraceID:      e.auditCatchupDecision(device, "requested"),
		expiresAt:           now.Add(e.res.ReceivedTTL),
	}, now)
	return "requested"
}

func (e *Node) reportCatchupLookup(peer, result string, elapsed time.Duration) {
	e.logReconnectCatchup(result, elapsed)
	switch result {
	case "timeout", "write_failed", "failed", "policy_blocked", "permission_denied", "sync_disabled":
		e.auditCatchupDecision(ids.Device(peer), result)
	}
}

func (b *peerProcBackend) resendCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	e := b.e
	res := b.queueCatchup(ctx, peer, conn, token, c)
	if res != "accepted" {
		e.auditCatchupDecision(ids.Device(peer), res)
	}
	return res
}

func (b *peerProcBackend) queueCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	e := b.e
	release, err := e.lifetime.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return "session_ended"
	}
	defer release()
	e.lifetime.Commits.RLock()
	defer e.lifetime.Commits.RUnlock()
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
	body, failure := e.hist.LoadContent(string(history), true)
	if failure != nil {
		return "candidate_unavailable"
	}
	defer e.cs.Drop(body)
	req := SubmitRequest{
		Origin: OriginClipboard, history: history, reconnectCatchup: true,
		RequestID: RequestID(wire.NewID()), BackendIDs: []ids.Plugin{b.id}, DeviceIDs: []ids.Device{ids.Device(peer)},
	}
	trace, attempt := e.auditStartSubmission(e.auditGeneration(), req, body)
	pc := &processedContent{
		c: body, policy: pipelinePolicy{Sync: true}, sendSequence: c.Sequence,
		reconnectCatchup: catchupSend{ID: c.ID, Connection: conn},
	}
	id, disposition, _, syncErr, commitErr := e.prepareDispatch(ctx, req, pc, trace, attempt, nil)
	if id != "" {
		return "accepted"
	}
	if commitErr != nil {
		disposition, syncErr = SyncFailed, commitErr
	}
	e.auditRecordSyncSkipped(trace, attempt, req, disposition, syncErr, "")
	return "failed"
}

func (b *peerProcBackend) authorizeCatchupSend(ctx context.Context, peer string, v backendView) *fault.Error {
	if v.ReconnectCatchup.ID == "" {
		return nil
	}
	s, _ := b.Snapshot(v.ReconnectCatchup.Connection)
	current := s.Peer == peer && s.Active()
	if !current {
		return fault.New(fault.Unavailable, "catch-up request session ended")
	}
	binding, _, ok := b.TrustedBinding(peer)
	if !ok || !binding.SyncEnabled {
		return fault.New(fault.PermissionDenied, "catch-up peer is no longer authorized")
	}
	if b.catchupSendRestriction(binding) != "" {
		return fault.New(fault.SyncDisabled, "automatic text sync is paused")
	}
	candidate, err := b.e.catchupCandidate(ctx, binding)
	if err != nil || candidate.ID != v.ReconnectCatchup.ID || candidate.Sequence != v.SendSeq {
		return fault.New(fault.Conflict, "catch-up candidate is unavailable")
	}
	return nil
}

func (b *peerProcBackend) catchupSendRestriction(binding store.Binding) string {
	e := b.e
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	s := e.settings.Sync
	if e.needRunningLocked() != nil || !s.Enabled || !s.Automatic || !binding.SyncEnabled {
		return "sync_disabled"
	}
	if !e.policyLocked(b.id).ForBinding(syncpolicy.Send, binding.Policy).Text {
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

// Listing receipts can inspect this decision without recording or changing it.
func (e *Node) catchupApplyReasonLocked(r *receipt) string {
	if !r.catchup || r.catchupManualReason != "" {
		return r.catchupManualReason
	}
	current := e.catchup.checkpoint(e.clipboardLifecycle.Checkpoint())
	return r.catchupClipboard.deferReason(current)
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

// A later clipboard change or receive can make an available receipt manual-only.
func (e *Node) deferCatchupApplicationsLocked() {
	now := time.Now()
	for _, r := range e.inbox.Items() {
		if r.catchup && r.ApplyState.Candidate(r.expires, now) {
			e.deferCatchupApplicationLocked(r)
		}
	}
}
