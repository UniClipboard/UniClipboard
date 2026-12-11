package engine

import (
	"context"

	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
)

// lanHost supplies the shared runtime, publication and receipt operations
// used by an installed LAN adapter.
type lanHost struct {
	admitWork        func() func()
	spawnChild       func(func()) // caller holds Engine.mu or has admitted work
	sendContext      func() context.Context
	filePolicy       func(string, bool) string
	reconcileControl func()
	classifyFailure  func(error) (DiagnosticResult, Code)
	ops              receiveOperationHooks
	auditGeneration  func() int64
	auditRejection   func(string, DiagnosticContentKind, int64, int, string)
	clipReceived     func(string, string, string) bool
	fileReceipt      func(string, string) (store.Dedup, bool, error)
	commitFiles      func(context.Context, lanKey, ContentInput, store.Dedup, receiveTicket, func(lanKey) string) *Error
}

func (e *Engine) lanHost(b *peerProcBackend) lanHost {
	host := lanHost{
		admitWork:        e.admitLANWork,
		spawnChild:       e.lifecycle.opWG.Go,
		sendContext:      e.peerSendContext,
		filePolicy:       func(peer string, inbound bool) string { return e.lanFilePolicy(b, peer, inbound) },
		reconcileControl: func() { e.reconcileLAN(false) },
		classifyFailure:  e.classifyPeerSendFailure,
		ops:              e.receiveOperationHooks(),
		auditGeneration:  e.auditGeneration,
		clipReceived:     e.lanClipReceived,
		fileReceipt:      e.lanFileReceipt,
		commitFiles: func(ctx context.Context, key lanKey, input ContentInput, dedup store.Dedup, ticket receiveTicket, controlReady func(lanKey) string) *Error {
			return e.commitLANFiles(ctx, b, key, input, dedup, ticket, controlReady)
		},
	}
	if e.audit != nil {
		host.auditRejection = func(peer string, kind DiagnosticContentKind, size int64, files int, reason string) {
			e.auditRecordReceiveRejected(peer, b.id, RouteLANDirect, kind, size, files, reason)
		}
	}
	return host
}

func (e *Engine) admitLANWork() func() {
	if !e.startPeerWork() {
		return nil
	}
	return e.lifecycle.opWG.Done
}

func (e *Engine) lanFilePolicy(b *peerProcBackend, peer string, inbound bool) string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lanFilePolicyLocked(b, peer, inbound)
}

func (e *Engine) lanFilePolicyLocked(b *peerProcBackend, peer string, inbound bool) string {
	settings := e.settings.value.Sync
	running, backendFiles := e.lifecycle.life == LifecycleRunning && e.lifecycle.netUp, e.policyLocked(b.id).Files
	switch {
	case !running || !settings.Enabled || !settings.LanDirect.Enabled || !b.syncEnabled(peer):
		return "sync_disabled"
	case !settings.Files || !backendFiles || (inbound && !b.bindingPolicy(peer).Files.AllowsReceive()):
		return "files_disabled"
	default:
		return ""
	}
}

func (e *Engine) lanClipReceived(peer, transfer, view string) bool {
	key := store.DedupKey{Source: peer, Transfer: transfer, View: view}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.receives.ordinaryInFlight(key) {
		return false
	}
	d := e.dedupRecord(key)
	seen, _, err := e.st.LookupDedup(d.Key, d.NowMs, d.TTLMs)
	return err == nil && seen
}

func (e *Engine) lanFileReceipt(peer, transfer string) (store.Dedup, bool, error) {
	d := e.dedupRecord(store.DedupKey{Source: peer, Transfer: transfer, View: "lan_direct"})
	_, committed, err := e.st.LookupDedup(d.Key, d.NowMs, d.TTLMs)
	return d, committed, err
}

// commitLANFiles prepares history for verified roots. It commits history and
// a deduplication record if the final admission checks pass.
func (e *Engine) commitLANFiles(ctx context.Context, b *peerProcBackend, key lanKey, input ContentInput, dedup store.Dedup, ticket receiveTicket, controlReady func(lanKey) string) *Error {
	handle, err := e.importContent(ctx, input)
	if err != nil {
		return asError(err)
	}
	e.cs.mu.Lock()
	c := e.cs.contents[handle.Content.ID]
	e.cs.retainLocked(c)
	e.cs.mu.Unlock()
	defer func() { _ = e.ReleaseContent(context.Background(), handle.LeaseID) }()
	processed, failure := e.processContent(ctx, pipelineReceived, c, pipelineOrigin{kind: "remote_device", deviceID: DeviceID(key.peer)})
	if failure != nil {
		return failure
	}
	defer e.cs.unref(processed.c)
	if !processed.policy.Persist {
		return newErr(CodePermissionDenied, "LAN Direct receive was not admitted to local history")
	}
	prepared, failure := e.prepareHistory(ctx, processed)
	if failure != nil {
		return failure
	}
	defer prepared.discard(e.hist.dir)
	e.commitGate.RLock()
	if ctx.Err() != nil || controlReady(key) != "" {
		e.commitGate.RUnlock()
		return newErr(CodePermissionDenied, "LAN Direct receive is no longer authorized")
	}
	e.publishMu.Lock()
	e.hist.mu.Lock()
	e.mu.Lock()
	var evictions []historyEviction
	id := HistoryID(prepared.item.ID)
	if e.lanFilePolicyLocked(b, key.peer, true) != "" ||
		(key.local != nil && !b.lanCandidateAuthorized(key.peer, key.local.candidate)) {
		failure = newErr(CodePermissionDenied, "LAN Direct receive is no longer authorized")
	} else {
		evictions, failure = e.commitPreparedHistoryLocked(ctx, processed, prepared, &dedup, false)
		if failure == nil {
			e.publishHistoryLocked(id, evictions)
		}
	}
	e.mu.Unlock()
	e.hist.mu.Unlock()
	e.publishMu.Unlock()
	e.commitGate.RUnlock()
	if failure != nil {
		return failure
	}
	generation := ticket.auditGen
	e.recordHistoryEvictions(generation, evictions)
	ticket.auditTransfer = &AuditReceiveTransfer{Route: string(RouteLANDirect), DeliveryMode: string(DeliveryLive)}
	e.auditRecordReceive(ticket, processed.c, processed.auditRecs, processed.policy, id, nil)
	e.enqueueCommitEnrichment(generation, string(id), string(historyKindOf(processed.item.Type)), processed.policy.Tags)
	e.notifyObservers(plugin.EventCommitted, string(id))
	return nil
}
