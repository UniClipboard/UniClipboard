package engine

import (
	"context"
	"crypto/sha256"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

type catchupSend struct {
	id         string
	connection string
}

// peerCatchupHost grants the Tailcat adapter access to catch-up policy,
// history and request publication without exposing other Engine state.
type peerCatchupHost struct {
	enter           func(context.Context) (func(), *Error)
	sendRestriction func(store.Binding) string
	candidate       func(context.Context, store.Binding) (store.CatchupCandidate, error)
	remember        func(string, store.Binding, catchupClipboard, plugin.PeerCatchupCandidate) string
	queue           func(context.Context, string, string, plugin.PeerCatchupCandidate, func() (store.Binding, string)) string
	auditDecision   func(DeviceID, string) string
}

func (e *Engine) bindPeerCatchup(b *peerProcBackend) {
	backend := b.id
	b.catchupHost = &peerCatchupHost{
		enter: e.enter,
		sendRestriction: func(binding store.Binding) string {
			return e.catchupSendRestriction(backend, binding)
		},
		candidate: e.catchupCandidate,
		remember: func(peer string, binding store.Binding, clipboard catchupClipboard, candidate plugin.PeerCatchupCandidate) string {
			return e.rememberCatchupRequest(backend, peer, binding, clipboard, candidate)
		},
		queue: func(ctx context.Context, peer, conn string, candidate plugin.PeerCatchupCandidate, qualify func() (store.Binding, string)) string {
			return e.queuePeerCatchup(ctx, backend, peer, conn, candidate, qualify)
		},
		auditDecision: e.auditCatchupDecision,
	}
}

func (b *peerProcBackend) catchupSession(peer, conn, token string) (session, bool) {
	s := b.authority.session(conn)
	if !s.active() || !s.reconnect || s.peerID != peer || !tokenEqual(s.token, token) {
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
	bd, rev, allowed := b.trustedBinding(peer)
	if !allowed || rev != s.trustRev || bd.ID != s.bindingID || bd.AuthRevision != s.bindingAuthRev {
		return session{}, store.Binding{}, "permission_denied"
	}
	return s, bd, ""
}

func (b *peerProcBackend) offerCatchup(ctx context.Context, peer, conn, token string) (plugin.PeerCatchupCandidate, string) {
	host := b.catchupHost
	release, err := host.enter(ctx)
	if err != nil {
		return plugin.PeerCatchupCandidate{}, "session_ended"
	}
	defer release()
	_, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return plugin.PeerCatchupCandidate{}, reason
	}
	if reason := host.sendRestriction(binding); reason != "" {
		host.auditDecision(DeviceID(peer), reason)
		return plugin.PeerCatchupCandidate{}, reason
	}
	c, errLookup := host.candidate(ctx, binding)
	if errLookup != nil {
		host.auditDecision(DeviceID(peer), "failed")
		return plugin.PeerCatchupCandidate{}, "failed"
	}
	if c.ID == "" {
		return plugin.PeerCatchupCandidate{}, "no_candidate"
	}
	return plugin.PeerCatchupCandidate{ID: c.ID, Sequence: c.Sequence}, ""
}

func (b *peerProcBackend) requestCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	host := b.catchupHost
	release, err := host.enter(ctx)
	if err != nil {
		return "session_ended"
	}
	defer release()
	s, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return reason
	}
	return host.remember(peer, binding, s.catchupClipboard, c)
}

func (e *Engine) rememberCatchupRequest(backend PluginID, peer string, binding store.Binding, clipboard catchupClipboard, c plugin.PeerCatchupCandidate) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !binding.SyncEnabled || !e.settings.value.Sync.Enabled || e.lifecycle.life != LifecycleRunning || e.lifecycle.runtime != RuntimeActive {
		return "sync_disabled"
	}
	if !applyBindingReceivePolicy(e.policyLocked(backend), fromStoreBindingPolicy(binding.Policy)).Text {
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
	device := DeviceID(peer)
	e.catchup.remember(device, catchupPending{
		candidateID:         c.ID,
		sourceSequence:      c.Sequence,
		clipboardCheckpoint: clipboard,
		requestTraceID:      e.auditCatchupDecision(device, "requested"),
		expiresAt:           now.Add(e.res.ReceivedTTL),
	}, now)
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
	res := b.queueCatchup(ctx, peer, conn, token, c)
	if res != "accepted" {
		b.catchupHost.auditDecision(DeviceID(peer), res)
	}
	return res
}

func (b *peerProcBackend) queueCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	host := b.catchupHost
	release, err := host.enter(ctx)
	if err != nil {
		return "session_ended"
	}
	defer release()
	return host.queue(ctx, peer, conn, c, func() (store.Binding, string) {
		_, binding, reason := b.catchupBinding(peer, conn, token)
		return binding, reason
	})
}

func (e *Engine) queuePeerCatchup(ctx context.Context, backend PluginID, peer, conn string, c plugin.PeerCatchupCandidate, qualify func() (store.Binding, string)) string {
	e.commitGate.RLock()
	defer e.commitGate.RUnlock()
	binding, reason := qualify()
	if reason != "" {
		return reason
	}
	if reason := e.catchupSendRestriction(backend, binding); reason != "" {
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
	req := submissionCommand{
		origin: OriginClipboard, history: history, reconnectCatchup: true,
		requestID: RequestID(wire.NewID()), backendIDs: []PluginID{backend}, deviceIDs: []DeviceID{DeviceID(peer)},
	}
	trace, attempt := e.auditStartSubmission(e.auditGeneration(), req, body)
	pc := &processedContent{
		c: body, policy: pipelinePolicy{Sync: true}, sendSequence: c.Sequence,
		reconnectCatchup: catchupSend{id: c.ID, connection: conn},
	}
	id, disposition, _, syncErr, commitErr := e.dispatchProcessed(ctx, req, sha256.Sum256([]byte(req.requestID)), pc, trace, attempt)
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
	s := b.authority.session(v.reconnectCatchup.connection)
	if b.catchupHost == nil || !s.active() || s.peerID != peer {
		return newErr(CodeUnavailable, "catch-up request session ended")
	}
	binding, _, ok := b.trustedBinding(peer)
	if !ok || !binding.SyncEnabled {
		return newErr(CodePermissionDenied, "catch-up peer is no longer authorized")
	}
	if b.catchupHost.sendRestriction(binding) != "" {
		return newErr(CodeSyncDisabled, "automatic text sync is paused")
	}
	candidate, err := b.catchupHost.candidate(ctx, binding)
	if err != nil || candidate.ID != v.reconnectCatchup.id || candidate.Sequence != v.sendSeq {
		return newErr(CodeConflict, "catch-up candidate is unavailable")
	}
	return nil
}

func (e *Engine) catchupSendRestriction(backend PluginID, binding store.Binding) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	s := e.settings.value.Sync
	if e.needRunningLocked() != nil || !s.Enabled || !s.Automatic || !binding.SyncEnabled {
		return "sync_disabled"
	}
	if !applyBindingSendPolicy(e.policyLocked(backend), fromStoreBindingPolicy(binding.Policy)).Text {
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
	key := catchupReceiveKey{peer: req.source, sequence: req.sendSeq}
	if result := e.catchup.claimReceive(e.st, key, req.catchupID, req.view, time.Now(), e.res.SyncDedupTTL); result != receiveAdmitted {
		return nil, result
	}
	return func() {
		e.mu.Lock()
		e.catchup.releaseReceive(key)
		e.mu.Unlock()
	}, receiveAdmitted
}

// Listing receipts can inspect this decision without recording or changing it.
func (e *Engine) catchupApplyReasonLocked(r *receipt) string {
	if !r.catchup || r.catchupManualReason != "" {
		return r.catchupManualReason
	}
	current := e.catchup.checkpoint(e.clipboard.version())
	return r.catchupClipboard.deferReason(current)
}

func (e *Engine) deferCatchupApplicationLocked(r *receipt) bool {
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
func (e *Engine) deferCatchupApplicationsLocked() {
	now := time.Now()
	for _, r := range e.receives.items {
		if r.catchup && !r.locked && r.ApplyState == ApplyAvailable && now.Before(r.expires) {
			e.deferCatchupApplicationLocked(r)
		}
	}
}
