package receive

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/delivery"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/operations"
	"github.com/uniclipboard/unic/engine/internal/submission"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// LANClipReceived implements delivery.PeerInbound.
func (s *Service) LANClipReceived(peer, transfer, view string) bool {
	key := store.DedupKey{Source: peer, Transfer: transfer, View: view}
	s.rt.Lock()
	defer s.rt.Unlock()
	if _, pending := s.dedupInflight[key]; pending {
		return false
	}
	record := s.dedupRecord(key)
	seen, _, err := s.st.LookupDedup(key, record.NowMs, record.TTLMs)
	return err == nil && seen
}

// LANFile implements delivery.PeerInbound.
func (s *Service) LANFile(b *delivery.PeerBackend, peer, transfer string) lan.Inbox {
	return &lanInbox{
		s: s, id: b.ID(),
		ticket: receiveTicket{auditGen: s.obs.Generation(), started: time.Now(), source: ids.Device(peer), backend: b.ID()},
		dedup:  s.dedupRecord(store.DedupKey{Source: peer, Transfer: transfer, View: string(delivery.RouteLANDirect)}),
	}
}

type lanInbox struct {
	s      *Service
	id     api.PluginID
	ticket receiveTicket
	dedup  store.Dedup
	host   content.LANDirectDestination
}

func (i *lanInbox) Committed() (bool, error) {
	_, committed, err := i.s.st.LookupDedup(i.dedup.Key, i.dedup.NowMs, i.dedup.TTLMs)
	return committed, err
}

func (i *lanInbox) Destination() (landirect.Destination, lan.Failure) {
	if i.s.lanDirectDestination == nil {
		return landirect.Destination{}, lan.Unsupported
	}
	host, err := i.s.lanDirectDestination()
	if err != nil || host.Adopt == nil {
		return landirect.Destination{}, lan.Rejected
	}
	i.host = host
	return landirect.Destination{Dir: host.Directory, Identity: host.Identity, StateDir: i.s.lanStateDir()}, ""
}

func (i *lanInbox) Rejected(d *lan.Download, reason lan.Failure) {
	category := audit.ReasonSyncDisabled
	if reason == lan.FilesDisabled {
		category = audit.ReasonFilePolicy
	}
	i.s.obs.RecordReceiveRejected(string(i.ticket.source), string(i.id), string(delivery.RouteLANDirect), observability.DiagnosticContentKind(d.Kind()), d.TotalBytes(), d.FileCount(), category)
}

func (i *lanInbox) Receive(ctx context.Context, d *lan.Download) lan.Failure {
	s := i.s
	route := NewRoute()
	op := s.startReceiveRoute(operations.ReceiveOperation{
		BackendID: i.id, PeerID: i.ticket.source, State: operations.ReceiveReceiving,
		ContentKind: d.Kind(), FileCount: d.FileCount(), TransportRoute: delivery.RouteLANDirect,
		Progress: operations.ReceiveProgress{TotalBytes: d.TotalBytes(), PartCount: d.FileCount()},
	}, route, d.Cancel)
	roots, reason := d.Pull(ctx, func(n int64) { s.updateReceiveProgress(op, n, 0) })
	if reason == "" && i.commit(ctx, d, route, roots) != nil {
		reason = lan.UserCancelled
	}
	switch {
	case reason == "":
		s.finishReceiveOp(op, operations.ReceiveCommitted, nil)
	case route.Discarded():
		s.finishReceiveOp(op, operations.ReceiveDiscarded, nil)
	default:
		s.finishReceiveOp(op, operations.ReceiveFailed, delivery.LANReason(reason))
	}
	return reason
}

func (i *lanInbox) commit(ctx context.Context, d *lan.Download, route *Route, roots []landirect.ReceivedRoot) *fault.Error {
	s, ticket := i.s, i.ticket
	if route.Discarded() || !d.Allowed() {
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
	handle, err := s.sub.ImportContentUnadmitted(ctx, input)
	if err != nil {
		return fault.As(err)
	}
	defer func() { _ = s.cs.Release(handle.LeaseID) }()
	c, failure := s.cs.Lookup(handle.LeaseID, true)
	if failure != nil {
		return failure
	}
	processed, failure := s.sub.ProcessContent(ctx, submission.PipelineReceived, c, submission.PipelineOrigin{Kind: "remote_device", DeviceID: ticket.source})
	if failure != nil {
		return failure
	}
	defer s.cs.Drop(processed.Content)
	if !processed.Policy.Persist {
		return fault.New(fault.PermissionDenied, "LAN Direct receive was not admitted to local history")
	}
	prepared, failure := s.sub.PrepareHistory(ctx, processed)
	if failure != nil {
		return failure
	}
	defer prepared.Discard(s.hist.Dir)
	id := ids.History(prepared.Item.ID)
	evictions, failure := i.publish(ctx, d, route, processed, prepared)
	if failure != nil {
		return failure
	}
	generation := ticket.auditGen
	if s.recordHistoryEvictions != nil {
		s.recordHistoryEvictions(generation, evictions)
	}
	ticket.auditTransfer = &audit.ReceiveTransfer{Route: string(delivery.RouteLANDirect), DeliveryMode: string(operations.DeliveryLive)}
	s.auditRecordReceive(ticket, processed.Content, processed.AuditRecs, processed.Policy, id, nil)
	if s.enqueueEnrichment != nil {
		s.enqueueEnrichment(generation, string(id), prepared.Item.Kind, processed.Policy.Tags)
	}
	s.sub.NotifyObservers(plugin.EventCommitted, string(id))
	return nil
}

func (i *lanInbox) publish(ctx context.Context, d *lan.Download, route *Route, processed *submission.ProcessedContent, prepared *history.Prepared) ([]history.Eviction, *fault.Error) {
	s := i.s
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	if ctx.Err() != nil || route.Discarded() || !d.Current() {
		return nil, fault.New(fault.PermissionDenied, "LAN Direct receive is no longer authorized")
	}
	defer s.hist.BeginPublication()()
	s.rt.Lock()
	defer s.rt.Unlock()
	if route.Discarded() {
		return nil, fault.New(fault.Cancelled, "LAN Direct receive was discarded")
	}
	if s.deliv.LANFilePolicyLocked(i.id, string(i.ticket.source), true) != "" || !d.StillTrusted() {
		return nil, fault.New(fault.PermissionDenied, "LAN Direct receive is no longer authorized")
	}
	evictions, failure := s.sub.CommitPreparedHistoryLocked(ctx, processed, prepared, &i.dedup, false)
	if failure == nil {
		s.sub.PublishHistoryLocked(ids.History(prepared.Item.ID), evictions)
		route.Seal()
	}
	return evictions, failure
}
