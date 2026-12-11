package engine

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	hedgeSilence        = 450 * time.Millisecond
	hedgeP2PReserve     = time.Second
	hedgeDeadline       = 12 * time.Second
	maxOnlineRelaySends = 4
	maxHedgeQueries     = 6
)

type hedgeBridge interface {
	SetHedgeHandler(func(string, string, wire.HedgeControl))
	HedgeAvailable(peer, conn string) bool
	SendHedgeControl(peer, conn string, msg wire.HedgeControl) bool
}

type hedgeFrame struct {
	conn string
	msg  wire.HedgeControl
}

type hedgeSend struct {
	view         string
	inbox        chan hedgeFrame
	progressConn string
	progressSize int64
	consumed     int64     // guarded by hedgeMu
	progressAt   time.Time // guarded by hedgeMu
}

func (b *peerProcBackend) hedgeAuthorized(s session) bool {
	bridge, ok := b.pb.(hedgeBridge)
	if !ok || !bridge.HedgeAvailable(s.peerID, s.conn) || !b.syncEnabled(s.peerID) {
		return false
	}
	b.authority.mu.Lock()
	current := b.authority.sessions[s.conn]
	active := current != nil && current.connected && current.ended.IsZero() && current.peerID == s.peerID && current.trustRev == s.trustRev
	b.authority.mu.Unlock()
	rev, trusted := b.trustRevision(s.peerID)
	b.e.mu.Lock()
	enabled := b.e.lifecycle.life == LifecycleRunning && b.e.lifecycle.runtime == RuntimeActive && b.e.settings.value.Sync.Enabled
	b.e.mu.Unlock()
	return enabled && active && trusted && rev == s.trustRev
}

func (b *peerProcBackend) handleHedgeControl(peer, conn string, msg wire.HedgeControl) {
	b.authority.mu.Lock()
	cur := b.authority.sessions[conn]
	var s session
	if cur != nil {
		s = *cur
	}
	b.authority.mu.Unlock()
	if s.peerID != peer || !b.hedgeAuthorized(s) {
		return
	}
	id := hedgeIdentity{peer, msg.ID}
	if msg.State == "query" {
		bridge := b.pb.(hedgeBridge)
		msg.State = b.e.hedgeResult(id, msg.View)
		if b.hedgeAuthorized(s) {
			bridge.SendHedgeControl(peer, conn, msg)
		}
		return
	}
	b.hedgeMu.Lock()
	defer b.hedgeMu.Unlock()
	d := b.hedgeSends[id]
	if d == nil {
		return
	}
	if msg.State == "progress" {
		if conn != d.progressConn || msg.Consumed <= d.consumed || msg.Consumed > d.progressSize {
			return
		}
		d.consumed = msg.Consumed
		d.progressAt = time.Now()
	} else if d.view != msg.View {
		return
	}
	select {
	case d.inbox <- hedgeFrame{conn, msg}:
	default:
	}
}

func (e *Engine) startOnlineRelaySend(c *contentObj) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.onlineRelaySends >= maxOnlineRelaySends {
		return false
	}
	e.onlineRelaySends++
	e.cs.retain(c)
	return true
}

func (e *Engine) finishOnlineRelaySend(c *contentObj) {
	e.cs.unref(c)
	e.mu.Lock()
	e.onlineRelaySends--
	e.mu.Unlock()
}

type hedgeP2PResult struct {
	stage string
	err   error
}

func (b *peerProcBackend) runHedge(parent context.Context, disp plugin.PeerDispatcher, h backendHost, initial session,
	v backendView, clip rpc.Clip, k targetKey, queued time.Time, sendLog *peerSendLog) (DiagnosticResult, Code, bool) {
	e := b.e
	bridge, ok := b.pb.(hedgeBridge)
	m := b.wireClipOf(v)
	if !ok || !m.HedgeEligible() || !b.hedgeAuthorized(initial) {
		return "", "", false
	}
	plan, eligible := b.relayPlanForPeer(v, initial.peerID)
	if !eligible || plan.view.set.hash != v.set.hash || !e.startOnlineRelaySend(v.set.c) {
		return "", "", false
	}
	defer e.finishOnlineRelaySend(v.set.c)
	plan.clip.Hedged = true
	view := plan.clip.HedgeView()
	id := hedgeIdentity{initial.peerID, clip.WireID}
	send := &hedgeSend{view: view, inbox: make(chan hedgeFrame, 16)}
	if m.Parts[0].Name == "image/png" {
		send.progressConn = initial.conn
		send.progressSize = v.set.total
	}
	b.hedgeMu.Lock()
	if b.hedgeSends == nil {
		b.hedgeSends = make(map[hedgeIdentity]*hedgeSend)
	}
	b.hedgeSends[id] = send
	b.hedgeMu.Unlock()
	defer func() {
		b.hedgeMu.Lock()
		delete(b.hedgeSends, id)
		b.hedgeMu.Unlock()
	}()

	ctx, stop := context.WithTimeout(parent, hedgeDeadline)
	defer stop()
	deadline, _ := ctx.Deadline()
	relayDeadline := deadline.Add(-hedgeP2PReserve)
	terminal := make(chan struct{})
	pDone := make(chan hedgeP2PResult, 1)
	rDone := make(chan bool, 1)
	var workers sync.WaitGroup
	var keepStored, preservePossibleCommit bool
	defer func() { stop(); close(terminal); workers.Wait() }()
	sendLog.route(ctx, RouteP2P, "small_payload")
	workers.Go(func() {
		src := &peerSendSource{b: b, v: v, conn: initial.conn, token: initial.token, h: h, key: k, totalBytes: v.set.total, partCount: len(v.set.parts)}
		defer src.close()
		res, err := b.sendOver(peerbackend.WithHedge(ctx, view), disp, src, initial, v, clip)
		pDone <- hedgeP2PResult{res.ReceiptStage, err}
	})
	started, stored := false, false
	startRelay := func(reason string) {
		if started || ctx.Err() != nil || !time.Now().Before(relayDeadline) {
			return
		}
		started = true
		sendLog.route(ctx, RouteRelay, reason)
		workers.Go(func() {
			var cleanup func()
			plan.reservationCleanup = func(fn func()) { cleanup = fn }
			relayCtx, cancelRelay := context.WithDeadline(ctx, relayDeadline)
			res, err := b.sendViaRelay(relayCtx, plan, h, queued)
			cancelRelay()

			confirmedStored := err == nil && res.receiptStage == ReceiptStageRelayStored
			rDone <- confirmedStored
			<-terminal
			if cleanup != nil && (!keepStored || err != nil) &&
				(!preservePossibleCommit || (!confirmedStored && !res.possibleCommit)) {
				cleanup()
			}
		})
	}
	report := func(state TargetState, receipt ReceiptStage, route TransportRoute, err error) (DiagnosticResult, Code, bool) {
		if state == TargetFailed && context.Cause(parent) == errPeerSendSuperseded {
			preservePossibleCommit = true
			h.Report(k, TargetSuperseded, nil)
			return "superseded", "", true
		}
		if route != "" {
			h.ReportRoute(k, route)
		}
		if receipt == ReceiptStageRemoteReceived {
			sendLog.firstProgress(ctx, route, "remote_receipt")
		}
		h.ReportReceipt(k, state, receipt, err)
		if state == TargetSent {
			return "succeeded", "", true
		}
		if state == TargetDiscarded {
			return "discarded", "", true
		}
		e.mu.Lock()
		fe := e.sendFailure(err)
		e.mu.Unlock()
		result, code := diagnosticOutcome(fe)
		return result, code, true
	}
	lead := time.NewTimer(hedgeSilence)
	defer lead.Stop()
	poll := time.NewTicker(100 * time.Millisecond)
	defer poll.Stop()
	active := initial
	var nonce string
	var nextQuery time.Time
	backoff := 200 * time.Millisecond
	queryCount := 0
	pFinished, rFinished := false, false
	for {
		var frame hedgeFrame
		select {
		case <-ctx.Done():
			if errors.Is(context.Cause(parent), errPeerSendSuperseded) {
				// Both workers observe ctx and publish their results before cleanup.
				if !pFinished {
					result := <-pDone
					if result.err == nil && b.hedgeAuthorized(initial) {
						switch result.stage {
						case rpc.ReceiptRemoteReceived:
							return report(TargetSent, ReceiptStageRemoteReceived, RouteP2P, nil)
						case rpc.ReceiptRemoteDiscarded:
							return report(TargetDiscarded, ReceiptStageRemoteDiscarded, RouteP2P, nil)
						}
					}
				}
				if started && !rFinished {
					stored = <-rDone
				}
				if stored && b.peerDeliveryAuthorized(initial) {
					keepStored = true
					return report(TargetSent, ReceiptStageRelayStored, RouteRelay, nil)
				}
				return report(TargetFailed, "", "", ctx.Err())
			}
			if !started {
				return report(TargetFailed, "", "", ctx.Err())
			}
			select {
			case stored = <-rDone:
			default:
			}
			if stored && parent.Err() == nil && b.peerDeliveryAuthorized(initial) {
				keepStored = true
				return report(TargetSent, ReceiptStageRelayStored, RouteRelay, nil)
			}
			return report(TargetFailed, "", "", ctx.Err())
		case <-lead.C:
			if !started {
				b.hedgeMu.Lock()
				lastProgress := send.progressAt
				b.hedgeMu.Unlock()
				if remaining := time.Until(lastProgress.Add(hedgeSilence)); remaining > 0 {
					lead.Reset(remaining)
				} else {
					startRelay("progress_stall")
				}
			}
			continue
		case result := <-pDone:
			pFinished = true
			superseded := errors.Is(context.Cause(parent), errPeerSendSuperseded)
			if result.err == nil && (ctx.Err() == nil || superseded) && b.hedgeAuthorized(initial) {
				switch result.stage {
				case rpc.ReceiptRemoteReceived:
					return report(TargetSent, ReceiptStageRemoteReceived, RouteP2P, nil)
				case rpc.ReceiptRemoteDiscarded:
					return report(TargetDiscarded, ReceiptStageRemoteDiscarded, RouteP2P, nil)
				}
			}
			if superseded {
				continue
			}
			if result.err != nil && !recoverablePeerSendError(result.err) {
				return report(TargetFailed, "", "", result.err)
			}
			startRelay("p2p_failed")
			continue
		case stored = <-rDone:
			rFinished = true
			continue
		case now := <-poll.C:
			if !b.peerDeliveryAuthorized(initial) {
				return report(TargetFailed, "", "", newErr(CodePermissionDenied, "peer binding no longer allows this transfer"))
			}
			if !b.hedgeAuthorized(active) {
				if replacement, ok := b.survivor(active); ok && b.hedgeAuthorized(replacement) {
					active = replacement
					nonce = ""
					nextQuery = time.Time{}
				}
			}
			// Do not queue queries behind the original body writer. A Relay
			// commit can report on that connection's independent reverse path.
			if queryCount >= maxHedgeQueries || (!pFinished && active.conn == initial.conn) ||
				now.Before(nextQuery) || !b.hedgeAuthorized(active) || ctx.Err() != nil {
				continue
			}
			req := wire.HedgeControl{ID: clip.WireID, View: view, State: "query", Nonce: randHex(16)}
			if bridge.SendHedgeControl(active.peerID, active.conn, req) {
				nonce = req.Nonce
				queryCount++
				nextQuery = now.Add(backoff)
				backoff = min(backoff*2, 2*time.Second)
			}
			continue
		case frame = <-send.inbox:
		}
		f := frame.msg
		if frame.conn != active.conn || ctx.Err() != nil || !b.hedgeAuthorized(active) {
			continue
		}
		if f.State == "progress" {
			sendLog.firstProgress(ctx, RouteP2P, "receiver_bytes")
			continue
		}
		if f.Nonce == "" {
			if active.conn != initial.conn {
				continue
			}
		} else if f.Nonce != nonce {
			continue
		} else {
			nonce = ""
		}
		switch f.State {
		case "committed":
			route := TransportRoute("")
			if f.Nonce == "" {
				route = RouteRelay
			}
			return report(TargetSent, ReceiptStageRemoteReceived, route, nil)
		case "discarded":
			return report(TargetDiscarded, ReceiptStageRemoteDiscarded, "", nil)
		}
	}
}

func (b *peerProcBackend) peerDeliveryAuthorized(s session) bool {
	rev, ok := b.trustRevision(s.peerID)
	b.e.mu.Lock()
	enabled := b.e.lifecycle.life == LifecycleRunning && b.e.lifecycle.runtime == RuntimeActive && b.e.settings.value.Sync.Enabled
	b.e.mu.Unlock()
	return enabled && ok && rev == s.trustRev && b.syncEnabled(s.peerID)
}

func recoverablePeerSendError(err error) bool {
	return isRPCCode(err, rpc.CodeUnavailable) || isRPCCode(err, rpc.CodeTimeout) ||
		isRPCCode(err, rpc.CodeNotFound) || isRPCCode(err, rpc.CodeConflict) || errors.Is(err, peerbackend.ErrSessionClosed)
}
