package usecase

import (
	"errors"

	"github.com/uniclipboard/unic/engine/internal/fault"
	"github.com/uniclipboard/unic/engine/internal/ids"
	"github.com/uniclipboard/unic/engine/internal/receive"
	"github.com/uniclipboard/unic/internal/clip"
)

// Done is the completion boundary for channels and temporary transfers.
func (a *receiveAdmission) Done(snap clip.Snapshot, dir string, ok bool) {
	a.finish(snap, dir, ok, nil)
}

func (a *receiveAdmission) fail(dir string, cause error) {
	a.finish(clip.Snapshot{}, dir, false, cause)
}

var errReceiveHashMismatch = fault.New(fault.InvalidState, "relay clip hash mismatch")

// Both peer and Relay bodies must match their complete unfiltered view.
// Channels and temporary transfers use their own content identity.
func (a *receiveAdmission) finishBody(snap clip.Snapshot, dir string, err error) (receive.Outcome, error) {
	if err == nil && !a.ticket.route.Discarded() && snap.Hash() != a.ticket.sendView {
		err = errReceiveHashMismatch
	}
	if a.ticket.route.Discarded() || errors.Is(err, errReceiveDiscarded) {
		a.fail(dir, errReceiveDiscarded)
		return receive.Discarded, nil
	}
	if err != nil {
		a.fail(dir, err)
		return receive.Unconfirmed, err
	}
	return a.finish(snap, dir, true, nil), nil
}

// Only a complete, validated body may compete to run the received pipeline.
// Keep the shared claim through publication and release only this route.
func (a *receiveAdmission) finish(snap clip.Snapshot, dir string, ok bool, cause error) receive.Outcome {
	a.once.Do(func() {
		t, e := &a.ticket, a.engine
		defer t.claim.release(e)
		if d := t.claim.hedge; d != nil && ok {
			d.claim.Lock()
			defer d.claim.Unlock()
			replay, err := e.hedgeReplay(t)
			if err != nil || replay != receive.Unconfirmed {
				a.outcome = replay
				e.deliverReceive(t, snap, dir, false, err)
				return
			}
		}
		a.outcome = e.deliverReceive(t, snap, dir, ok, cause)
	})
	return a.outcome
}

func (t *receiveTicket) peer() ids.Device {
	if t.channel != "" {
		return ""
	}
	return t.source
}

func (t *receiveTicket) origin() pipelineOrigin {
	if t.channel != "" {
		return pipelineOrigin{Kind: "external", PluginID: string(t.backend)}
	}
	return pipelineOrigin{Kind: "remote_device", DeviceID: t.source}
}

func (e *Node) receiveRunningLocked(t *receiveTicket) bool {
	return e.lifetime.Active() && e.lifetime.Run() == t.runCtx && t.workCtx.Err() == nil
}

func (e *Node) deliverReceive(t *receiveTicket, snap clip.Snapshot, dir string, ok bool, cause error) receive.Outcome {
	outcome, code := DiagnosticResult("failed"), fault.Internal
	defer func() { e.finishReceiveTrace(t, outcome, code) }()
	defer func() { t.reservation.Release(dir) }()

	e.lifetime.Lock()
	running, enabled := e.receiveRunningLocked(t), e.settings.Sync.Enabled
	e.lifetime.Unlock()
	switch {
	case !running:
		outcome, code = "cancelled", fault.Cancelled
		return receive.Unconfirmed
	case !enabled:
		outcome, code = "policy_filtered", ""
		return receive.Unconfirmed
	case !ok:
		outcome, code = receiveFailureOutcome(cause)
		return receive.Unconfirmed
	}
	c, err := e.receiveContent(t, snap, dir)
	if err == nil {
		err = t.reservation.Adopt(t.workCtx, c)
	}
	if err != nil {
		outcome, code = diagnosticOutcome(err)
		return receive.Unconfirmed
	}
	if len(c.Parts) == 0 {
		outcome, code = "policy_filtered", ""
		return receive.Unconfirmed
	}

	dir = "" // content references now own the staging directory
	echo := e.clip.EchoFromPeer(t.workCtx, c, t.peer(), t.ephemeral)
	processed, err := e.sub.ProcessContent(t.workCtx, pipelineReceived, c, t.origin())
	if err != nil {
		outcome, code = diagnosticOutcome(err)
		return receive.Unconfirmed // ProcessContent released the input
	}
	defer e.cs.Drop(processed.Content)
	result, err := e.commitReceive(t, processed, snap.Files, echo)
	outcome, code = diagnosticOutcome(err)
	return result
}
