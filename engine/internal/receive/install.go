package receive

import (
	"cmp"
	"errors"
	"os"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/events"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

var errReceiveHashMismatch = fault.New(fault.InvalidState, "relay clip hash mismatch")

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

func (t *receiveTicket) peer() ids.Device {
	if t.channel != "" {
		return ""
	}
	return t.source
}

func (t *receiveTicket) origin() submission.PipelineOrigin {
	if t.channel != "" {
		return submission.PipelineOrigin{Kind: "external", PluginID: string(t.backend)}
	}
	return submission.PipelineOrigin{Kind: "remote_device", DeviceID: t.source}
}

func (s *Service) receiveRunningLocked(t *receiveTicket) bool {
	return s.rt.Active() && s.rt.Run() == t.runCtx && t.workCtx.Err() == nil
}

func (s *Service) deliverReceive(t *receiveTicket, snap clip.Snapshot, dir string, ok bool, cause error) Outcome {
	outcome, code := observability.DiagnosticResult("failed"), fault.Internal
	defer func() { s.finishReceiveTrace(t, outcome, code) }()
	defer func() { t.reservation.Release(dir) }()

	s.rt.Lock()
	running, enabled := s.receiveRunningLocked(t), s.pol.Settings.Sync.Enabled
	s.rt.Unlock()
	switch {
	case !running:
		outcome, code = "cancelled", fault.Cancelled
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
	echo := s.clip.EchoFromPeer(t.workCtx, c, t.peer(), t.ephemeral)
	processed, err := s.sub.ProcessContent(t.workCtx, submission.PipelineReceived, c, t.origin())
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
		return err == nil && ch.Enabled && ids.Plugin(ch.InstanceID) == t.backend
	}
	b, revision, ok := s.receiveBinding(t)
	if !ok {
		return false
	}
	if l := t.lan; l != nil && (!s.pol.Settings.Sync.LanDirect.Enabled || b.ID != l.bindingID || revision != l.revision) {
		return false
	}
	return t.backendPolicy.ForBinding(policy.Receive, b.Policy) == t.admittedPolicy
}

func (s *Service) commitReceive(t *receiveTicket, pc *submission.ProcessedContent, files []clip.File, echo clipboard.Receipt) (_ Outcome, failure *fault.Error) {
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
	c.PruneReceiveStaging(files)
	desc := c.Descriptor()

	var hid ids.History
	if pc.Policy.Persist {
		var err *fault.Error
		prepared, err = s.sub.PrepareHistory(t.workCtx, pc)
		if err != nil {
			return Unconfirmed, err
		}
		hid = ids.History(prepared.Item.ID)
	}
	dedup := s.dedupRecord(t.claim.key)
	if t.backend == delivery.BackendTailcat && t.channel == "" && !t.ephemeral {
		dedup.SendSeq, dedup.SendView = t.sendSeq, t.sendView
	}
	dedup.RelaySignature = t.relaySignature
	now := time.Now()
	expires := now.Add(s.pol.Resources.ReceivedTTL)
	rc := &Receipt{ContentObj: c, Backend: t.backend, TraceCtx: t.traceCtx, Expires: expires, AuditGen: t.auditGen}
	rc.ReceivedContent = ReceivedContent{
		ReceiptID: ids.Receipt(s.instance.Next()), Content: desc, PeerID: t.peer(), ChannelID: t.channel, ReceivedAtMs: now.UnixMilli(),
		ExpiresAtMs: expires.UnixMilli(), ApplyState: clipboard.Available, HistoryID: hid, DeliveryMode: t.deliveryMode,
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
	if hid != "" {
		if s.recordHistoryEvictions != nil {
			s.recordHistoryEvictions(t.auditGen, after.evictions)
		}
		if s.enqueueEnrichment != nil {
			s.enqueueEnrichment(t.auditGen, string(hid), prepared.Item.Kind, pc.Policy.Tags)
		}
		s.sub.NotifyObservers(plugin.EventCommitted, string(hid))
		s.sub.PublishCue(hid, pc)
	}
	return result, nil
}

type receiveCleanup struct {
	victim    *Receipt
	staging   string
	evictions []history.Eviction
}

func (s *Service) installReceive(t *receiveTicket, pc *submission.ProcessedContent, prepared *history.Prepared, dedup *store.Dedup, rc *Receipt, echo clipboard.Receipt) (receiveCleanup, Outcome, *fault.Error) {
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	s.hist.Visibility.Lock()
	defer s.hist.Visibility.Unlock()
	if prepared != nil {
		s.hist.Writer.Lock()
	}
	s.rt.Lock()
	defer s.rt.Unlock()

	var after receiveCleanup
	slot, failure := s.selectRecvSlotLocked(t, rc)
	if failure == nil {
		if prepared != nil {
			after.evictions, failure = s.sub.CommitPreparedHistoryLocked(t.workCtx, pc, prepared, dedup, true)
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
	refs := []events.ObjectRef{rc.ref()}
	after.victim = s.inbox.Install(slot, rc)
	if after.victim != nil {
		refs = append(refs, after.victim.ref())
	}
	if rc.HistoryID != "" {
		after.staging, rc.ContentObj.Dir = rc.ContentObj.Dir, ""
		s.sub.PublishHistoryLocked(rc.HistoryID, after.evictions)
	}
	s.clip.RememberEchoLocked(echo, time.Now())
	t.route.Seal()
	s.ev.Publish(refs, events.Received)
	return after, Confirmed(rc.HistoryID != ""), nil
}

func (s *Service) selectRecvSlotLocked(t *receiveTicket, rc *Receipt) (int, *fault.Error) {
	if !s.authorizeReceiveLocked(t, rc) {
		return -1, fault.New(fault.PermissionDenied, "receive authorization changed")
	}
	if slot, ok := s.inbox.Slot(s.pol.Resources.MaxReceived); ok {
		return slot, nil
	}
	s.ev.Publish(nil, events.ResourceWarning)
	return -1, fault.New(fault.ResourceExhausted, "all received items are in use")
}

func (s *Service) recordReceiptLocked(t *receiveTicket, rc *Receipt, pc *submission.ProcessedContent) {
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

func (s *Service) auditRecordReceive(t receiveTicket, c *content.Object, procRecs []submission.AuditProcessorRecord, pol plugin.Policy, historyID ids.History, failure *fault.Error) string {
	if t.auditGen == 0 || t.auditGen != s.obs.Generation() {
		return ""
	}
	now := time.Now()
	header := observability.NewCopy(t.auditGen)
	if c != nil {
		observability.DescribeContent(c, false).Describe(&header)
	}
	header.CreatedMs, header.HistoryID = now.UnixMilli(), string(historyID)
	if t.sourceApplication != nil {
		header.SourceAppID, header.SourceAppPlatform = t.sourceApplication.Identifier, t.sourceApplication.Platform
	}
	header.Origin, header.EntryType = "remote", "receive"
	if t.ephemeral {
		header.Origin, header.EntryType = "external", "transfer"
	} else if t.channel != "" {
		header.Origin = "external"
	}
	meta := &audit.StepMeta{BackendID: string(t.backend), ReceiveTransfer: t.auditTransfer}
	if t.catchup {
		meta.Trigger, header.ParentTraceID = audit.TriggerReconnectCatchup, t.catchupTraceID
	}
	rec := s.obs.Recorder()
	traceID := observability.Admit(rec, &header, audit.StepRecord{
		Type: audit.StepReceiveAdmitted, ActorID: cmp.Or(string(t.source), t.channel),
		DurationMs: max(0, now.Sub(t.started).Milliseconds()), Meta: meta,
	})
	reason := s.sub.AuditRecordProcessing(traceID, procRecs, pol)
	observability.Commit(rec, traceID, string(historyID), pol.Persist, observability.FailureReason(failure), reason, &header)
	return traceID
}
