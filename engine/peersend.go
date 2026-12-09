package engine

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"io"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/clip"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// Sending through an out-of-process peer_sessions backend (sync-backend
// contract §4). The Engine picks the connected peers, hands each one a
// backend.send of its own and answers authorize_send / open_send_part from the
// committed view. Per peer there is one send in flight and at most one waiting.
// Explicit sends take priority over automatic sends.

var errPeerSendSuperseded = errors.New("peer send superseded by an explicit send")

// OriginalImageUpgradeMessage identifies the upgrade hint on an unsupported
// original-image target for clients that localize the Engine error.
const OriginalImageUpgradeMessage = "the receiving device needs a newer version to receive original images"

func containsOriginalImage(set sendSet) bool {
	return slices.ContainsFunc(set.parts, func(p *partRec) bool {
		return p.desc.Kind == PartRepresentation && clip.IsOriginalImage(p.desc.MIME)
	})
}

func containsV2OriginalImage(set sendSet) bool {
	return slices.ContainsFunc(set.parts, func(p *partRec) bool {
		return p.desc.Kind == PartRepresentation && clip.IsV2OriginalImage(p.desc.MIME)
	})
}

func unsupportedOriginalImage() *Error {
	return newErr(CodeUnsupported, OriginalImageUpgradeMessage)
}

type peerJob struct {
	ctx        context.Context
	submission context.Context
	manual     bool
	unwatch    func()
	run        func(context.Context)
	supersede  func()
	cancelled  func(error)
}

type peerQueue struct {
	active  *peerJob
	cancel  context.CancelCauseFunc
	pending *peerJob
}

// enqueue runs j now or parks it behind the send in flight. A parked explicit
// send takes priority over a new automatic send. A new explicit send cancels
// the active automatic send and runs when that send has finished.
func (b *peerProcBackend) enqueue(ctx context.Context, peer string, j *peerJob) bool {
	b.queueMu.Lock()
	if err := j.submissionError(); err != nil {
		b.queueMu.Unlock()
		j.cancelled(err)
		return true
	}
	if b.q == nil {
		b.q = map[string]*peerQueue{}
	}
	q := b.q[peer]
	if q == nil {
		q = &peerQueue{}
		b.q[peer] = q
	}
	j.ctx = ctx
	if q.active != nil {
		old := q.pending
		if !j.manual && old != nil && old.manual && old.submissionError() == nil {
			b.queueMu.Unlock()
			j.supersede()
			return true
		}
		q.pending = j
		b.watchPendingLocked(q, j)
		cancelActive := j.manual && !q.active.manual
		cancel := q.cancel
		b.queueMu.Unlock()
		if cancelActive {
			cancel(errPeerSendSuperseded)
		}
		if old != nil {
			old.replaced()
		}
		return true
	}
	// Worker admission takes Engine.mu. Keep it independent of the session
	// lock: device-info updates already acquire Engine.mu before that lock.
	if !b.e.startPeerWork() {
		delete(b.q, peer)
		b.queueMu.Unlock()
		return false
	}
	ctx, cancel := context.WithCancelCause(j.ctx)
	q.active, q.cancel = j, cancel
	b.queueMu.Unlock()
	go func() {
		defer b.e.opWG.Done()
		for j != nil {
			j.run(ctx)
			cancel(nil)
			b.queueMu.Lock()
			j, q.pending = q.pending, nil
			if j == nil {
				delete(b.q, peer)
			} else {
				j.stopWatching()
				ctx, cancel = context.WithCancelCause(j.ctx)
				q.active, q.cancel = j, cancel
			}
			b.queueMu.Unlock()
		}
	}()
	return true
}

func (b *peerProcBackend) watchPendingLocked(q *peerQueue, j *peerJob) {
	if j.submission == nil {
		return
	}
	// The active peer worker already holds a count. Keep cancellation
	// reporting alive independently if that worker exits first.
	b.e.opWG.Add(1)
	unlink := context.AfterFunc(j.submission, func() {
		defer b.e.opWG.Done()
		b.queueMu.Lock()
		waiting := q.pending == j
		if waiting {
			q.pending = nil
		}
		b.queueMu.Unlock()
		if waiting {
			j.cancelled(j.submission.Err())
		}
	})
	j.unwatch = func() {
		if unlink() {
			b.e.opWG.Done()
		}
	}
}

func (j *peerJob) submissionError() error {
	if j.submission == nil {
		return nil
	}
	return j.submission.Err()
}

func (j *peerJob) stopWatching() {
	if j.unwatch != nil {
		j.unwatch()
	}
}

func (j *peerJob) replaced() {
	j.stopWatching()
	if err := j.submissionError(); err != nil {
		j.cancelled(err)
		return
	}
	j.supersede()
}

// startPeerWork admits a background send; it fails once the engine stops.
func (e *Engine) startPeerWork() bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.life != LifecycleRunning {
		return false
	}
	e.opWG.Add(1)
	return true
}

// liveTargets are the sessions that may be sent to right now, one per peer.
func (b *peerProcBackend) liveTargets() []session {
	b.am.Lock()
	var cand []session
	for _, s := range b.sess {
		if s.connected && s.ended.IsZero() {
			cand = append(cand, *s)
		}
	}
	b.am.Unlock()
	var out []session
	seen := map[string]bool{}
	sort.Slice(cand, func(i, j int) bool { return cand[i].conn < cand[j].conn })
	for _, s := range cand {
		if rev, ok := b.trustRevision(s.peerID); !ok || rev != s.trustRev || seen[s.peerID] {
			continue
		}
		seen[s.peerID] = true
		out = append(out, s)
	}
	return out
}

func rpcFromErr(err error) error {
	if err == nil {
		return nil
	}
	if re, ok := err.(*rpc.Error); ok {
		return re
	}
	return rpc.NewError(string(asError(err).Code))
}

func (b *peerProcBackend) clipOf(v backendView) rpc.Clip {
	c := rpc.Clip{SourceApplication: v.set.c.source.Clone(), WireID: v.id, Origin: b.e.ident.DeviceID(), AtMs: rpc.U64(max(v.tsMs, 0)), Hash: v.set.hash}
	if b.supportsSendSequence && v.sendSeq != 0 {
		c.SendSeq, c.SendIntent = rpc.U64(v.sendSeq), v.sendIntent()
	}
	for i, p := range v.set.parts {
		cp := rpc.ClipPart{Index: i, Size: rpc.U64(p.desc.Size)}
		if p.desc.Kind == PartFile {
			cp.Kind, cp.Name = "file", p.desc.Name
		} else {
			cp.Kind, cp.MIME = "representation", p.desc.MIME
		}
		c.Parts = append(c.Parts, cp)
	}
	return c
}

// Submit queues the view for every connected peer without waiting for the network.
func (b *peerProcBackend) Submit(ctx context.Context, v backendView, h backendHost) (bool, *Error) {
	e := b.e
	disp, ok := b.pb.(plugin.PeerDispatcher)
	if !ok {
		return false, newErr(CodeUnsupported, "the backend cannot send")
	}
	e.mu.Lock()
	rerr := e.needRunningLocked()
	paused := !e.settings.Value.Sync.Enabled
	e.mu.Unlock()
	switch {
	case ctx.Err() != nil:
		return false, ctxErr(ctx.Err())
	case rerr != nil:
		return false, rerr
	case paused:
		return false, newErr(CodeSyncDisabled, "sync is paused")
	}
	targets := b.liveTargets()
	if len(v.devices) > 0 {
		kept := targets[:0]
		for _, s := range targets {
			if slices.Contains(v.devices, DeviceID(s.peerID)) {
				kept = append(kept, s)
			}
		}
		targets = kept
	}
	liveSet := make(map[string]bool, len(targets))
	for _, s := range targets {
		liveSet[s.peerID] = true
	}
	relayPlans, relayErr := b.planRelayFallbacks(v, liveSet)
	if len(targets) == 0 && len(relayPlans) == 0 {
		if relayErr != nil {
			return false, relayErr
		}
		return false, nil
	}
	type plannedTarget struct {
		s    session
		key  targetKey
		view backendView
		clip rpc.Clip
	}
	planned := make([]plannedTarget, 0, len(targets))
	files := hasFiles(v.set.c)
	for _, s := range targets {
		pv := v
		if !v.manual {
			effPol := applyBindingSendPolicy(v.backendPolicy, b.bindingPolicy(s.peerID))
			var peerSet sendSet
			if !files || effPol.Files {
				peerSet = buildBackendSendSet(v.set.c, effPol, b.id == BackendTailcat)
			}
			if len(peerSet.parts) == 0 {
				if v.filtered != nil {
					*v.filtered = true
				}
				continue
			}
			pv.set = peerSet
		}
		planned = append(planned, plannedTarget{
			s:    s,
			key:  targetKey{backend: b.id, kind: TargetDevice, id: s.peerID},
			view: pv,
			clip: b.clipOf(pv),
		})
	}
	if len(planned) == 0 && len(relayPlans) == 0 {
		if relayErr != nil {
			return false, relayErr
		}
		return false, nil
	}
	keys := make([]targetKey, 0, len(planned)+len(relayPlans))
	ctxSubmission := v.workContext
	for _, pt := range planned {
		keys = append(keys, pt.key)
	}
	for _, rp := range relayPlans {
		keys = append(keys, rp.key)
	}
	if rerr := h.Register(keys); rerr != nil {
		return false, rerr
	}
	for _, pt := range planned {
		h.ReportRoute(pt.key, RouteP2P)
	}
	for _, rp := range relayPlans {
		h.ReportRoute(rp.key, RouteRelay)
	}
	e.mu.Lock()
	rc := e.sendCtx
	e.mu.Unlock()
	for _, pt := range planned {
		k, s, pv, clip := pt.key, pt.s, pt.view, pt.clip
		queued := time.Now()
		kind := diagnosticKind(pv.set.c)
		backend := diagnosticBackend(b.id)
		sendLog := peerSendLog{logger: e.log, backend: backend, kind: kind}
		emitQueue := func(result DiagnosticResult) {
			code := Code("")
			if result == "cancelled" {
				code = CodeCancelled
			}
			wait := time.Since(queued)
			e.diagnostic(context.Background(), DiagnosticRecord{Stage: "send_queue", Result: result, Code: code, Backend: backend, ContentKind: kind, Duration: wait})
			sendLog.queue(context.Background(), result, wait)
		}
		job := &peerJob{
			submission: ctxSubmission,
			manual:     pv.manual,
			supersede:  func() { h.Report(k, TargetSuperseded, nil); emitQueue("superseded") },
			cancelled:  func(err error) { h.Report(k, TargetFailed, err); emitQueue("cancelled") },
			run: func(sendCtx context.Context) {
				ctx, stop := submissionContext(sendCtx, ctxSubmission)
				defer stop()
				if ctx.Err() != nil {
					if context.Cause(ctx) == errPeerSendSuperseded {
						h.Report(k, TargetSuperseded, nil)
						emitQueue("superseded")
					} else {
						h.Report(k, TargetFailed, ctx.Err())
						emitQueue("cancelled")
					}
					return
				}
				sendLog.started = time.Now()
				emitQueue("started")
				h.Report(k, TargetSending, nil)
				h.ReportProgress(k, "", TransferProgress{BytesSent: 0, TotalBytes: pv.set.total, PartCount: len(pv.set.parts)})
				sendSpanCtx, endSend := e.startSpan(e.inheritTrace(ctx, pv.traceCtx), TraceSpanSpec{
					Name:        "unic.sync.send",
					Kind:        TraceSpanClient,
					Backend:     backend,
					ContentKind: kind,
				})
				sendOutcome, sendCode := DiagnosticResult("failed"), CodeInternal
				defer func() {
					endSend(TraceSpanFinish{Result: sendOutcome, Code: sendCode, Backend: backend, ContentKind: kind})
				}()
				startSession, relayReason, err := b.preflightSendSession(ctx, s)
				if err != nil {
					sendOutcome, sendCode = reportPeerSendStartFailure(ctx, h, k, err)
					return
				}
				if relayReason != "" {
					b.wakePeer(s.peerID)
					if plan, ok := b.relayPlanForPeer(pv, s.peerID); ok {
						sendLog.route(ctx, RouteRelay, relayReason)
						h.ReportRoute(k, RouteRelay)
						sendOutcome, sendCode = b.runRelaySend(ctx, plan, h, queued, &sendLog)
						return
					}
					next, ok := b.awaitSurvivor(ctx, s)
					if !ok {
						sendOutcome, sendCode = reportPeerSendStartFailure(ctx, h, k, newErr(CodeUnavailable, "peer session did not reconnect"))
						return
					}
					startSession = next
				}
				s := startSession
				if b.id == BackendTailcat && pv.set.hasLargeFile() && !b.peerSupportsLargeFiles(s.peerID) {
					sendOutcome, sendCode = reportPeerSendStartFailure(ctx, h, k, newErr(CodeLimitExceeded, "the receiving device needs an update for files over 2 GiB"))
					return
				}
				if containsOriginalImage(pv.set) {
					caps, supported := b.pb.(interface{ SupportsOriginalImages(string) bool })
					if !supported || !caps.SupportsOriginalImages(s.peerID) {
						sendOutcome, sendCode = reportPeerSendStartFailure(ctx, h, k, unsupportedOriginalImage())
						return
					}
				}
				if containsV2OriginalImage(pv.set) {
					caps, supported := b.pb.(interface{ SupportsOriginalImagesV2(string) bool })
					if !supported || !caps.SupportsOriginalImagesV2(s.peerID) {
						sendOutcome, sendCode = reportPeerSendStartFailure(ctx, h, k, unsupportedOriginalImage())
						return
					}
				}
				targetClip := clip
				targetClip.TraceParent = e.traceParent(sendSpanCtx)
				hedgeStarted := time.Now()
				if outcome, code, ok := b.runHedge(ctx, disp, h, s, pv, targetClip, k, queued, &sendLog); ok {
					sendOutcome, sendCode = outcome, code
					e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: outcome, Backend: backend, ContentKind: kind, Code: code, Duration: time.Since(hedgeStarted)})
					if outcome == "failed" {
						e.logPipelineFailure(ctx, "send", outcome, backend, kind, code)
					}
					return
				}
				continuationStarted := time.Now()
				if res, handled, err := b.sendP2PFirst(ctx, s, pv, targetClip.TraceParent, k, h, queued, &sendLog); handled {
					if res.route != "" {
						h.ReportRoute(k, res.route)
					}
					switch {
					case err == nil:
						sendOutcome, sendCode = "succeeded", ""
						if res.state == TargetDiscarded {
							sendOutcome = "discarded"
						}
						h.ReportReceipt(k, res.state, res.receiptStage, nil)
					case context.Cause(ctx) == errPeerSendSuperseded:
						sendOutcome, sendCode = "superseded", ""
						h.Report(k, TargetSuperseded, nil)
					case ctx.Err() != nil:
						sendOutcome, sendCode = "cancelled", CodeCancelled
						h.ReportReceipt(k, TargetFailed, res.receiptStage, err)
					default:
						e.mu.Lock()
						sendOutcome, sendCode = diagnosticOutcome(e.sendFailure(err))
						e.mu.Unlock()
						h.ReportReceipt(k, TargetFailed, res.receiptStage, err)
					}
					e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: sendOutcome, Backend: backend, ContentKind: kind, Code: sendCode, Duration: time.Since(continuationStarted)})
					if sendOutcome == "failed" {
						e.logPipelineFailure(ctx, "send", sendOutcome, backend, kind, sendCode)
					}
					return
				}
				// A duplicate connection to the same peer is resolved shortly
				// after both ends connect: the loser ends before its first byte.
				// A send that was refused before authorization moves to the
				// surviving session instead of failing.
				cur := s
				sendLog.route(ctx, RouteP2P, "stream")
				for attempt := 0; ; attempt++ {
					src := &peerSendSource{b: b, v: pv, conn: cur.conn, token: cur.token, h: h, key: k, totalBytes: pv.set.total, partCount: len(pv.set.parts)}
					started := time.Now()
					res, err := b.sendOver(ctx, disp, src, cur, pv, targetClip)
					if containsOriginalImage(pv.set) && isRPCCode(err, string(CodeUnsupported)) {
						err = unsupportedOriginalImage()
					}
					var outcome DiagnosticResult
					var code Code
					switch {
					case err == nil:
						outcome, code = "succeeded", ""
					case context.Cause(ctx) == errPeerSendSuperseded:
						outcome, code = "superseded", ""
					case ctx.Err() != nil:
						outcome, code = "cancelled", CodeCancelled
					default:
						e.mu.Lock()
						fe := e.sendFailure(err)
						e.mu.Unlock()
						outcome, code = diagnosticOutcome(fe)
					}
					sendOutcome, sendCode = outcome, code
					e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: outcome, Backend: backend, ContentKind: kind, Code: code, Duration: time.Since(started)})
					unsent := !src.authorized()
					next, ok := b.survivor(cur)
					// A session that lost the duplicate-connection election can end
					// under an in-flight body. The receiver deduplicates by wire ID,
					// so an authorized send resumes over the surviving session
					// instead of surfacing a spurious failure.
					resumable := !unsent && ok && err != nil && ctx.Err() == nil && attempt < 2 && recoverablePeerSendError(err)
					if outcome == "failed" && !resumable {
						e.logPipelineFailure(ctx, "send", outcome, backend, kind, code)
					}
					src.close()
					if err == nil {
						switch res.ReceiptStage {
						case rpc.ReceiptRemoteReceived:
							sendLog.firstProgress(ctx, RouteP2P, "remote_receipt")
							h.ReportReceipt(k, TargetSent, ReceiptStageRemoteReceived, nil)
						case rpc.ReceiptRemoteDiscarded:
							var cause error
							if res.Reason == rpc.CodeLimitExceeded {
								cause = newErr(CodeLimitExceeded, "receiver size limit exceeded")
							}
							h.ReportReceipt(k, TargetDiscarded, ReceiptStageRemoteDiscarded, cause)
						default:
							h.ReportReceipt(k, TargetSent, ReceiptStageLocalWritten, nil)
						}
						return
					}
					if outcome == "superseded" {
						h.Report(k, TargetSuperseded, nil)
						return
					}
					if unsent && !ok && ctx.Err() == nil && recoverablePeerSendError(err) {
						if pv.manual {
							// Cancelling the older automatic body can close the P2P
							// session this explicit send originally selected. Pick the
							// current route for the same target before starting its body.
							if plan, ok := b.relayPlanForPeer(pv, cur.peerID); ok {
								sendLog.route(ctx, RouteRelay, "session_lost")
								h.ReportRoute(k, RouteRelay)
								b.wakePeer(cur.peerID)
								sendOutcome, sendCode = b.runRelaySend(ctx, plan, h, queued, &sendLog)
								return
							}
						}
						if attempt == 0 {
							next, ok = b.awaitSurvivor(ctx, cur)
						}
					}
					if (!unsent && !resumable) || !ok || attempt >= 2 {
						h.ReportReceipt(k, TargetFailed, "", err)
						return
					}
					cur = next
				}
			},
		}
		if !b.enqueue(rc, s.peerID, job) {
			h.Report(k, TargetFailed, errClosed)
			emitQueue("cancelled")
		}
	}
	for _, rp := range relayPlans {
		plan := rp
		k := plan.key
		queued := time.Now()
		kind := diagnosticKind(plan.view.set.c)
		backend := diagnosticBackend(b.id)
		sendLog := peerSendLog{logger: e.log, backend: backend, kind: kind}
		emitQueue := func(result DiagnosticResult) {
			code := Code("")
			if result == "cancelled" {
				code = CodeCancelled
			}
			wait := time.Since(queued)
			e.diagnostic(context.Background(), DiagnosticRecord{Stage: "send_queue", Result: result, Code: code, Backend: backend, ContentKind: kind, Duration: wait})
			sendLog.queue(context.Background(), result, wait)
		}
		// Immediately kick P2P reconnect in background without blocking relay upload.
		b.wakePeer(plan.peerID)
		job := &peerJob{
			submission: ctxSubmission,
			manual:     plan.view.manual,
			supersede:  func() { h.Report(k, TargetSuperseded, nil); emitQueue("superseded") },
			cancelled:  func(err error) { h.Report(k, TargetFailed, err); emitQueue("cancelled") },
			run: func(sendCtx context.Context) {
				ctx, stop := submissionContext(sendCtx, ctxSubmission)
				defer stop()
				if ctx.Err() != nil {
					if context.Cause(ctx) == errPeerSendSuperseded {
						h.Report(k, TargetSuperseded, nil)
						emitQueue("superseded")
					} else {
						h.Report(k, TargetFailed, ctx.Err())
						emitQueue("cancelled")
					}
					return
				}
				sendLog.started = time.Now()
				emitQueue("started")
				h.Report(k, TargetSending, nil)
				h.ReportProgress(k, "", TransferProgress{BytesSent: 0, TotalBytes: plan.view.set.total, PartCount: len(plan.view.set.parts)})
				sendLog.route(ctx, RouteRelay, "no_session")
				b.runRelaySend(ctx, plan, h, queued, &sendLog)
			},
		}
		if !b.enqueue(rc, plan.peerID, job) {
			h.Report(k, TargetFailed, errClosed)
			emitQueue("cancelled")
		}
	}
	return true, nil
}

func (b *peerProcBackend) peerSupportsLargeFiles(peerID string) bool {
	caps, ok := b.pb.(interface{ SupportsLargeFiles(string) bool })
	return ok && caps.SupportsLargeFiles(peerID)
}

func (b *peerProcBackend) relayPlanForPeer(v backendView, peerID string) (relayPlan, bool) {
	v.devices = []DeviceID{DeviceID(peerID)}
	v.filtered = nil
	plans, _ := b.planRelayFallbacks(v, nil)
	if len(plans) != 1 {
		return relayPlan{}, false
	}
	return plans[0], true
}

func (b *peerProcBackend) preflightSendSession(ctx context.Context, s session) (session, string, *Error) {
	if b.checkSendSession == nil {
		return s, "", nil
	}
	err := b.checkSendSession(ctx, s.peerID, s.conn)
	switch {
	case ctx.Err() != nil:
		return s, "", ctxErr(ctx.Err())
	case err == nil:
		return s, "", nil
	case !b.peerDeliveryAuthorized(s):
		return s, "", newErr(CodePermissionDenied, "peer binding no longer allows this transfer")
	case errors.Is(err, context.DeadlineExceeded):
		return s, "idle_probe_timeout", nil
	}
	if next, ok := b.survivor(s); ok {
		return next, "", nil
	}
	return s, "session_lost", nil
}

func reportPeerSendStartFailure(ctx context.Context, h backendHost, k targetKey, err *Error) (DiagnosticResult, Code) {
	if errors.Is(context.Cause(ctx), errPeerSendSuperseded) {
		h.Report(k, TargetSuperseded, nil)
		return "superseded", ""
	}
	if ctx.Err() != nil {
		h.Report(k, TargetFailed, ctx.Err())
		return "cancelled", CodeCancelled
	}
	h.Report(k, TargetFailed, err)
	return "failed", err.Code
}

func (b *peerProcBackend) runRelaySend(ctx context.Context, plan relayPlan, h backendHost, queued time.Time, sendLog *peerSendLog) (DiagnosticResult, Code) {
	e := b.e
	started := time.Now()
	res, err := b.sendViaRelay(ctx, plan, h, queued)
	var outcome DiagnosticResult
	var code Code
	switch {
	case err == nil:
		outcome = "succeeded"
	case context.Cause(ctx) == errPeerSendSuperseded:
		outcome = "superseded"
	case ctx.Err() != nil:
		outcome, code = "cancelled", CodeCancelled
	default:
		e.mu.Lock()
		fe := e.sendFailure(err)
		e.mu.Unlock()
		outcome, code = diagnosticOutcome(fe)
	}
	kind, backend := diagnosticKind(plan.view.set.c), diagnosticBackend(b.id)
	e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: outcome, Backend: backend, ContentKind: kind, Code: code, Duration: time.Since(started)})
	if outcome == "failed" {
		e.logPipelineFailure(ctx, "send", outcome, backend, kind, code)
	}
	switch {
	case err == nil:
		if res.route != "" {
			h.ReportRoute(plan.key, res.route)
		}
		state := res.state
		if state == "" {
			state = TargetSent
		}
		stage := res.receiptStage
		if stage == "" {
			stage = ReceiptStageRelayStored
		}
		if stage == ReceiptStageRemoteReceived {
			sendLog.firstProgress(ctx, res.route, "remote_receipt")
		}
		h.ReportReceipt(plan.key, state, stage, nil)
	case outcome == "superseded":
		h.Report(plan.key, TargetSuperseded, nil)
	default:
		h.Report(plan.key, TargetFailed, err)
	}
	return outcome, code
}

// sendOver dispatches the clip over one session.
func (b *peerProcBackend) sendOver(ctx context.Context, disp plugin.PeerDispatcher, src *peerSendSource, s session, v backendView, clip rpc.Clip) (rpc.SendResult, error) {
	mode := "automatic"
	if v.manual {
		mode = "explicit"
	}
	msg := rpc.Send{DispatchID: randHex(16), OperationID: v.id, PeerID: s.peerID, ConnectionID: s.conn, SessionToken: s.token,
		ContentHandle: randHex(32), Clip: clip, BackendID: string(b.id), Mode: mode}
	if err := msg.Validate(); err != nil {
		return rpc.SendResult{}, err
	}
	return disp.Send(ctx, msg, src)
}

// survivor finds a replacement on the same authorized binding. Device
// metadata can change the session trust revision without changing the binding.
func (b *peerProcBackend) survivor(old session) (session, bool) {
	for _, t := range b.liveTargets() {
		if t.peerID == old.peerID && t.conn != old.conn &&
			t.bindingID == old.bindingID && t.bindingAuthRev == old.bindingAuthRev {
			return t, true
		}
	}
	return session{}, false
}

func (b *peerProcBackend) awaitSurvivor(ctx context.Context, old session) (session, bool) {
	if _, canReconnect := b.pb.(plugin.PeerRelayBridge); !canReconnect {
		return session{}, false
	}
	wake, unwatch := b.e.relay.watchPeerUp(old.peerID)
	defer unwatch()
	b.wakePeer(old.peerID)
	const reconnectGrace = 5 * time.Second
	timer := time.NewTimer(reconnectGrace)
	defer timer.Stop()
	for {
		binding, err := b.e.st.InstanceBinding(old.peerID, string(b.id))
		if err != nil || binding.ID != old.bindingID || binding.AuthRevision != old.bindingAuthRev ||
			binding.State != store.BindingAuthorized || !binding.SyncEnabled {
			return session{}, false
		}
		if next, ok := b.survivor(old); ok {
			return next, true
		}
		select {
		case <-ctx.Done():
			return session{}, false
		case <-timer.C:
			return b.survivor(old)
		case <-wake:
		}
	}
}

// authorized reports whether the backend was ever granted the right to send.
func (s *peerSendSource) authorized() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.grant != ""
}

// peerSendSource answers the backend's authorize/open/progress requests for one send.
type peerSendSource struct {
	b          *peerProcBackend
	v          backendView
	conn       string
	token      string
	h          backendHost
	key        targetKey
	totalBytes int64
	partCount  int

	mu        sync.Mutex
	grant     string
	handles   []io.ReadCloser // opened at authorization, one per part
	lastBytes uint64
	awaiting  bool
}

func (s *peerSendSource) close() {
	s.mu.Lock()
	hs := s.handles
	s.handles = nil
	s.mu.Unlock()
	for _, h := range hs {
		if h != nil {
			_ = h.Close()
		}
	}
}

// Authorize is the last check before the first wire byte: the connection must
// still be the one the send was addressed to and the peer still approved, and
// the global switches, policy and limits must still allow every part.
func (s *peerSendSource) Authorize(ctx context.Context, a rpc.Authorize) (rpc.SendGrant, error) {
	b, e := s.b, s.b.e
	if subtle.ConstantTimeCompare([]byte(a.ConnectionID), []byte(s.conn)) != 1 || subtle.ConstantTimeCompare([]byte(a.SessionToken), []byte(s.token)) != 1 {
		return rpc.SendGrant{}, rpc.NewError(rpc.CodePermission)
	}
	b.am.Lock()
	cur := b.sess[s.conn]
	live := cur != nil && cur.connected && cur.ended.IsZero()
	var peer string
	var rev uint64
	if live {
		peer, rev = cur.peerID, cur.trustRev
	}
	stateRev := b.stateRev
	b.am.Unlock()
	if tr, ok := b.trustRevision(peer); !live || !ok || tr != rev {
		return rpc.SendGrant{}, rpc.NewError(rpc.CodePermission)
	}
	if !b.syncEnabled(peer) {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	e.mu.Lock()
	rerr := e.needRunningLocked()
	syncSettings, lim := e.settings.Value.Sync, e.settings.Value.Limits
	e.mu.Unlock()
	if rerr != nil {
		return rpc.SendGrant{}, rpcFromErr(rerr)
	}
	if !syncSettings.Enabled {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	sy := e.policyOf(b.id)
	if !s.v.manual {
		sy = applyBindingSendPolicy(sy, b.bindingPolicy(peer))
	}
	for _, p := range s.v.set.parts {
		if !syncAllowsPart(p, sy) {
			return rpc.SendGrant{}, rpc.NewError("sync_disabled")
		}
	}
	if lerr := checkLimits(s.v.set, lim); lerr != nil {
		return rpc.SendGrant{}, rpcFromErr(lerr)
	}
	if crossNetworkFilesTooLarge(s.v.set.parts, syncSettings.CrossNetworkFileMaxBytes) {
		return rpc.SendGrant{}, rpcFromErr(crossNetworkFileLimitError())
	}
	// Every referenced file is opened now, so a change cannot be found out
	// after the header went out.
	hs := make([]io.ReadCloser, len(s.v.set.parts))
	for i, p := range s.v.set.parts {
		if p.data != nil {
			hs[i] = io.NopCloser(bytes.NewReader(p.data))
			continue
		}
		octx, cancel := context.WithTimeout(ctx, 30*time.Second)
		rc, oerr := e.openPart(octx, p)
		cancel()
		if oerr != nil {
			for _, h := range hs {
				if h != nil {
					_ = h.Close()
				}
			}
			return rpc.SendGrant{}, rpcFromErr(oerr)
		}
		hs[i] = rc
	}
	s.mu.Lock()
	if s.grant != "" {
		s.mu.Unlock()
		for _, h := range hs {
			_ = h.Close()
		}
		return rpc.SendGrant{}, rpc.NewError(rpc.CodeConflict)
	}
	s.grant, s.handles = randHex(32), hs
	g := s.grant
	s.mu.Unlock()
	return rpc.SendGrant{GrantID: g, StateRevision: rpc.U64(stateRev)}, nil
}

// OpenPart hands out one part's reader, once.
func (s *peerSendSource) OpenPart(_ context.Context, grantID string, index int) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.grant == "" || subtle.ConstantTimeCompare([]byte(grantID), []byte(s.grant)) != 1 || index < 0 || index >= len(s.handles) || s.handles[index] == nil {
		return nil, rpc.NewError(rpc.CodePermission)
	}
	h := s.handles[index]
	s.handles[index] = nil
	return h, nil
}

// ReportProgress validates and forwards monotonic send progress to the Engine operation.
func (s *peerSendSource) ReportProgress(_ context.Context, p rpc.SendProgress) error {
	if err := p.Validate(); err != nil {
		return err
	}
	s.mu.Lock()
	switch {
	case s.grant == "" || subtle.ConstantTimeCompare([]byte(p.GrantID), []byte(s.grant)) != 1:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodePermission)
	case uint64(p.TotalBytes) != uint64(s.totalBytes):
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeInvalidArgument)
	case p.PartIndex != nil && *p.PartIndex >= s.partCount:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeInvalidArgument)
	case uint64(p.BytesSent) < s.lastBytes:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeConflict)
	case s.awaiting && p.Stage == rpc.SendStageSending:
		s.mu.Unlock()
		return rpc.NewError(rpc.CodeConflict)
	}
	s.lastBytes = uint64(p.BytesSent)
	if p.Stage == rpc.SendStageAwaitingReceipt {
		s.awaiting = true
	}
	s.mu.Unlock()
	if s.h == nil {
		return nil
	}
	var stage ReceiptStage
	if p.Stage == rpc.SendStageAwaitingReceipt {
		stage = ReceiptStageLocalWritten
	}
	partIdx := 0
	if p.PartIndex != nil {
		partIdx = *p.PartIndex
	}
	s.h.ReportProgress(s.key, stage, TransferProgress{
		BytesSent:  int64(p.BytesSent),
		TotalBytes: s.totalBytes,
		PartIndex:  partIdx,
		PartCount:  s.partCount,
	})
	return nil
}
