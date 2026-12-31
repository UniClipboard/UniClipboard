package receive

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/engine/api/directory"
	"github.com/uniclipboard/unic/engine/internal/content"
	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/observability"
	"github.com/uniclipboard/unic/engine/internal/policy"
	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/syncdiag"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
	"github.com/uniclipboard/unic/sourceapp"
)

// Admission owns a route, its claims and its byte reservations until
// completion. Expiry, transport failure and success consume it exactly once.
type Admission struct {
	svc     *Service
	ticket  receiveTicket
	once    sync.Once
	outcome Outcome
}

type receiveTicket struct {
	authorizedRevision uint64 // Paired binding at final authorization, for binary echo checks.

	quality           syncdiag.RelaySpan
	route             *Route
	claim             receiveClaim
	relaySignature    string
	lan               *lanReceiveCommit
	workCtx           context.Context
	runCtx            context.Context
	sourceApplication *sourceapp.Application
	traceCtx          context.Context
	endTrace          func(api.TraceSpanFinish)
	started           time.Time
	kind              api.DiagnosticContentKind
	backend           api.PluginID
	source            api.DeviceID
	channel           string
	deliveryMode      api.DeliveryMode
	catchup           bool
	catchupText       bool
	sendView          string
	catchupTraceID    string
	sendSeq           uint64
	sendIntent        string
	saveImageCopy     bool
	ephemeral         bool
	reservation       *content.Incoming
	originalSizes     map[string]int64
	backendPolicy     api.BackendSyncPolicy
	admittedPolicy    api.BackendSyncPolicy
	auditGen          int64
	auditTransfer     *api.AuditReceiveTransfer
}

func (s *Service) dedupRecord(k store.DedupKey) store.Dedup {
	return store.Dedup{
		Key: k, NowMs: time.Now().UnixMilli(),
		TTLMs: s.pol.Resources.SyncDedupTTL.Milliseconds(), Max: s.pol.Resources.MaxSyncDedupEntries,
	}
}

func allowsAny(parts []ReceivePart, pol api.BackendSyncPolicy) bool {
	allowed := false
	for _, p := range parts {
		if p.File || p.MIME == directory.MIME {
			return pol.Files
		}
		allowed = allowed || policy.Rules(pol).Allows(policy.Receive, p.File, p.MIME)
	}
	return allowed
}

func receivePartsKind(parts []ReceivePart) api.DiagnosticContentKind {
	kind := api.DiagnosticContentKind("unknown")
	for _, p := range parts {
		k := api.DiagnosticContentKind("text")
		if p.File {
			k = "files"
		} else if strings.HasPrefix(p.MIME, "image/") {
			k = "image"
		}
		if kind == "unknown" {
			kind = k
		} else if kind != k {
			kind = "mixed"
		}
	}
	return kind
}

func (s *Service) receiveContent(t *receiveTicket, snap clip.Snapshot, dir string) (*content.Object, *fault.Error) {
	c := s.cs.NewObject()
	c.Source, c.Dir = t.sourceApplication.Clone(), dir
	for _, part := range snap.Parts {
		p := &content.Part{Data: part.Data, Desc: api.PartDescriptor{ID: c.NextPart(), Kind: api.PartRepresentation, MIME: part.Format, Size: int64(len(part.Data))}}
		if clip.IsOriginalImage(part.Format) {
			if t.originalSizes[part.Format] == 0 || t.originalSizes[part.Format] != part.Size {
				return nil, fault.New(api.CodeInvalidArgument, "received image size differs from admission")
			}
			delete(t.originalSizes, part.Format)
			if err := s.cs.ValidateOriginal(t.workCtx, dir, part); err != nil {
				return nil, err
			}
			p.Data, p.Path, p.SHA256, p.Desc.Size = nil, part.Path, part.SHA256, part.Size
		}
		if !policy.Rules(t.admittedPolicy).Allows(policy.Receive, false, part.Format) {
			continue
		}
		c.Parts = append(c.Parts, p)
		c.Total += p.Desc.Size
	}
	if len(t.originalSizes) != 0 {
		return nil, fault.New(api.CodeInvalidArgument, "an admitted original image is missing")
	}
	if t.admittedPolicy.Files {
		for _, f := range snap.Files {
			c.Parts = append(c.Parts, &content.Part{Path: f.Path, Desc: api.PartDescriptor{ID: c.NextPart(), Kind: api.PartFile, MIME: "application/octet-stream", Name: f.Name, Size: f.Size}})
			c.Total += f.Size
		}
	}
	return c, nil
}

func diagnosticBackend(id api.PluginID) api.DiagnosticBackend {
	return observability.DiagnosticBackendFor(string(id), id == api.BackendTailcat)
}

func (s *Service) startReceiveTrace(backend api.PluginID, kind api.DiagnosticContentKind, parent string) (context.Context, func(api.TraceSpanFinish)) {
	return s.obs.StartSpan(context.Background(), api.TraceSpanSpec{
		Name: "unic.sync.receive", Kind: api.TraceSpanServer, RemoteParent: parent,
		Backend: diagnosticBackend(backend), ContentKind: kind,
	})
}

func (s *Service) finishReceiveTrace(t *receiveTicket, outcome api.DiagnosticResult, code api.Code) {
	backend := diagnosticBackend(t.backend)
	t.endTrace(api.TraceSpanFinish{Result: outcome, Code: code, Backend: backend, ContentKind: t.kind})
	var elapsed time.Duration
	if !t.started.IsZero() {
		elapsed = time.Since(t.started)
	}
	s.obs.Diagnostic(context.Background(), api.DiagnosticRecord{
		Stage: "receive", Result: outcome, Code: code, Backend: backend, ContentKind: t.kind, Duration: elapsed,
	})
	if outcome == "failed" || outcome == "rejected" {
		s.obs.LogPipelineFailure(context.Background(), "receive", outcome, backend, t.kind, code)
	}
}

func checkReceiveManifest(parts []ReceivePart, fileMax int64) error {
	for i, p := range parts {
		if p.MIME == directory.MIME && (i != 0 || p.File) {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
	}
	if len(parts) == 0 || parts[0].MIME != directory.MIME {
		return nil
	}
	if fileMax == 0 {
		return rpc.NewError(rpc.CodeLimitExceeded)
	}
	for _, p := range parts[1:] {
		if !p.File {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
	}
	return nil
}

func (s *Service) checkClipLimits(parts []ReceivePart, route api.TransportRoute) error {
	s.rt.Lock()
	lim := s.pol.Settings.Limits
	fileMax := s.pol.Settings.Sync.CrossNetworkFileMaxBytes
	s.rt.Unlock()
	// Only the authenticated LAN stream sets this route. Retain the ordinary
	// batch ceiling even when the receiver disables cross-network files.
	if route == api.RouteLANDirect {
		fileMax = wire.HardCrossNetworkFileMaxBytes
	}
	if err := checkReceiveManifest(parts, fileMax); err != nil {
		return err
	}
	remaining := min(int64(wire.MaxTotal), lim.MaxTotalBytes)
	fileRemaining := fileMax
	for _, p := range parts {
		if p.MIME == directory.ReferenceMIME || (p.MIME == directory.MIME && (p.Size <= 0 || p.Size > directory.MaxManifest)) {
			return rpc.NewError(rpc.CodeInvalidArgument)
		}
		if p.Size < 0 || p.Size > remaining {
			return rpc.NewError(rpc.CodeLimitExceeded)
		}
		limit := int64(wire.MaxPartBytes)
		switch {
		case p.File:
			if fileMax == 0 {
				return rpc.NewError(rpc.CodeLimitExceeded)
			}
			limit = min(int64(wire.MaxFileBytes), policy.FileByteLimit(lim), fileRemaining)
			fileRemaining -= p.Size
		case clip.IsOriginalImage(p.MIME):
			limit = clip.MaxOriginalImageBytes
		}
		if p.Size > limit {
			return rpc.NewError(rpc.CodeLimitExceeded)
		}
		remaining -= p.Size
	}
	return nil
}

func (req *ReceiveRequest) validateParts() (fileBytes int64, originals map[string]int64, valid bool) {
	if req.Total < 0 || len(req.Parts) == 0 || req.Origin != string(req.Source) || req.Transfer == "" || req.View == "" {
		return 0, nil, false
	}
	remaining := req.Total
	for _, p := range req.Parts {
		if p.Size < 0 || (!p.File && p.Size == 0) || p.Size > remaining {
			return 0, nil, false
		}
		remaining -= p.Size
		if p.File {
			fileBytes += p.Size
			continue
		}
		if !clip.IsOriginalImage(p.MIME) {
			continue
		}
		// LAN original-image admission also requires the verified stream.
		peer := req.Channel == "" && (req.Backend == api.BackendTailcat ||
			req.Backend == api.LANInstance && req.LAN != nil)
		if (!peer && !req.authorizedChannel) || req.Ephemeral || p.Size > clip.MaxOriginalImageBytes || originals[p.MIME] != 0 {
			return 0, nil, false
		}
		if originals == nil {
			originals = make(map[string]int64)
		}
		originals[p.MIME] = p.Size
	}
	return fileBytes, originals, remaining == 0
}

func (s *Service) admitPolicy(t *receiveTicket, parts []ReceivePart) bool {
	device := t.channel == "" && !t.ephemeral && t.source != ""
	var binding api.BindingSyncPolicy
	if device {
		if b, err := s.st.InstanceBinding(string(t.source), string(t.backend)); err == nil {
			binding = b.Policy
		}
	}
	s.rt.Lock()
	enabled := s.rt.Active() && s.pol.Settings.Sync.Enabled
	t.runCtx = s.rt.Run()
	t.backendPolicy = s.pol.BackendPolicyLocked(t.backend)
	s.rt.Unlock()
	t.admittedPolicy = t.backendPolicy
	if device {
		t.admittedPolicy = policy.ForBinding(t.backendPolicy, policy.Receive, binding)
	}
	return enabled && allowsAny(parts, t.admittedPolicy)
}

// AdmitReceive evaluates policy, dedup, and storage reservation for an incoming offer.
func (s *Service) AdmitReceive(req ReceiveRequest) (*Admission, bool) {
	a, result := s.admitReceiveWithResult(req)
	return a, result == receiveAdmitted
}

func (s *Service) admitReceiveWithResult(req ReceiveRequest) (_ *Admission, result receiveResult) {
	a := &Admission{svc: s}
	t := &a.ticket
	t.started, t.backend, t.kind = time.Now(), req.Backend, receivePartsKind(req.Parts)
	traceCtx, endTrace := s.startReceiveTrace(t.backend, t.kind, req.TraceParent)
	t.endTrace = endTrace
	outcome, code := api.DiagnosticResult("rejected"), api.CodeInvalidArgument
	defer func() {
		if result != receiveAdmitted {
			s.finishReceiveTrace(t, outcome, code)
		}
	}()
	if req.SourceApplication.Validate() != nil {
		return nil, receiveRejected
	}
	if req.Ctx != nil && req.Ctx.Err() != nil {
		outcome, code = "cancelled", api.CodeCancelled
		return nil, receiveRejected
	}
	files, originals, valid := req.validateParts()
	if !valid {
		return nil, receiveRejected
	}
	t.source, t.channel, t.ephemeral = req.Source, req.Channel, req.Ephemeral
	if !s.admitPolicy(t, req.Parts) {
		outcome, code = "policy_filtered", ""
		return nil, receiveRejected
	}
	if req.Relay != nil {
		t.quality = req.Relay.quality
		t.route = req.Relay.route
	} else {
		t.route = NewRoute()
	}
	result, outcome, code = s.claimReceive(t, req)
	if result != receiveAdmitted {
		return nil, result
	}
	if req.Relay != nil {
		t.auditGen = min(t.auditGen, req.Relay.auditGen)
		if t.claim.hedge == nil {
			t.relaySignature = req.Relay.signature
		}
	}
	if s.storeReceivedFile != nil {
		files = 0
	}
	t.reservation = s.cs.BeginIncoming(req.Total+int64(len(req.SourceApplication.Encode())), files, func(shortfall int64) bool {
		return s.reclaimReceipt() || (s.maint != nil && s.maint.Evict(shortfall))
	})
	if t.reservation == nil {
		t.claim.release(s)
		s.rt.Lock()
		s.ev.Publish(nil, api.EventResourceWarning)
		s.rt.Unlock()
		outcome, code = "rejected", api.CodeResourceExhausted
		return nil, receiveRejected
	}
	t.workCtx = req.Ctx
	if t.workCtx == nil {
		t.workCtx = t.runCtx
	}
	t.lan, t.originalSizes = req.LAN, originals
	t.traceCtx = s.obs.InheritTrace(context.Background(), traceCtx)
	t.sourceApplication, t.auditTransfer = req.SourceApplication.Clone(), req.AuditTransfer
	t.saveImageCopy = req.SendIntent == clip.SendIntentShare && req.SendSeq != 0 &&
		!req.Ephemeral && req.Channel == "" && len(req.Parts) == 1 &&
		!req.Parts[0].File && content.IsImageRepresentation(req.Parts[0].MIME)
	t.sendView, t.sendSeq, t.sendIntent = req.View, req.SendSeq, req.SendIntent
	t.catchup, t.deliveryMode = req.CatchupID != "", req.DeliveryMode
	if t.deliveryMode == "" {
		t.deliveryMode = api.DeliveryLive
	}
	return a, receiveAdmitted
}

type receiveClaim struct {
	key        store.DedupKey
	hedge      *hedgeReceive
	hedgeRoute uint8
	catchupKey catchupReceiveKey
}

func (c *receiveClaim) identity() hedgeIdentity {
	return hedgeIdentity{c.key.Source, c.key.Transfer}
}

func (c *receiveClaim) releaseLocked(s *Service) {
	if c.hedge == nil {
		delete(s.dedupInflight, c.key)
	} else {
		c.hedge.delivery.Release(c.hedgeRoute)
		s.releaseHedgeLocked(c.identity(), c.hedge)
	}
	if c.catchupKey.sequence != 0 {
		s.catchup.releaseReceive(c.catchupKey)
	}
}

func (c *receiveClaim) release(s *Service) {
	s.rt.Lock()
	c.releaseLocked(s)
	s.rt.Unlock()
}

// claimReceive atomically checks and claims wire/hedge identity and catch-up
// send-sequence occupancy under a single runtime lock acquisition.
func (s *Service) claimReceive(t *receiveTicket, req ReceiveRequest) (receiveResult, api.DiagnosticResult, api.Code) {
	source := string(req.Source)
	if req.Channel != "" {
		source = "channel:" + req.Channel
	}
	t.claim.key = store.DedupKey{Source: source, Transfer: req.Transfer, View: req.View}
	t.catchupText = req.catchupVersionedText()
	// Receipt deduplication spans peer paths. Only the requesting backend owns a catch-up.
	if req.CatchupID != "" && (!t.catchupText || req.Backend != api.BackendTailcat) {
		return receiveRejected, "rejected", api.CodeInvalidArgument
	}

	s.rt.Lock()
	if result, outcome, code := s.claimWireLocked(t, req); result != receiveAdmitted {
		s.rt.Unlock()
		return result, outcome, code
	}
	var dedupTraceID string
	result := receiveAdmitted
	if t.catchupText {
		now := time.Now()
		key := catchupReceiveKey{peer: req.Source, sequence: req.SendSeq}
		owner := &t.claim.catchupKey
		if d := t.claim.hedge; d != nil {
			owner = &d.catchupKey
		}
		result = s.catchup.claimReceive(s.st, owner, key, req.CatchupID, req.View, now, s.pol.Resources.SyncDedupTTL)
		if result != receiveAdmitted {
			t.claim.releaseLocked(s)
			if result == receiveLogicalDuplicate || result == receiveAlreadyProcessed || (req.CatchupID != "" && result == receiveInFlight) {
				dedupTraceID = s.catchup.request(req.Source, req.SendSeq, now).requestTraceID
			}
		}
	}
	s.rt.Unlock()

	if result == receiveAdmitted {
		return result, "", ""
	}
	if result == receiveRejected {
		return result, "rejected", api.CodeInvalidArgument
	}
	if dedupTraceID != "" {
		s.obs.RecordCatchupReceiveDedup(dedupTraceID)
	}
	return result, "duplicate", ""
}

func (s *Service) claimWireLocked(t *receiveTicket, req ReceiveRequest) (receiveResult, api.DiagnosticResult, api.Code) {
	c := &t.claim
	id := c.identity()
	if req.HedgeView != "" {
		shared, result := s.claimHedgeLocked(id, req.HedgeView, req.HedgeRoute, t.route)
		if result != receiveAdmitted {
			return result, "rejected", api.CodeInvalidArgument
		}
		c.key, c.hedge, c.hedgeRoute = hedgeCommitKey(id, req.HedgeView), shared, req.HedgeRoute
		t.auditGen = shared.auditGen
		return receiveAdmitted, "", ""
	}
	if _, busy := s.dedupInflight[c.key]; busy || s.hedgeReceives[id] != nil {
		return receiveInFlight, "duplicate", ""
	}
	seen, histCommitted, conflict, err := s.st.LookupOrdinaryReceiveDedup(c.key, time.Now().UnixMilli(), s.pol.Resources.SyncDedupTTL.Milliseconds())
	switch {
	case err != nil:
		return receiveRejected, "failed", api.CodeInternal
	case conflict:
		return receiveRejected, "duplicate", ""
	case seen && histCommitted:
		return receiveAlreadyCommittedHistory, "duplicate", ""
	case seen:
		return receiveAlreadyProcessed, "duplicate", ""
	}
	s.dedupInflight[c.key] = struct{}{}
	t.auditGen = s.obs.Generation()
	return receiveAdmitted, "", ""
}
