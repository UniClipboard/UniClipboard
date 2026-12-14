package usecase

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// A LAN file offer publishes into a user-owned inbox. The host retains
// references only after validating them and committing the dedup record.
type lanInbox struct {
	e      *Node
	id     ids.Plugin
	ticket receiveTicket
	dedup  store.Dedup
	host   content.LANDirectDestination
}

func (e *Node) newLANInbox(b *delivery.PeerBackend, peer, transfer string) lan.Inbox {
	return &lanInbox{
		e: e, id: b.ID(),
		ticket: receiveTicket{auditGen: e.auditGeneration(), started: time.Now(), source: ids.Device(peer), backend: b.ID()},
		dedup:  e.dedupRecord(store.DedupKey{Source: peer, Transfer: transfer, View: string(delivery.RouteLANDirect)}),
	}
}

func (i *lanInbox) Committed() (bool, error) {
	_, committed, err := i.e.st.LookupDedup(i.dedup.Key, i.dedup.NowMs, i.dedup.TTLMs)
	return committed, err
}

func (i *lanInbox) Destination() (landirect.Destination, lan.Failure) {
	if i.e.opts.LANDirectDestination == nil {
		return landirect.Destination{}, lan.Unsupported
	}
	host, err := i.e.opts.LANDirectDestination()
	if err != nil || host.Adopt == nil {
		return landirect.Destination{}, lan.Rejected
	}
	i.host = host
	return landirect.Destination{Dir: host.Directory, Identity: host.Identity, StateDir: i.e.lanStateDir()}, ""
}

func (i *lanInbox) Rejected(d *lan.Download, reason lan.Failure) {
	category := audit.ReasonSyncDisabled
	if reason == lan.FilesDisabled {
		category = audit.ReasonFilePolicy
	}
	i.e.auditRecordReceiveRejected(string(i.ticket.source), i.id, delivery.RouteLANDirect, DiagnosticContentKind(d.Kind()), d.TotalBytes(), d.FileCount(), category)
}

func (i *lanInbox) Receive(ctx context.Context, d *lan.Download) lan.Failure {
	e := i.e
	op := e.startReceiveOp(ReceiveOperation{BackendID: i.id, PeerID: i.ticket.source, State: ReceiveReceiving,
		ContentKind: d.Kind(), FileCount: d.FileCount(), TransportRoute: delivery.RouteLANDirect,
		Progress: ReceiveProgress{TotalBytes: d.TotalBytes(), PartCount: d.FileCount()}}, d.Cancel)
	roots, reason := d.Pull(ctx, func(n int64) { e.updateReceiveProgress(op, n, 0) })
	if reason == "" && i.commit(ctx, d, roots) != nil {
		reason = lan.UserCancelled
	}
	if reason != "" {
		e.finishReceiveOp(op, ReceiveFailed, delivery.LANReason(reason))
	} else {
		e.finishReceiveOp(op, ReceiveCommitted, nil)
	}
	return reason
}

func (i *lanInbox) commit(ctx context.Context, d *lan.Download, roots []landirect.ReceivedRoot) *fault.Error {
	e, ticket := i.e, i.ticket
	if !d.Allowed() {
		return fault.New(fault.PermissionDenied, "LAN Direct receive is no longer authorized")
	}
	var input content.Input
	for _, root := range roots {
		source, err := i.host.Adopt(root.Path, root.Directory)
		if err != nil || source == nil {
			return fault.New(fault.Unavailable, "LAN Direct receive could not retain the completed file")
		}
		r, meta, err := source.Open(ctx)
		if err != nil {
			return content.SourceErr(ctx, err)
		}
		_ = r.Close()
		f := content.FileInput{Name: root.Name, Size: meta.Size, Source: source}
		if root.Directory {
			f.MIME = directory.ReferenceMIME
		}
		input.Files = append(input.Files, f)
	}
	handle, err := e.sub.ImportContentUnadmitted(ctx, input)
	if err != nil {
		return fault.As(err)
	}
	defer func() { _ = e.cs.Release(handle.LeaseID) }()
	c, failure := e.cs.Lookup(handle.LeaseID, true)
	if failure != nil {
		return failure
	}
	processed, failure := e.sub.ProcessContent(ctx, pipelineReceived, c, pipelineOrigin{Kind: "remote_device", DeviceID: ticket.source})
	if failure != nil {
		return failure
	}
	defer e.cs.Drop(processed.Content)
	if !processed.Policy.Persist {
		return fault.New(fault.PermissionDenied, "LAN Direct receive was not admitted to local history")
	}
	prepared, failure := e.sub.PrepareHistory(ctx, processed)
	if failure != nil {
		return failure
	}
	defer prepared.Discard(e.hist.Dir)
	id := HistoryID(prepared.Item.ID)
	evictions, failure := i.publish(ctx, d, processed, prepared)
	if failure != nil {
		return failure
	}
	generation := ticket.auditGen
	e.recordHistoryEvictions(generation, evictions)
	ticket.auditTransfer = &AuditReceiveTransfer{Route: string(delivery.RouteLANDirect), DeliveryMode: string(DeliveryLive)}
	e.auditRecordReceive(ticket, processed.Content, processed.AuditRecs, processed.Policy, id, nil)
	e.enqueueCommitEnrichment(generation, string(id), prepared.Item.Kind, processed.Policy.Tags)
	e.notifyObservers(plugin.EventCommitted, string(id))
	return nil
}

// Recheck the exact session at the commit gate, then recheck policy and
// the introduced binding under the same locks as history publication.
func (i *lanInbox) publish(ctx context.Context, d *lan.Download, processed *processedContent, prepared *preparedHistory) ([]historyEviction, *fault.Error) {
	e := i.e
	e.lifetime.Commits.RLock()
	defer e.lifetime.Commits.RUnlock()
	if ctx.Err() != nil || !d.Current() {
		return nil, fault.New(fault.PermissionDenied, "LAN Direct receive is no longer authorized")
	}
	defer e.hist.BeginPublication()()
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if e.deliv.LANFilePolicyLocked(i.id, string(i.ticket.source), true) != "" || !d.StillTrusted() {
		return nil, fault.New(fault.PermissionDenied, "LAN Direct receive is no longer authorized")
	}
	evictions, failure := e.sub.CommitPreparedHistoryLocked(ctx, processed, prepared, &i.dedup, false)
	if failure == nil {
		e.sub.PublishHistoryLocked(HistoryID(prepared.Item.ID), evictions)
	}
	return evictions, failure
}
