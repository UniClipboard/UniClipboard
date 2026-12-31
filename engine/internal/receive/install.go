package receive

import (
	"errors"
	"os"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

var errReceiveHashMismatch = fault.New(api.CodeInvalidState, "relay clip hash mismatch")

// Done is the completion boundary for channels and temporary transfers.
func (a *Admission) Done(snap clip.Snapshot, dir string, ok bool) {
	a.finish(snap, dir, ok, nil)
}

func (a *Admission) fail(dir string, cause error) {
	a.finish(clip.Snapshot{}, dir, false, cause)
}

func (a *Admission) finishBody(snap clip.Snapshot, dir string, err error) (Outcome, error) {
	if err == nil && !a.ticket.route.Discarded() && snap.Hash() != a.ticket.sendView {
		err = errReceiveHashMismatch
	}
	if a.ticket.route.Discarded() || errors.Is(err, errReceiveDiscarded) {
		a.fail(dir, errReceiveDiscarded)
		return Discarded, nil
	}
	if err != nil {
		a.fail(dir, err)
		return Unconfirmed, err
	}
	return a.finish(snap, dir, true, nil), nil
}

func (a *Admission) finish(snap clip.Snapshot, dir string, ok bool, cause error) Outcome {
	a.once.Do(func() {
		t, s := &a.ticket, a.svc
		defer t.claim.release(s)
		if d := t.claim.hedge; d != nil && ok {
			d.claim.Lock()
			defer d.claim.Unlock()
			replay, err := s.hedgeReplay(t)
			if err != nil || replay != Unconfirmed {
				a.outcome = replay
				s.deliverReceive(t, snap, dir, false, err)
				return
			}
		}
		a.outcome = s.deliverReceive(t, snap, dir, ok, cause)
	})
	return a.outcome
}

func (t *receiveTicket) peer() api.DeviceID {
	if t.channel != "" {
		return ""
	}
	return t.source
}

func (t *receiveTicket) origin() plugins.PipelineOrigin {
	if t.channel != "" {
		return plugins.PipelineOrigin{Kind: "external", PluginID: string(t.backend)}
	}
	return plugins.PipelineOrigin{Kind: "remote_device", DeviceID: t.source}
}

func (s *Service) receiveRunningLocked(t *receiveTicket) bool {
	return s.rt.Active() && s.rt.Run() == t.runCtx && t.workCtx.Err() == nil
}

func (s *Service) deliverReceive(t *receiveTicket, snap clip.Snapshot, dir string, ok bool, cause error) Outcome {
	outcome, code := api.DiagnosticResult("failed"), api.CodeInternal
	defer func() { s.finishReceiveTrace(t, outcome, code) }()
	defer func() { t.reservation.Release(dir) }()

	s.rt.Lock()
	running, enabled := s.receiveRunningLocked(t), s.pol.Settings.Sync.Enabled
	s.rt.Unlock()
	switch {
	case !running:
		outcome, code = "cancelled", api.CodeCancelled
		return Unconfirmed
	case !enabled:
		outcome, code = "policy_filtered", ""
		return Unconfirmed
	case !ok:
		outcome, code = observability.ReceiveFailureOutcome(cause)
		return Unconfirmed
	}
	c, err := s.receiveContent(t, snap, dir)
	if err == nil {
		err = t.reservation.Adopt(t.workCtx, c)
	}
	if err != nil {
		outcome, code = observability.DiagnosticOutcome(err)
		return Unconfirmed
	}
	if len(c.Parts) == 0 {
		outcome, code = "policy_filtered", ""
		return Unconfirmed
	}

	dir = "" // content references now own the staging directory
	echo := s.clip.EchoFromPeer(c, t.peer(), t.ephemeral)
	processed, err := s.pipeline.ProcessContent(t.workCtx, plugins.PipelineReceived, c, t.origin())
	if err != nil {
		outcome, code = observability.DiagnosticOutcome(err)
		return Unconfirmed
	}
	defer s.cs.Drop(processed.Content)
	result, err := s.commitReceive(t, processed, snap.Files, echo)
	outcome, code = observability.DiagnosticOutcome(err)
	return result
}

func (s *Service) receiveBinding(t *receiveTicket) (store.Binding, uint64, bool) {
	b, revision, ok := devices.TrustedBinding(s.st, string(t.source), string(t.backend))
	return b, revision, ok && b.SyncEnabled
}

func (s *Service) authorizeReceiveLocked(t *receiveTicket, rc *Receipt) bool {
	if !s.receiveRunningLocked(t) || !s.pol.Settings.Sync.Enabled || t.route.Discarded() ||
		s.pol.BackendPolicyLocked(t.backend) != t.backendPolicy {
		return false
	}
	switch {
	case t.ephemeral:
		return true
	case t.channel != "":
		ch, err := s.st.Channel(t.channel)
		rc.AutoApply = ch.AutoApply
		return err == nil && ch.Enabled && api.PluginID(ch.InstanceID) == t.backend
	}
	b, revision, ok := s.receiveBinding(t)
	if !ok {
		return false
	}
	if l := t.lan; l != nil && (!policy.LanListenerEnabled(s.pol.Settings.Sync) || b.ID != l.bindingID || revision != l.revision) {
		return false
	}
	t.authorizedRevision = revision
	return policy.ForBinding(t.backendPolicy, policy.Receive, b.Policy) == t.admittedPolicy
}

func (s *Service) commitReceive(t *receiveTicket, pc *plugins.ProcessedContent, files []clip.File, echo clipboard.Receipt) (_ Outcome, failure *fault.Error) {
	c := pc.Content
	var prepared *history.Prepared
	defer func() {
		if failure != nil {
			s.auditRecordReceive(*t, c, pc.AuditRecs, pc.Policy, "", failure)
		}
		prepared.Discard(s.hist.Dir)
	}()
	if err := t.reservation.FinalizeFiles(t.workCtx, c, s.storeReceivedFile, s.storeReceivedDirectory); err != nil {
		return Unconfirmed, err
	}
	if t.saveImageCopy && pc.Policy.Persist && s.storeReceivedFile != nil {
		if err := content.SaveImageCopy(t.workCtx, c, s.storeReceivedFile); err != nil {
			return Unconfirmed, err
		}
	}
	c.PruneReceiveStaging(files)
	desc := c.Descriptor()

	if pc.Policy.Persist {
		var err *fault.Error
		prepared, err = s.maint.PrepareProcessed(t.workCtx, pc, store.CatchupCandidate{}, nil)
		if err != nil {
			return Unconfirmed, err
		}
		prepared.Item.ImageChannel = t.channel
	}
	dedup := s.dedupRecord(t.claim.key)
	if sequencedPeer(t.backend) && t.channel == "" && !t.ephemeral {
		dedup.SendSeq, dedup.SendView = t.sendSeq, t.sendView
	}
	dedup.RelaySignature = t.relaySignature
	now := time.Now()
	expires := now.Add(s.pol.Resources.ReceivedTTL)
	rc := &Receipt{quality: t.quality, ContentObj: c, Backend: t.backend, TraceCtx: t.traceCtx, Expires: expires, AuditGen: t.auditGen}
	rc.ReceivedContent = api.ReceivedContent{
		ReceiptID: api.ReceiptID(s.instance.Next()), Content: desc, PeerID: t.peer(), ChannelID: t.channel, ReceivedAtMs: now.UnixMilli(),
		ExpiresAtMs: expires.UnixMilli(), ApplyState: api.ApplyAvailable, DeliveryMode: t.deliveryMode,
		SendSeq: t.sendSeq, SendIntent: t.sendIntent,
	}

	after, result, err := s.installReceive(t, pc, prepared, &dedup, rc, echo)
	if err != nil {
		return result, err
	}
	if after.victim != nil {
		s.cs.Drop(after.victim.ContentObj)
	}
	if after.staging != "" {
		_ = os.RemoveAll(after.staging)
	}
	if rc.HistoryID != "" {
		s.maint.RecordEvictions(t.auditGen, after.evictions)
		s.maint.NotifyCommitted(t.auditGen, prepared)
		s.pipeline.PublishCue(rc.HistoryID, pc)
	}
	return result, nil
}

type receiveCleanup struct {
	victim    *Receipt
	staging   string
	evictions []history.Eviction
}

func (s *Service) installReceive(t *receiveTicket, pc *plugins.ProcessedContent, prepared *history.Prepared, dedup *store.Dedup, rc *Receipt, echo clipboard.Receipt) (receiveCleanup, Outcome, *fault.Error) {
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	s.maint.LockPublication(t.workCtx, prepared)
	defer s.hist.Visibility.Unlock()
	s.rt.Lock()
	defer s.rt.Unlock()

	var after receiveCleanup
	slot, failure := s.selectRecvSlotLocked(t, rc)
	if failure == nil {
		if prepared != nil {
			after.evictions, failure = s.maint.CommitLocked(t.workCtx, pc, prepared, dedup, true)
			rc.HistoryID = api.HistoryID(prepared.Item.ID)
		} else if err := s.st.CommitReceive(t.workCtx, *dedup); err != nil {
			failure = history.StoreError(err)
		}
	}
	if prepared != nil {
		s.hist.Writer.Unlock()
	}
	if failure != nil {
		if t.route.Discarded() {
			return after, Discarded, failure
		}
		return after, Unconfirmed, failure
	}

	s.recordReceiptLocked(t, rc, pc)
	s.cs.Hold(rc.ContentObj)
	refs := []api.ObjectRef{rc.ref()}
	after.victim = s.inbox.Install(slot, rc)
	if after.victim != nil {
		refs = append(refs, after.victim.ref())
	}
	if rc.HistoryID != "" {
		after.staging, rc.ContentObj.Dir = rc.ContentObj.Dir, ""
		s.maint.PublishLocked(rc.HistoryID, after.evictions)
	}
	if prepared != nil && !t.ephemeral && t.peer() != "" {
		echo.BindBinary(&prepared.Item, t.peer(), t.backend, t.authorizedRevision)
	}
	rc.returnOf = s.clip.RememberEchoLocked(echo, rc.HistoryID, time.Now())
	t.route.Seal()
	s.ev.Publish(refs, api.EventReceived)
	return after, Confirmed(rc.HistoryID != ""), nil
}

func (s *Service) selectRecvSlotLocked(t *receiveTicket, rc *Receipt) (int, *fault.Error) {
	if !s.authorizeReceiveLocked(t, rc) {
		return -1, fault.New(api.CodePermissionDenied, "receive authorization changed")
	}
	if slot, ok := s.inbox.Slot(s.pol.Resources.MaxReceived); ok {
		return slot, nil
	}
	s.ev.Publish(nil, api.EventResourceWarning)
	return -1, fault.New(api.CodeResourceExhausted, "all received items are in use")
}

func (s *Service) recordReceiptLocked(t *receiveTicket, rc *Receipt, pc *plugins.ProcessedContent) {
	request := s.catchup.request(rc.PeerID, t.sendSeq, time.Now())
	if t.catchup || t.catchupText && request.candidateID != "" {
		t.catchup = true
		t.catchupTraceID = request.requestTraceID
		rc.Catchup, rc.CatchupClipboard = true, request.clipboardCheckpoint
	} else {
		s.catchup.advanceReceive()
		s.DeferCatchupApplicationsLocked()
	}
	rc.AuditTraceID = s.auditRecordReceive(*t, rc.ContentObj, pc.AuditRecs, pc.Policy, rc.HistoryID, nil)
	s.deferCatchupApplicationLocked(rc)
}

func (s *Service) auditRecordReceive(t receiveTicket, c *content.Object, procRecs []observability.ProcessorAuditRecord, pol plugin.Policy, historyID api.HistoryID, failure *fault.Error) string {
	return s.obs.RecordReceive(observability.ReceiveAuditMeta{
		Generation: t.auditGen, Started: t.started, Backend: t.backend, Source: t.source,
		Channel: t.channel, Ephemeral: t.ephemeral, Catchup: t.catchup, CatchupTraceID: t.catchupTraceID,
		SourceApplication: t.sourceApplication, Transfer: t.auditTransfer,
	}, c, procRecs, pol.Persist, pol.Sync, historyID, failure)
}
