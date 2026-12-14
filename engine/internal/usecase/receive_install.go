package usecase

import (
	"os"
	"time"

	"github.com/uniclipboard/unic/engine/internal/clipboard"
	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// receiveBinding reads the current trust and sync authority together. A LAN
// clip also pins the binding identity and revision of its introduction.
func (e *Node) receiveBinding(t *receiveTicket) (store.Binding, uint64, bool) {
	b, revision, ok := devices.TrustedBinding(e.st, string(t.source), string(t.backend))
	return b, revision, ok && b.SyncEnabled
}

// authorizeReceiveLocked runs immediately before slot selection and the
// durable transaction. Only an enabled stored channel can request auto-apply.
func (e *Node) authorizeReceiveLocked(t *receiveTicket, rc *receipt) bool {
	if !e.receiveRunningLocked(t) || !e.settings.Sync.Enabled || t.route.Discarded() ||
		e.policyLocked(t.backend) != t.backendPolicy {
		return false
	}
	switch {
	case t.ephemeral:
		return true
	case t.channel != "":
		ch, err := e.st.Channel(t.channel)
		rc.AutoApply = ch.AutoApply
		return err == nil && ch.Enabled && ids.Plugin(ch.InstanceID) == t.backend
	}
	b, revision, ok := e.receiveBinding(t)
	if !ok {
		return false
	}
	if lan := t.lan; lan != nil && (!e.settings.Sync.LanDirect.Enabled || b.ID != lan.bindingID || revision != lan.revision) {
		return false
	}
	return t.backendPolicy.ForBinding(syncpolicy.Receive, b.Policy) == t.admittedPolicy
}

func (e *Node) commitReceive(t *receiveTicket, pc *processedContent, files []clip.File, echo clipboard.Receipt) (_ receive.Outcome, failure *fault.Error) {
	c := pc.Content
	var prepared *preparedHistory
	defer func() {
		if failure != nil {
			e.auditRecordReceive(*t, c, pc.AuditRecs, pc.Policy, "", failure)
		}
		prepared.Discard(e.hist.Dir)
	}()
	if err := t.reservation.FinalizeFiles(t.workCtx, c, e.opts.StoreReceivedFile, e.opts.StoreReceivedDirectory); err != nil {
		return receive.Unconfirmed, err
	}
	c.PruneReceiveStaging(files)
	desc := c.Descriptor()

	var hid HistoryID
	if pc.Policy.Persist {
		var err *fault.Error
		prepared, err = e.sub.PrepareHistory(t.workCtx, pc)
		if err != nil {
			return receive.Unconfirmed, err
		}
		hid = HistoryID(prepared.Item.ID)
	}
	dedup := e.dedupRecord(t.claim.key)
	if t.backend == BackendTailcat && t.channel == "" && !t.ephemeral {
		dedup.SendSeq, dedup.SendView = t.sendSeq, t.sendView
	}
	dedup.RelaySignature = t.relaySignature
	now := time.Now()
	expires := now.Add(e.res.ReceivedTTL)
	rc := &receipt{c: c, backend: t.backend, traceCtx: t.traceCtx, expires: expires, auditGen: t.auditGen}
	rc.ReceivedContent = ReceivedContent{
		ReceiptID: ReceiptID(e.instance.Next()), Content: desc, PeerID: t.peer(), ChannelID: t.channel, ReceivedAtMs: now.UnixMilli(),
		ExpiresAtMs: expires.UnixMilli(), ApplyState: ApplyAvailable, HistoryID: hid, DeliveryMode: t.deliveryMode,
		SendSeq: t.sendSeq, SendIntent: t.sendIntent,
	}

	after, result, err := e.installReceive(t, pc, prepared, &dedup, rc, echo)
	if err != nil {
		return result, err
	}
	if after.victim != nil {
		e.cs.Drop(after.victim.c)
	}
	if after.staging != "" {
		_ = os.RemoveAll(after.staging)
	}
	if hid != "" {
		e.recordHistoryEvictions(t.auditGen, after.evictions)
		e.enqueueCommitEnrichment(t.auditGen, string(hid), prepared.Item.Kind, pc.Policy.Tags)
		e.notifyObservers(plugin.EventCommitted, string(hid))
		e.sub.PublishCue(hid, pc)
	}
	return result, nil
}

// Only resources detached by a successful installation leave the lock.
type receiveCleanup struct {
	victim    *receipt
	staging   string
	evictions []historyEviction
}

// Nothing may evict or lock the selected slot between selection and install.
// Release the history writer after the transaction, before publishing events.
func (e *Node) installReceive(t *receiveTicket, pc *processedContent, prepared *preparedHistory, dedup *store.Dedup, rc *receipt, echo clipboard.Receipt) (receiveCleanup, receive.Outcome, *fault.Error) {
	e.lifetime.Commits.RLock()
	defer e.lifetime.Commits.RUnlock()
	e.hist.Visibility.Lock()
	defer e.hist.Visibility.Unlock()
	if prepared != nil {
		e.hist.Writer.Lock()
	}
	e.lifetime.Lock()
	defer e.lifetime.Unlock()

	var after receiveCleanup
	slot, failure := e.selectRecvSlotLocked(t, rc)
	if failure == nil {
		if prepared != nil {
			after.evictions, failure = e.sub.CommitPreparedHistoryLocked(t.workCtx, pc, prepared, dedup, true)
		} else if err := e.st.CommitReceive(t.workCtx, *dedup); err != nil {
			failure = history.StoreError(err)
		}
	}
	if prepared != nil {
		e.hist.Writer.Unlock()
	}
	if failure != nil {
		if t.route.Discarded() {
			return after, receive.Discarded, failure
		}
		return after, receive.Unconfirmed, failure
	}

	// The database committed. No cancellation or fallible work past this point.
	e.recordReceiptLocked(t, rc, pc)
	e.cs.Hold(rc.c)
	refs := []ObjectRef{rc.ref()}
	after.victim = e.inbox.Install(slot, rc)
	if after.victim != nil {
		refs = append(refs, after.victim.ref())
	}
	if rc.HistoryID != "" {
		after.staging, rc.c.Dir = rc.c.Dir, ""
		e.sub.PublishHistoryLocked(rc.HistoryID, after.evictions)
	}
	e.clip.RememberEchoLocked(echo, time.Now())
	t.route.Seal()
	e.commitObjsLocked(refs, EventReceived)
	return after, receive.Confirmed(rc.HistoryID != ""), nil
}

func (e *Node) selectRecvSlotLocked(t *receiveTicket, rc *receipt) (int, *fault.Error) {
	if !e.authorizeReceiveLocked(t, rc) {
		return -1, fault.New(fault.PermissionDenied, "receive authorization changed")
	}
	if slot, ok := e.inbox.Slot(e.res.MaxReceived); ok {
		return slot, nil
	}
	e.commitLocked(EventResourceWarning)
	return -1, fault.New(fault.ResourceExhausted, "all received items are in use")
}

func (e *Node) recordReceiptLocked(t *receiveTicket, rc *receipt, pc *processedContent) {
	request := e.catchup.request(rc.PeerID, t.sendSeq, time.Now())
	if t.catchup || t.catchupText && request.candidateID != "" {
		t.catchup = true
		t.catchupTraceID = request.requestTraceID
		rc.catchup, rc.catchupClipboard = true, request.clipboardCheckpoint
	} else {
		e.catchup.advanceReceive()
		e.deferCatchupApplicationsLocked()
	}
	rc.auditTraceID = e.auditRecordReceive(*t, rc.c, pc.AuditRecs, pc.Policy, rc.HistoryID, nil)
	e.deferCatchupApplicationLocked(rc)
}
