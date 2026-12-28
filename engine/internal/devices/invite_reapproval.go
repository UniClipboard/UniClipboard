package devices

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"time"

	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
)

// The interrupted request is owned by the original session and network
// generation. It never outlives the original deadline or survives a restart.
type inviteRound struct {
	wire.InviteLink
	previous *lanRequest
	watch    *inviteWatch
}

// A peer may observe a broken socket before our read fails.
type reviewSignal struct{ message wire.Invite }

func (*reviewSignal) Error() string { return "peer ended LAN review" }

// Caller holds lanMu. A decision permits one new handshake, never a grant.
func (s *Service) canReapprove(r *lanRequest) bool {
	return s.lanPending[r.device.ID] == r && r.automatic && !r.restore && r.voted && !r.cancelled && time.Now().Before(r.until)
}

func (s *Service) retryInterrupted(live context.Context, c inviteStream, r *lanRequest, out bool, cause error) {
	l := c.round
	signal, remote := errors.AsType[*reviewSignal](cause)
	if remote && signal.message.Op == "withdraw" {
		return
	}
	var ne net.Error
	s.lanMu.Lock()
	eligible := s.canReapprove(r)
	s.lanMu.Unlock()
	interrupted := remote || errors.Is(cause, io.EOF) || errors.Is(cause, io.ErrUnexpectedEOF) || errors.Is(cause, net.ErrClosed) || errors.As(cause, &ne)
	if !eligible || !interrupted {
		l.Send(wire.Invite{Op: "withdraw", ID: c.id})
		return
	}
	// A cancellation during negotiation or setup must also retire the remote wait.
	defer func() {
		s.lanMu.Lock()
		cancelled := r.cancelled
		s.lanMu.Unlock()
		if cancelled {
			l.Send(wire.Invite{Op: "withdraw", ID: c.id})
		}
	}()
	l.previous = r
	if _, _, ok := s.roundAccess(l, "add"); !ok {
		return
	}
	probe, ok := l.agreeRetry(live, c.id, signal, out, s.invite.lab)
	if !ok {
		return
	}
	access, _, ok := s.roundAccess(l, "add")
	if !ok || live.Err() != nil {
		return
	}
	// Unlike a new add cycle this consumes exactly one setup attempt.
	if out {
		if l.Send(probe) {
			s.awaitEndpoint(live, l, probe, access, "")
		}
		return
	}
	if l.watch != nil && l.waitProbe(live, c.id, probe.ID) && s.admitProbe(l.watch, l.InviteLink, probe) {
		s.answerInvite(live, l, probe, false)
	}
}

func (l inviteRound) agreeRetry(live context.Context, id string, signal *reviewSignal, out bool, lab inviteLab) (wire.Invite, bool) {
	notice := wire.Invite{Op: "retry", ID: id}
	if out {
		notice.NextID = newProbe("add").ID
	}
	// B starts its minimum delay before A can receive B's notice. A sends
	// the actual probe only after both notices, so a delayed notice cannot
	// consume the short-lived endpoint before the dialer is ready.
	timer := time.NewTimer(15 * time.Second)
	defer timer.Stop()
	if !l.Send(notice) {
		return wire.Invite{}, false
	}
	// Match the other host's independently admitted signal on this link only.
	for signal == nil {
		select {
		case <-live.Done():
			return wire.Invite{}, false
		case <-l.Done:
			return wire.Invite{}, false
		case m := <-l.Reapproval:
			if m.ID == id {
				signal = &reviewSignal{m}
			}
		}
	}
	peer := signal.message
	if peer.Op != "retry" || (peer.NextID == "") != out {
		return wire.Invite{}, false
	}
	probe := wire.Invite{Op: "probe", Purpose: "add", ID: notice.NextID}
	if !out {
		probe.ID = peer.NextID
	}
	lab.record("reconnecting")
	if out {
		timer.Reset(15 * time.Second)
	}
wait:
	for {
		select {
		case <-live.Done():
			return wire.Invite{}, false
		case <-l.Done:
			return wire.Invite{}, false
		case m := <-l.Reapproval:
			if m.ID == id && m.Op == "withdraw" {
				return wire.Invite{}, false
			}
		case <-timer.C:
			break wait
		}
	}
	return probe, true
}

func (l inviteRound) waitProbe(live context.Context, old, next string) bool {
	for {
		select {
		case <-live.Done():
			return false
		case <-l.Done:
			return false
		case m := <-l.Reapproval:
			if m.ID == old && m.Op == "withdraw" {
				return false
			}
		case m := <-l.In:
			if m.ID == next && m.Purpose == "add" && m.Op == "probe" {
				return true
			}
		}
	}
}

// Replace only the live, voted request after a new expected-key handshake.
// Keep the pending binding and suppression marker, but no vote or request ID.
func (s *Service) replaceReview(ctx context.Context, old *lanRequest, c *landirect.PeerConn) (*lanRequest, context.Context, error) {
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	if !s.canReapprove(old) || ctx.Err() != nil || c.FirstContact || !bytes.Equal(c.Key, old.device.PublicKey) {
		return nil, nil, store.ErrDeviceConflict
	}
	b, err := s.st.Binding(old.binding.ID)
	if err != nil || b.DeviceID != old.device.ID || b.InstanceID != store.LANInstance || b.Revision != old.binding.Revision || b.State != store.BindingPending {
		return nil, nil, store.ErrBindingConflict
	}
	live, cancel := context.WithDeadline(ctx, old.until)
	r := &lanRequest{id: identifier(16), binding: b, device: old.device, preferred: old.preferred, automatic: true, until: old.until, vote: make(chan []store.Binding, 1), cancel: cancel}
	s.lanPending[r.device.ID] = r
	old.cancel()
	return r, live, nil
}
