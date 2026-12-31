package receive

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/history"
	"github.com/uniclipboard/unic/engine/internal/plugins"
	"github.com/uniclipboard/unic/engine/internal/transport/lan"
	"github.com/uniclipboard/unic/internal/audit"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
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
func (s *Service) LANFile(policyLocked func(string, bool) lan.Failure, peer, transfer string, grant lan.Binding) lan.Inbox {
	view := string(api.RouteLANDirect) + "/" + grant.Scope()
	return &lanInbox{
		s: s, policyLocked: policyLocked,
		ticket: receiveTicket{auditGen: s.obs.Generation(), started: time.Now(), source: api.DeviceID(peer), backend: api.LANInstance},
		dedup:  s.dedupRecord(store.DedupKey{Source: peer, Transfer: transfer, View: view}),
	}
}

type lanInbox struct {
	policyLocked func(string, bool) lan.Failure
	s            *Service
	ticket       receiveTicket
	dedup        store.Dedup
	host         api.LANDirectDestination
}

func (i *lanInbox) Committed() (bool, error) {
	_, committed, err := i.s.st.LookupDedup(i.dedup.Key, i.dedup.NowMs, i.dedup.TTLMs)
	return committed, err
}

func (i *lanInbox) Start(descriptor string, resume bool) bool {
	ok, err := i.s.st.StartLANReceive(i.dedup, descriptor, resume)
	return err == nil && ok
}

func (i *lanInbox) Resumable() bool {
	return i.s.st.ResumableLANFile(i.dedup)
}

func (i *lanInbox) Fence() bool {
	ok, err := i.s.st.FenceLANFile(i.dedup.Key)
	return err == nil && ok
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
	i.s.obs.RecordReceiveRejected(string(i.ticket.source), string(i.ticket.backend), string(api.RouteLANDirect), api.DiagnosticContentKind(d.Kind()), d.TotalBytes(), d.FileCount(), category)
}

func (i *lanInbox) Receive(ctx context.Context, d *lan.Download) lan.Failure {
	s := i.s
	route := NewRoute()
	op := s.startReceiveRoute(api.ReceiveOperation{
		BackendID: i.ticket.backend, PeerID: i.ticket.source, State: api.ReceiveReceiving,
		ContentKind: d.Kind(), FileCount: d.FileCount(), TransportRoute: api.RouteLANDirect,
		Progress: api.ReceiveProgress{TotalBytes: d.TotalBytes(), PartCount: d.FileCount()},
	}, route, d.Cancel)
	s.cs.PrivateInbox.BeginReceive()
	roots, reason := d.Pull(ctx, func(n int64) { s.updateReceiveProgress(op, n, 0) })
	if reason == "" && i.commit(ctx, d, route, roots) != nil {
		reason = lan.UserCancelled
	}
	s.cs.PrivateInbox.EndReceive(reason != "")
	switch {
	case reason == "":
		s.finishReceiveOp(op, api.ReceiveCommitted, nil)
	case route.Discarded():
		s.finishReceiveOp(op, api.ReceiveDiscarded, nil)
	default:
		s.finishReceiveOp(op, api.ReceiveFailed, lan.Reason(reason))
	}
	return reason
}

func (i *lanInbox) commit(ctx context.Context, d *lan.Download, route *Route, roots []landirect.ReceivedRoot) *fault.Error {
	s, ticket := i.s, i.ticket
	if route.Discarded() || !d.Allowed() {
		return fault.New(api.CodePermissionDenied, "LAN Direct receive is no longer authorized")
	}
	var input api.ContentInput
	for _, root := range roots {
		source, err := i.host.Adopt(root.Path, root.Directory)
		if err != nil || source == nil {
			return fault.New(api.CodeUnavailable, "LAN Direct receive could not retain the completed file")
		}
		r, meta, err := source.Open(ctx)
		if err != nil {
			return content.SourceErr(ctx, err)
		}
		_ = r.Close()
		f := api.FileInput{Name: root.Name, Size: meta.Size, Source: source}
		if root.Directory {
			f.MIME = directory.ReferenceMIME
		}
		input.Files = append(input.Files, f)
	}
	// LAN imports adopted roots only. They never carry a clipboard image.
	s.rt.Lock()
	limit := s.pol.Settings.Limits.MaxTotalBytes
	s.rt.Unlock()
	handle, err := s.cs.Import(ctx, input, limit, s.maint.Evict, nil)
	if err != nil {
		return fault.As(err)
	}
	defer func() { _ = s.cs.Release(handle.LeaseID) }()
	c, failure := s.cs.Lookup(handle.LeaseID, true)
	if failure != nil {
		return failure
	}
	processed, failure := s.pipeline.ProcessContent(ctx, plugins.PipelineReceived, c, plugins.PipelineOrigin{Kind: "remote_device", DeviceID: ticket.source})
	if failure != nil {
		return failure
	}
	defer s.cs.Drop(processed.Content)
	if !processed.Policy.Persist {
		return fault.New(api.CodePermissionDenied, "LAN Direct receive was not admitted to local history")
	}
	prepared, failure := s.maint.PrepareProcessed(ctx, processed, store.CatchupCandidate{}, nil)
	if failure != nil {
		return failure
	}
	defer prepared.Discard(s.hist.Dir)
	evictions, failure := i.publish(ctx, d, route, processed, prepared)
	if failure != nil {
		return failure
	}
	id := api.HistoryID(prepared.Item.ID)
	generation := ticket.auditGen
	s.maint.RecordEvictions(generation, evictions)
	if generation != 0 {
		ticket.auditTransfer = &api.AuditReceiveTransfer{Route: string(api.RouteLANDirect), DeliveryMode: string(api.DeliveryLive)}
		s.auditRecordReceive(ticket, processed.Content, processed.AuditRecs, processed.Policy, id, nil)
	}
	s.maint.NotifyCommitted(generation, prepared)
	return nil
}

func (i *lanInbox) publish(ctx context.Context, d *lan.Download, route *Route, processed *plugins.ProcessedContent, prepared *history.Prepared) ([]history.Eviction, *fault.Error) {
	s := i.s
	s.rt.Commits.RLock()
	defer s.rt.Commits.RUnlock()
	if ctx.Err() != nil || route.Discarded() || !d.Current() {
		return nil, fault.New(api.CodePermissionDenied, "LAN Direct receive is no longer authorized")
	}
	defer s.maint.BeginPublication(ctx, prepared)()
	s.rt.Lock()
	defer s.rt.Unlock()
	if route.Discarded() {
		return nil, fault.New(api.CodeCancelled, "LAN Direct receive was discarded")
	}
	if i.policyLocked(string(i.ticket.source), true) != "" || !d.Current() {
		return nil, fault.New(api.CodePermissionDenied, "LAN Direct receive is no longer authorized")
	}
	evictions, failure := s.maint.CommitLocked(ctx, processed, prepared, &i.dedup, false)
	if failure == nil {
		s.maint.PublishLocked(api.HistoryID(prepared.Item.ID), evictions)
		route.Seal()
	}
	return evictions, failure
}
