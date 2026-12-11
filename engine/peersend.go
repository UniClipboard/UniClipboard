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
	catchup    bool
	sequence   uint64
	unwatch    func()
	run        func(context.Context)
	supersede  func()
	cancelled  func(error)
	shared     *relaySharedBatch
}

type peerQueue struct {
	active  *peerJob
	cancel  context.CancelCauseFunc
	pending *peerJob
}

// peerSendQueues owns the active and pending sends for one backend.
type peerSendQueues struct {
	mu     sync.Mutex
	byPeer map[string]*peerQueue
}

func (b *peerProcBackend) enqueue(ctx context.Context, peer string, j *peerJob) bool {
	return b.sends.enqueue(ctx, peer, j, b.e.startPeerWork, &b.e.lifecycle.opWG)
}

// enqueue runs j immediately or parks it behind the active send. An explicit
// send takes priority over a parked automatic send and cancels an active one.
func (s *peerSendQueues) enqueue(
	ctx context.Context, peer string, j *peerJob, startWork func() bool, work *sync.WaitGroup,
) bool {
	s.mu.Lock()
	if err := j.submissionError(); err != nil {
		s.mu.Unlock()
		j.cancelled(err)
		return true
	}
	j.ctx = ctx
	q := s.byPeer[peer]
	if q != nil {
		old := q.pending
		if (j.catchup && q.active.sequence == j.sequence) || keepPendingPeerJob(old, j) {
			s.mu.Unlock()
			j.supersede()
			return true
		}
		q.pending = j
		s.watchPendingLocked(q, j, work)
		cancelActive := j.manual && !q.active.manual
		cancel := q.cancel
		s.mu.Unlock()
		if cancelActive {
			cancel(errPeerSendSuperseded)
		}
		if old != nil {
			old.replaced()
		}
		return true
	}
	// Worker admission takes Engine.mu. The authority lock must remain
	// independent because device-info updates acquire it after Engine.mu.
	if !startWork() {
		s.mu.Unlock()
		return false
	}
	s.startLocked(peer, j, work)
	s.mu.Unlock()
	return true
}

func (s *peerSendQueues) startLocked(peer string, j *peerJob, work *sync.WaitGroup) {
	if s.byPeer == nil {
		s.byPeer = make(map[string]*peerQueue)
	}
	ctx, cancel := context.WithCancelCause(j.ctx)
	q := &peerQueue{active: j, cancel: cancel}
	s.byPeer[peer] = q
	go s.run(ctx, cancel, peer, q, j, work)
}

func keepPendingPeerJob(pending, incoming *peerJob) bool {
	return pending != nil && pending.submissionError() == nil &&
		(incoming.catchup || !incoming.manual && pending.manual)
}

func (s *peerSendQueues) run(
	ctx context.Context, cancel context.CancelCauseFunc, peer string, q *peerQueue, j *peerJob, work *sync.WaitGroup,
) {
	defer work.Done()
	for j != nil {
		j.run(ctx)
		cancel(nil)
		s.mu.Lock()
		j, q.pending = q.pending, nil
		if j == nil {
			delete(s.byPeer, peer)
		} else {
			j.stopWatching()
			ctx, cancel = context.WithCancelCause(j.ctx)
			q.active, q.cancel = j, cancel
		}
		s.mu.Unlock()
	}
}

func (s *peerSendQueues) watchPendingLocked(q *peerQueue, j *peerJob, work *sync.WaitGroup) {
	if j.submission == nil {
		return
	}
	// The active peer worker already holds a count. Keep cancellation
	// reporting alive independently if that worker exits first.
	work.Add(1)
	unlink := context.AfterFunc(j.submission, func() {
		defer work.Done()
		s.mu.Lock()
		waiting := q.pending == j
		if waiting {
			q.pending = nil
		}
		s.mu.Unlock()
		if waiting {
			j.cancelled(j.submission.Err())
		}
	})
	j.unwatch = func() {
		if unlink() {
			work.Done()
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
	return e.startPeerWorkers(1)
}

func (e *Engine) startPeerWorkers(count int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.lifecycle.life != LifecycleRunning {
		return false
	}
	e.lifecycle.opWG.Add(count)
	return true
}

// liveTargets are the sessions that may be sent to right now, one per peer.
func (b *peerProcBackend) liveTargets() []session {
	b.authority.mu.Lock()
	var cand []session
	for _, s := range b.authority.sessions {
		if s.connected && s.ended.IsZero() {
			cand = append(cand, *s)
		}
	}
	b.authority.mu.Unlock()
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
		c.ReconnectCandidate = v.reconnectCatchup.id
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

type plannedPeerSend struct {
	s     session
	key   targetKey
	view  backendView
	clip  rpc.Clip
	relay relayPlan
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
	paused := !e.settings.value.Sync.Enabled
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
	if b.lan.canSendClip() {
		for _, peer := range b.lan.candidatePeers() {
			if liveSet[peer] || len(v.devices) != 0 && !slices.Contains(v.devices, DeviceID(peer)) || !b.lan.clipCandidate(peer) {
				continue
			}
			binding, err := e.st.InstanceBinding(peer, string(b.id))
			if err != nil {
				continue
			}
			targets = append(targets, session{peerID: peer, bindingID: binding.ID, bindingAuthRev: binding.AuthRevision})
			liveSet[peer] = true
		}
	}
	relayPlans, relayErr := b.planRelayFallbacks(v, liveSet)
	if len(targets) == 0 && len(relayPlans) == 0 {
		if relayErr != nil {
			return false, relayErr
		}
		return false, nil
	}
	planned := make([]plannedPeerSend, 0, len(targets))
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
		planned = append(planned, plannedPeerSend{
			s:    s,
			key:  targetKey{backend: b.id, kind: TargetDevice, id: s.peerID},
			view: pv,
			clip: b.clipOf(pv),
		})
	}
	for _, plan := range relayPlans {
		binding, err := e.st.InstanceBinding(plan.peerID, string(b.id))
		if err != nil {
			continue
		}
		planned = append(planned, plannedPeerSend{
			s:   session{peerID: plan.peerID, bindingID: binding.ID, bindingAuthRev: binding.AuthRevision},
			key: plan.key, view: plan.view, clip: b.clipOf(plan.view), relay: plan,
		})
		// Do not wait for Tailcat reconnection before an offline Relay send.
		b.wakePeer(plan.peerID)
	}
	if len(planned) == 0 {
		if relayErr != nil {
			return false, relayErr
		}
		return false, nil
	}
	keys := make([]targetKey, 0, len(planned))
	ctxSubmission := v.workContext
	for _, pt := range planned {
		keys = append(keys, pt.key)
	}
	if rerr := h.Register(keys); rerr != nil {
		return false, rerr
	}
	e.mu.Lock()
	rc := e.lifecycle.sendCtx
	e.mu.Unlock()
	sends := make([]scheduledPeerSend, 0, len(planned))
	for _, pt := range planned {
		k, pv, payload := pt.key, pt.view, pt.clip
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
		var job *peerJob
		job = &peerJob{
			submission: ctxSubmission,
			manual:     pv.manual,
			catchup:    pv.reconnectCatchup.id != "",
			sequence:   pv.sendSeq,
			supersede:  func() { h.Report(k, TargetSuperseded, nil); emitQueue("superseded") },
			cancelled:  func(err error) { h.Report(k, TargetFailed, err); emitQueue("cancelled") },
			run: func(sendCtx context.Context) {
				ctx, stop := submissionContext(sendCtx, ctxSubmission)
				defer stop()
				if ctx.Err() != nil {
					if job.shared != nil {
						job.shared.arrive(ctx, pt)
					}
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
				if job.shared != nil {
					if result := job.shared.arrive(ctx, pt); result.handled {
						h.ReportRoute(k, RouteRelay)
						sendLog.route(ctx, RouteRelay, "no_session")
						if result.err == nil {
							h.ReportProgress(k, "", TransferProgress{BytesSent: pv.set.total, TotalBytes: pv.set.total, PartCount: len(pv.set.parts)})
						}
						sendOutcome, sendCode = b.reportRelaySend(ctx, pt.relay, h, &sendLog, result.send, result.err, sendLog.started)
						return
					}
					if ctx.Err() != nil {
						sendOutcome, sendCode = reportPeerSendStartFailure(ctx, h, k, ctxErr(ctx.Err()))
						return
					}
				}
				payload.TraceParent = e.traceParent(sendSpanCtx)
				s, outcome, code, completed := b.startRoutedSend(ctx, pt, payload, h, queued, &sendLog)
				if completed {
					sendOutcome, sendCode = outcome, code
					return
				}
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
				s = startSession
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
				path := b.reportPeerRoute(h, k, s)
				if b.lan == nil || path == rpc.LinkPathDirect {
					if outcome, code, handled := b.runOnlineFallbacks(ctx, disp, h, s, pv, payload, k, queued, &sendLog); handled {
						sendOutcome, sendCode = outcome, code
						return
					}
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
					res, err := b.sendOver(ctx, disp, src, cur, pv, payload)
					if containsOriginalImage(pv.set) && isRPCCode(err, string(CodeUnsupported)) {
						err = unsupportedOriginalImage()
					}
					var outcome DiagnosticResult
					var code Code
					switch {
					case err == nil:
						outcome, code = "succeeded", ""
					case errors.Is(context.Cause(ctx), errPeerSendSuperseded):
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
					b.reportPeerRoute(h, k, cur)
				}
			},
		}
		sends = append(sends, scheduledPeerSend{target: pt, job: job})
	}
	b.enqueueSharedRelay(rc, h, sends)
	for _, send := range sends {
		if send.job.shared == nil && !b.enqueue(rc, send.target.key.id, send.job) {
			send.job.cancelled(errClosed)
		}
	}
	return true, nil
}

// startRoutedSend tries local control first. It returns a Tailcat session
// only when there is still work for the existing peer send path.
func (b *peerProcBackend) startRoutedSend(ctx context.Context, pt plannedPeerSend, payload rpc.Clip, h backendHost, queued time.Time, log *peerSendLog) (session, DiagnosticResult, Code, bool) {
	s, k := pt.s, pt.key
	if err := b.authorizeCatchupSend(ctx, k.id, pt.view); err != nil {
		outcome, code := reportPeerSendStartFailure(ctx, h, k, err)
		return s, outcome, code, true
	}
	if b.lan == nil && s.conn != "" {
		return s, "", "", false
	}
	binding, err := b.e.st.InstanceBinding(k.id, string(b.id))
	if err != nil || binding.ID != s.bindingID || binding.AuthRevision != s.bindingAuthRev || binding.State != store.BindingAuthorized {
		outcome, code := reportPeerSendStartFailure(ctx, h, k, newErr(CodePermissionDenied, "peer binding no longer allows this transfer"))
		return s, outcome, code, true
	}
	if !binding.SyncEnabled {
		outcome, code := reportPeerSendStartFailure(ctx, h, k, newErr(CodeSyncDisabled, "local sync policy did not allow this transfer"))
		return s, outcome, code, true
	}
	if b.lan.canSendClip() {
		if conn := b.lan.dialLocal(ctx, k.id); conn != nil {
			h.ReportRoute(k, RouteLANDirect)
			log.route(ctx, RouteLANDirect, "local")
			started := time.Now()
			outcome, code := b.lan.sendClip(ctx, conn, pt.view, k, payload, h)
			b.e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: outcome, Backend: log.backend, ContentKind: log.kind, Code: code, Duration: time.Since(started)})
			return s, outcome, code, true
		}
	}
	if ctx.Err() != nil {
		outcome, code := reportPeerSendStartFailure(ctx, h, k, ctxErr(ctx.Err()))
		return s, outcome, code, true
	}
	s = b.currentSendSession(s)
	if s.conn != "" && (b.lan == nil || b.sendSessionPath(s.peerID, s.conn) == rpc.LinkPathDirect) {
		return s, "", "", false
	}
	plan, ok := b.relayPlanForPeer(pt.view, k.id)
	if ok && (s.conn == "" || plan.rejection == nil) {
		h.ReportRoute(k, RouteRelay)
		reason := "no_session"
		if s.conn != "" {
			reason = "no_direct_session"
		}
		log.route(ctx, RouteRelay, reason)
		started := time.Now()
		res, err := b.sendViaRelay(ctx, plan, h, queued)
		if err == nil || s.conn == "" || !res.canUseCompatibility || ctx.Err() != nil {
			outcome, code := b.reportRelaySend(ctx, plan, h, log, res, err, started)
			return s, outcome, code, true
		}
	}
	if s.conn != "" {
		return s, "", "", false
	}
	outcome, code := reportPeerSendStartFailure(ctx, h, k, lanReason("lan_unreachable"))
	return s, outcome, code, true
}

func (b *peerProcBackend) runOnlineFallbacks(ctx context.Context, disp plugin.PeerDispatcher, h backendHost, s session, v backendView, payload rpc.Clip, k targetKey, queued time.Time, log *peerSendLog) (DiagnosticResult, Code, bool) {
	started := time.Now()
	outcome, code, handled := b.runHedge(ctx, disp, h, s, v, payload, k, queued, log)
	if !handled {
		started = time.Now()
		var res relaySendResult
		var err error
		res, handled, err = b.sendP2PFirst(ctx, s, v, payload.TraceParent, k, h, queued, log)
		if !handled {
			return "", "", false
		}
		if res.route != "" {
			h.ReportRoute(k, res.route)
		}
		switch {
		case err == nil:
			outcome, code = "succeeded", ""
			if res.state == TargetDiscarded {
				outcome = "discarded"
			}
			h.ReportReceipt(k, res.state, res.receiptStage, nil)
		case errors.Is(context.Cause(ctx), errPeerSendSuperseded):
			outcome, code = "superseded", ""
			h.Report(k, TargetSuperseded, nil)
		case ctx.Err() != nil:
			outcome, code = "cancelled", CodeCancelled
			h.ReportReceipt(k, TargetFailed, res.receiptStage, err)
		default:
			b.e.mu.Lock()
			outcome, code = diagnosticOutcome(b.e.sendFailure(err))
			b.e.mu.Unlock()
			h.ReportReceipt(k, TargetFailed, res.receiptStage, err)
		}
	}
	b.e.diagnostic(ctx, DiagnosticRecord{Stage: "send", Result: outcome, Backend: log.backend, ContentKind: log.kind, Code: code, Duration: time.Since(started)})
	if outcome == "failed" {
		b.e.logPipelineFailure(ctx, "send", outcome, log.backend, log.kind, code)
	}
	return outcome, code, true
}

func (b *peerProcBackend) reportPeerRoute(h backendHost, k targetKey, s session) string {
	if b.lan != nil {
		path := b.sendSessionPath(s.peerID, s.conn)
		if dispatch, ok := h.(*dispatchHost); ok {
			dispatch.reportPeerRoute(k, path)
			return path
		}
		h.ReportRoute(k, RouteP2P)
		return path
	}
	h.ReportRoute(k, RouteP2P)
	return ""
}

func (b *peerProcBackend) currentSendSession(selected session) session {
	for _, s := range b.liveTargets() {
		if s.peerID == selected.peerID && s.bindingID == selected.bindingID && s.bindingAuthRev == selected.bindingAuthRev {
			return s
		}
	}
	return selected
}

func (b *peerProcBackend) peerSupportsLargeFiles(peerID string) bool {
	caps, ok := b.pb.(interface{ SupportsLargeFiles(string) bool })
	return ok && caps.SupportsLargeFiles(peerID)
}

func (b *peerProcBackend) relayPlanForPeer(v backendView, peerID string) (relayPlan, bool) {
	v.devices = []DeviceID{DeviceID(peerID)}
	v.filtered = nil
	plans, _ := b.planRelayFallbacks(v, nil)
	if len(plans) != 1 || plans[0].view.set.hash != v.set.hash {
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
	started := time.Now()
	res, err := b.sendViaRelay(ctx, plan, h, queued)
	return b.reportRelaySend(ctx, plan, h, sendLog, res, err, started)
}

func (b *peerProcBackend) reportRelaySend(ctx context.Context, plan relayPlan, h backendHost, sendLog *peerSendLog, res relaySendResult, err error, started time.Time) (DiagnosticResult, Code) {
	e := b.e
	var outcome DiagnosticResult
	var code Code
	switch {
	case err == nil:
		outcome = "succeeded"
	case errors.Is(context.Cause(ctx), errPeerSendSuperseded):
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
	msg := peerSendMessage(v, s.peerID, s.conn, s.token, clip, b.id)
	if err := msg.Validate(); err != nil {
		return rpc.SendResult{}, err
	}
	return disp.Send(ctx, msg, src)
}

func peerSendMessage(v backendView, peer, conn, token string, payload rpc.Clip, backend PluginID) rpc.Send {
	mode := "automatic"
	if v.manual {
		mode = "explicit"
	}
	return rpc.Send{DispatchID: randHex(16), OperationID: v.id, PeerID: peer, ConnectionID: conn, SessionToken: token,
		ContentHandle: randHex(32), Clip: payload, BackendID: string(backend), Mode: mode}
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
	local      *lanLocalConnection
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
	peer, rev, stateRev, live := b.authority.sendAuthorization(s.conn)
	if s.local != nil {
		peer, rev, live = s.local.peer, s.local.candidate.revision, s.local.ctx.Err() == nil
		if !b.lan.candidateAuthorized(peer, s.local.candidate) {
			return rpc.SendGrant{}, rpc.NewError(rpc.CodePermission)
		}
	}
	if tr, ok := b.trustRevision(peer); !live || !ok || tr != rev {
		return rpc.SendGrant{}, rpc.NewError(rpc.CodePermission)
	}
	if !b.syncEnabled(peer) {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	e.mu.Lock()
	rerr := e.needRunningLocked()
	syncSettings, lim := e.settings.value.Sync, e.settings.value.Limits
	e.mu.Unlock()
	if rerr != nil {
		return rpc.SendGrant{}, rpcFromErr(rerr)
	}
	if !syncSettings.Enabled || s.local != nil && !syncSettings.LanDirect.Enabled {
		return rpc.SendGrant{}, rpc.NewError("sync_disabled")
	}
	if err := b.authorizeCatchupSend(ctx, peer, s.v); err != nil {
		return rpc.SendGrant{}, rpcFromErr(err)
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
