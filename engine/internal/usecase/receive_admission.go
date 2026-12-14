package usecase

import (
	"context"
	"time"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"

	syncpolicy "github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/directory"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

func (e *Node) startReceiveTrace(backend ids.Plugin, kind DiagnosticContentKind, parent string) (context.Context, func(TraceSpanFinish)) {
	return e.startSpan(context.Background(), TraceSpanSpec{
		Name: "unic.sync.receive", Kind: TraceSpanServer, RemoteParent: parent,
		Backend: diagnosticBackend(backend), ContentKind: kind,
	})
}

func (e *Node) finishReceiveTrace(t *receiveTicket, outcome DiagnosticResult, code fault.Code) {
	backend := diagnosticBackend(t.backend)
	t.endTrace(TraceSpanFinish{Result: outcome, Code: code, Backend: backend, ContentKind: t.kind})
	var elapsed time.Duration
	if !t.started.IsZero() {
		elapsed = time.Since(t.started)
	}
	e.diagnostic(context.Background(), DiagnosticRecord{
		Stage: "receive", Result: outcome, Code: code, Backend: backend, ContentKind: t.kind, Duration: elapsed,
	})
	if outcome == "failed" || outcome == "rejected" {
		e.logPipelineFailure(context.Background(), "receive", outcome, backend, t.kind, code)
	}
}

// A manifest must be the first representation and precede only files.
// Check its shape before inspecting byte limits so errors retain precedence.
func checkReceiveManifest(parts []receivePart, fileMax int64) error {
	for i, p := range parts {
		if p.mime == directory.MIME && (i != 0 || p.file) {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
	}
	if len(parts) == 0 || parts[0].mime != directory.MIME {
		return nil
	}
	if fileMax == 0 {
		return rpc.NewError(rpc.CodeLimitExceeded)
	}
	for _, p := range parts[1:] {
		if !p.file {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
	}
	return nil
}

// Peer sessions and verified Relay envelopes share the same byte limits.
func (e *Node) checkClipLimits(parts []receivePart) error {
	e.lifetime.Lock()
	lim := e.settings.Limits
	fileMax := e.settings.Sync.CrossNetworkFileMaxBytes
	e.lifetime.Unlock()
	if err := checkReceiveManifest(parts, fileMax); err != nil {
		return err
	}
	remaining := min(int64(wire.MaxTotal), lim.MaxTotalBytes)
	fileRemaining := fileMax
	for _, p := range parts {
		if p.mime == directory.ReferenceMIME || (p.mime == directory.MIME && (p.size <= 0 || p.size > directory.MaxManifest)) {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
		if p.size < 0 || p.size > remaining {
			return rpc.NewError(rpc.CodeLimitExceeded)
		}
		limit := int64(wire.MaxPartBytes)
		switch {
		case p.file:
			if fileMax == 0 {
				return rpc.NewError(rpc.CodeLimitExceeded)
			}
			limit = min(int64(wire.MaxFileBytes), lim.fileByteLimit(), fileRemaining)
			fileRemaining -= p.size
		case clip.IsOriginalImage(p.mime):
			limit = clip.MaxOriginalImageBytes
		}
		if p.size > limit {
			return rpc.NewError(rpc.CodeLimitExceeded)
		}
		remaining -= p.size
	}
	return nil
}

// validateParts reconciles the complete declaration before filtering any part.
func (req *receiveRequest) validateParts() (fileBytes int64, originals map[string]int64, valid bool) {
	if req.total < 0 || len(req.parts) == 0 || req.origin != string(req.source) || req.transfer == "" || req.view == "" {
		return 0, nil, false
	}
	remaining := req.total
	for _, p := range req.parts {
		if p.size < 0 || (!p.file && p.size == 0) || p.size > remaining {
			return 0, nil, false
		}
		remaining -= p.size
		if p.file {
			fileBytes += p.size
			continue
		}
		if !clip.IsOriginalImage(p.mime) {
			continue
		}
		if req.backend != BackendTailcat || req.channel != "" || req.ephemeral || p.size > clip.MaxOriginalImageBytes || originals[p.mime] != 0 {
			return 0, nil, false
		}
		if originals == nil {
			originals = make(map[string]int64)
		}
		originals[p.mime] = p.size
	}
	return fileBytes, originals, remaining == 0
}

func (e *Node) admitPolicy(t *receiveTicket, parts []receivePart) bool {
	device := t.channel == "" && !t.ephemeral && t.source != ""
	var binding store.BindingPolicy
	if device {
		if b, err := e.st.InstanceBinding(string(t.source), string(t.backend)); err == nil {
			binding = b.Policy
		}
	}
	e.lifetime.Lock()
	enabled := e.lifetime.Active() && e.settings.Sync.Enabled
	t.runCtx = e.lifetime.Run()
	t.backendPolicy = e.policyLocked(t.backend)
	e.lifetime.Unlock()
	t.admittedPolicy = t.backendPolicy
	if device {
		t.admittedPolicy = t.backendPolicy.forBinding(syncpolicy.Receive, binding)
	}
	return enabled && allowsAny(parts, t.admittedPolicy)
}

func (e *Node) admitReceive(req receiveRequest) (*receiveAdmission, bool) {
	a, result := e.admitReceiveWithResult(req)
	return a, result == receiveAdmitted
}

func (e *Node) admitReceiveWithResult(req receiveRequest) (_ *receiveAdmission, result receiveResult) {
	a := &receiveAdmission{engine: e}
	t := &a.ticket
	t.started, t.backend, t.kind = time.Now(), req.backend, receivePartsKind(req.parts)
	traceCtx, endTrace := e.startReceiveTrace(t.backend, t.kind, req.traceParent)
	t.endTrace = endTrace
	outcome, code := DiagnosticResult("rejected"), fault.InvalidArgument
	defer func() {
		if result != receiveAdmitted {
			e.finishReceiveTrace(t, outcome, code)
		}
	}()
	if req.sourceApplication.Validate() != nil {
		return nil, receiveRejected
	}
	if req.ctx != nil && req.ctx.Err() != nil {
		outcome, code = "cancelled", fault.Cancelled
		return nil, receiveRejected
	}
	files, originals, valid := req.validateParts()
	if !valid {
		return nil, receiveRejected
	}
	t.source, t.channel, t.ephemeral = req.source, req.channel, req.ephemeral
	if !e.admitPolicy(t, req.parts) {
		outcome, code = "policy_filtered", ""
		return nil, receiveRejected
	}
	if req.relay != nil {
		t.route = req.relay.route
	} else {
		t.route = receive.NewRoute()
	}
	result, outcome, code = e.claimReceive(t, req)
	if result != receiveAdmitted {
		return nil, result
	}
	if req.relay != nil {
		t.auditGen = min(t.auditGen, req.relay.auditGen)
		if t.claim.hedge == nil {
			t.relaySignature = req.relay.signature
		}
	}
	if e.opts.StoreReceivedFile != nil {
		files = 0
	}
	t.reservation = e.cs.BeginIncoming(req.total+int64(len(req.sourceApplication.Encode())), files, func(shortfall int64) bool {
		return e.reclaimReceipt() || e.evictHistory(shortfall)
	})
	if t.reservation == nil {
		t.claim.release(e)
		e.commit(EventResourceWarning)
		outcome, code = "rejected", fault.ResourceExhausted
		return nil, receiveRejected
	}
	t.workCtx = req.ctx
	if t.workCtx == nil {
		t.workCtx = t.runCtx
	}
	t.lan, t.originalSizes = req.lan, originals
	t.traceCtx = e.inheritTrace(context.Background(), traceCtx)
	t.sourceApplication, t.auditTransfer = req.sourceApplication.Clone(), req.auditTransfer
	t.sendView, t.sendSeq, t.sendIntent = req.view, req.sendSeq, req.sendIntent
	t.catchup, t.deliveryMode = req.catchupID != "", req.deliveryMode
	if t.deliveryMode == "" {
		t.deliveryMode = DeliveryLive
	}
	return a, receiveAdmitted
}

// One route holds a wire claim and, for versioned text, a logical claim.
// The wire claim always ends before the logical one.
type receiveClaim struct {
	key            store.DedupKey
	hedge          *hedgeReceive
	hedgeRoute     uint8
	releaseVersion func()
}

func (c *receiveClaim) identity() hedgeIdentity {
	return hedgeIdentity{c.key.Source, c.key.Transfer}
}

func (c *receiveClaim) release(e *Node) {
	e.lifetime.Lock()
	if c.hedge == nil {
		delete(e.dedupInflight, c.key)
	} else {
		c.hedge.delivery.Release(c.hedgeRoute)
		e.releaseHedgeLocked(c.identity(), c.hedge)
	}
	e.lifetime.Unlock()
	if c.releaseVersion != nil {
		c.releaseVersion()
	}
}

func (e *Node) claimReceive(t *receiveTicket, req receiveRequest) (receiveResult, DiagnosticResult, fault.Code) {
	source := string(req.source)
	if req.channel != "" {
		source = "channel:" + req.channel
	}
	t.claim.key = store.DedupKey{Source: source, Transfer: req.transfer, View: req.view}
	if result, outcome, code := e.claimWire(t, req); result != receiveAdmitted {
		return result, outcome, code
	}
	t.catchupText = req.catchupVersionedText()
	release, result := e.claimCatchupReceive(req, t.catchupText)
	if result == receiveAdmitted {
		t.claim.releaseVersion = release
		return result, "", ""
	}
	t.claim.release(e)
	if result == receiveRejected {
		return result, "rejected", fault.InvalidArgument
	}
	if result == receiveLogicalDuplicate || result == receiveAlreadyProcessed || req.catchupID != "" && result == receiveInFlight {
		e.lifetime.Lock()
		e.auditCatchupReceiveDedup(e.catchup.request(req.source, req.sendSeq, time.Now()).requestTraceID)
		e.lifetime.Unlock()
	}
	return result, "duplicate", ""
}

func (e *Node) claimWire(t *receiveTicket, req receiveRequest) (receiveResult, DiagnosticResult, fault.Code) {
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	c := &t.claim
	id := c.identity()
	if req.hedgeView != "" {
		shared, result := e.claimHedgeLocked(id, req.hedgeView, req.hedgeRoute, t.route)
		if result != receiveAdmitted {
			return result, "rejected", fault.InvalidArgument
		}
		c.key, c.hedge, c.hedgeRoute = hedgeCommitKey(id, req.hedgeView), shared, req.hedgeRoute
		t.auditGen = shared.auditGen
		return receiveAdmitted, "", ""
	}
	if _, busy := e.dedupInflight[c.key]; busy || e.hedgeReceives[id] != nil {
		return receiveInFlight, "duplicate", ""
	}
	seen, history, conflict, err := e.st.LookupOrdinaryReceiveDedup(c.key, time.Now().UnixMilli(), e.res.SyncDedupTTL.Milliseconds())
	switch {
	case err != nil:
		return receiveRejected, "failed", fault.Internal
	case conflict:
		return receiveRejected, "duplicate", ""
	case seen && history:
		return receiveAlreadyCommittedHistory, "duplicate", ""
	case seen:
		return receiveAlreadyProcessed, "duplicate", ""
	}
	e.dedupInflight[c.key] = struct{}{}
	t.auditGen = e.auditGeneration()
	return receiveAdmitted, "", ""
}
