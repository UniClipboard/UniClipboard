package delivery

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/policy"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
)

func (b *PeerBackend) catchupSession(peer, conn, token string) (devices.Session[operations.CatchupClipboard], bool) {
	s, err := b.Authenticated(conn, token)
	if err != nil || !s.Active() || !s.Reconnect || s.Peer != peer {
		return devices.Session[operations.CatchupClipboard]{}, false
	}
	return s, true
}

func (b *PeerBackend) canQueryCatchup(peer, conn, token string) bool {
	_, ok := b.catchupSession(peer, conn, token)
	return ok
}

func (b *PeerBackend) catchupBinding(peer, conn, token string) (devices.Session[operations.CatchupClipboard], store.Binding, string) {
	s, ok := b.catchupSession(peer, conn, token)
	if !ok {
		return devices.Session[operations.CatchupClipboard]{}, store.Binding{}, "session_ended"
	}
	bd, rev, allowed := b.TrustedBinding(peer)
	if !allowed || rev != s.Trust || bd.ID != s.Binding || bd.AuthRevision != s.BindingRevision {
		return devices.Session[operations.CatchupClipboard]{}, store.Binding{}, "permission_denied"
	}
	return s, bd, ""
}

func (b *PeerBackend) offerCatchup(ctx context.Context, peer, conn, token string) (plugin.PeerCatchupCandidate, string) {
	s := b.s
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return plugin.PeerCatchupCandidate{}, "session_ended"
	}
	defer release()
	_, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return plugin.PeerCatchupCandidate{}, reason
	}
	if reason := b.catchupSendRestriction(binding); reason != "" {
		s.obs.RecordCatchupDecision(peer, reason)
		return plugin.PeerCatchupCandidate{}, reason
	}
	c, errLookup := s.CatchupCandidate(ctx, binding)
	if errLookup != nil {
		s.obs.RecordCatchupDecision(peer, "failed")
		return plugin.PeerCatchupCandidate{}, "failed"
	}
	if c.ID == "" {
		return plugin.PeerCatchupCandidate{}, "no_candidate"
	}
	return plugin.PeerCatchupCandidate{ID: c.ID, Sequence: c.Sequence}, ""
}

func (b *PeerBackend) requestCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	s := b.s
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return "session_ended"
	}
	defer release()
	sess, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return reason
	}
	s.rt.Lock()
	if !binding.SyncEnabled || !s.pol.Settings.Sync.Enabled || !s.rt.Active() {
		s.rt.Unlock()
		return "sync_disabled"
	}
	if !policy.ForBinding(s.pol.BackendPolicyLocked(b.id), policy.Receive, binding.Policy).Text {
		s.rt.Unlock()
		return "policy_blocked"
	}
	seq, serr := s.st.PeerReceiveSequence(peer)
	switch {
	case serr != nil:
		s.rt.Unlock()
		return "failed"
	case seq == c.Sequence:
		s.rt.Unlock()
		return "already_received"
	case seq > c.Sequence:
		s.rt.Unlock()
		return "superseded"
	}
	now := time.Now()
	expiresAt := now.Add(s.pol.Resources.ReceivedTTL)
	s.rt.Unlock()

	traceID := s.obs.RecordCatchupDecision(peer, "requested")
	s.inbound.RememberCatchup(api.DeviceID(peer), c.ID, c.Sequence, sess.Baseline, traceID, expiresAt)
	return "requested"
}

func (s *Service) reportCatchupLookup(peer, result string, elapsed time.Duration) {
	s.obs.LogReconnectCatchup(result, elapsed)
	switch result {
	case "timeout", "write_failed", "failed", "policy_blocked", "permission_denied", "sync_disabled":
		s.obs.RecordCatchupDecision(peer, result)
	}
}

func (b *PeerBackend) resendCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	res := b.queueCatchup(ctx, peer, conn, token, c)
	if res != "accepted" {
		b.s.obs.RecordCatchupDecision(peer, res)
	}
	return res
}

func (b *PeerBackend) queueCatchup(ctx context.Context, peer, conn, token string, c plugin.PeerCatchupCandidate) string {
	s := b.s
	release, err := s.rt.Admit(ctx, lifecycle.AdmitMutation)
	if err != nil {
		return "session_ended"
	}
	defer release()
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	_, binding, reason := b.catchupBinding(peer, conn, token)
	if reason != "" {
		return reason
	}
	if reason := b.catchupSendRestriction(binding); reason != "" {
		return reason
	}
	candidate, serr := s.CatchupCandidate(ctx, binding)
	if serr != nil {
		return "failed"
	}
	if candidate.ID != c.ID || candidate.Sequence != c.Sequence {
		return "candidate_unavailable"
	}
	hid := api.HistoryID(candidate.HistoryID)
	body, failure := s.hist.LoadContent(string(hid), true)
	if failure != nil {
		return "candidate_unavailable"
	}
	defer s.cs.Drop(body)
	req := DispatchRequest{
		Origin: api.OriginClipboard, HistoryID: hid, ReconnectCatchup: true,
		RequestID: api.RequestID(wire.NewID()), BackendIDs: []api.PluginID{b.id}, DeviceIDs: []api.DeviceID{api.DeviceID(peer)},
		AuditTrigger: audit.TriggerReconnectCatchup,
	}
	trace, attempt := s.obs.StartSubmission(s.obs.Generation(), "local_system", "observe", hid, body)
	payload := DispatchPayload{
		Content: body, Sync: true, SendSequence: c.Sequence,
		ReconnectCatchup: CatchupSend{ID: c.ID, Connection: conn},
	}
	prepared, commitErr := s.PrepareDispatch(ctx, req, &payload, trace, attempt, false)
	if prepared.OperationID != "" {
		return "accepted"
	}
	disposition, syncErr := prepared.Disposition, prepared.SyncError
	if commitErr != nil {
		disposition, syncErr = api.SyncFailed, commitErr
	}
	s.obs.RecordSyncSkipped(trace, attempt, req.AuditTrigger, disposition, syncErr, "")
	return "failed"
}

func (b *PeerBackend) authorizeCatchupSend(ctx context.Context, peer string, v BackendView) *fault.Error {
	if v.ReconnectCatchup.ID == "" {
		return nil
	}
	s, _ := b.Snapshot(v.ReconnectCatchup.Connection)
	current := s.Peer == peer && s.Active()
	if !current {
		return fault.New(api.CodeUnavailable, "catch-up request session ended")
	}
	binding, _, ok := b.TrustedBinding(peer)
	if !ok || !binding.SyncEnabled {
		return fault.New(api.CodePermissionDenied, "catch-up peer is no longer authorized")
	}
	if b.catchupSendRestriction(binding) != "" {
		return fault.New(api.CodeSyncDisabled, "automatic text sync is paused")
	}
	candidate, err := b.s.CatchupCandidate(ctx, binding)
	if err != nil || candidate.ID != v.ReconnectCatchup.ID || candidate.Sequence != v.SendSeq {
		return fault.New(api.CodeConflict, "catch-up candidate is unavailable")
	}
	return nil
}

func (b *PeerBackend) catchupSendRestriction(binding store.Binding) string {
	s := b.s
	s.rt.Lock()
	defer s.rt.Unlock()
	sy := s.pol.Settings.Sync
	if s.rt.NeedRunningLocked() != nil || !sy.Enabled || !sy.Automatic || !binding.SyncEnabled {
		return "sync_disabled"
	}
	if !policy.OutboundP2P(sy) || !policy.ForBinding(s.pol.BackendPolicyLocked(b.id), policy.Send, binding.Policy).Text {
		return "policy_blocked"
	}
	return ""
}
