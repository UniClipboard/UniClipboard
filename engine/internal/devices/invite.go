package devices

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"time"

	"github.com/uniclipboard/unic/engine/api"
	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/landirect"
	"github.com/uniclipboard/unic/internal/store"
)

type control struct {
	V       int    `json:"v"`
	Type    string `json:"t"`
	ID      string `json:"id"`
	Scope   string `json:"scope"`
	Review  string `json:"review_id,omitempty"`
	Attempt int    `json:"attempt,omitempty"`
	Proof   []byte `json:"proof,omitempty"`
}

type inviteStream struct {
	lab inviteLab
	*landirect.PeerConn
	id, review string
	attempt    int
	round      inviteRound
}

func (c inviteStream) frame(kind string, proof []byte) control {
	m := control{V: 1, Type: kind, ID: c.id, Scope: "lan", Review: c.review, Proof: proof}
	if c.review != "" {
		m.Attempt = max(1, c.attempt)
	}
	return m
}

func (c inviteStream) send(kind string, proof []byte) error {
	b, err := json.Marshal(c.frame(kind, proof))
	if err != nil {
		return err
	}
	_, err = c.Write(append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...))
	return err
}

func (c inviteStream) read(prefix []byte) ([]byte, error) {
	var h [4]byte
	copy(h[:], prefix)
	n, err := io.ReadFull(c, h[len(prefix):])
	if err != nil {
		if n == 0 && len(prefix) == 0 {
			return nil, err
		}
		return nil, io.ErrUnexpectedEOF
	}
	size := binary.BigEndian.Uint32(h[:])
	if size > 1024 {
		return nil, landirect.ErrUnreachable
	}
	b := make([]byte, size)
	if _, err = io.ReadFull(c, b); err != nil {
		return nil, io.ErrUnexpectedEOF
	}
	return b, nil
}

func (c inviteStream) matches(b []byte, kind string, proof []byte) bool {
	want, _ := json.Marshal(c.frame(kind, proof))
	return hmac.Equal(want, b)
}

func (c inviteStream) expect(kind string, proof []byte) error {
	b, err := c.read(nil)
	if err != nil {
		return err
	}
	if !c.matches(b, kind, proof) {
		return landirect.ErrUnreachable
	}
	return nil
}

// Retry only at a frame boundary. TCP preserves ordering, so after a
// timeout drain the late first response before consuming the second.
func (c inviteStream) request(kind, reply string, proof []byte) error {
	for c.attempt = 1; c.attempt <= 2; c.attempt++ {
		_ = c.SetDeadline(time.Now().Add(landirect.DialTimeout))
		if err := c.send(kind, nil); err != nil {
			return err
		}
		b, err := c.read(nil)
		if err != nil {
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() {
				continue
			}
			return err
		}
		if c.matches(b, reply, proof) {
			return nil
		}
		first := c
		first.attempt = 1
		if c.attempt == 2 && first.matches(b, reply, proof) {
			return c.expect(reply, proof)
		}
		return landirect.ErrUnreachable
	}
	return landirect.ErrUnreachable
}

// The first two bytes of readiness are a nonzero port. Every control
// frame starts with two zero bytes. Stop exactly at this boundary so that
// a delayed duplicate confirm cannot be consumed as readiness.
func (c inviteStream) respond(proof []byte, current func() bool) ([]byte, error) {
	var prefix [2]byte
	proved, confirmed := 0, 0
	for {
		_ = c.SetDeadline(time.Now().Add(2 * landirect.DialTimeout))
		if _, err := io.ReadFull(c, prefix[:]); err != nil {
			return nil, err
		}
		if prefix != [2]byte{} {
			if confirmed == 0 {
				return nil, landirect.ErrUnreachable
			}
			return prefix[:], nil
		}
		b, err := c.read(prefix[:])
		if err != nil {
			return nil, err
		}
		var response string
		var body []byte
		for c.attempt = 1; c.attempt <= 2; c.attempt++ {
			if confirmed == 0 && c.attempt > proved && c.matches(b, "resume", nil) {
				proved = c.attempt
				response, body = "proof", proof
				break
			}
			if proved != 0 && c.attempt > confirmed && c.matches(b, "confirm", nil) {
				confirmed = c.attempt
				response = "done"
				break
			}
		}
		if response == "" || !current() {
			return nil, landirect.ErrUnreachable
		}
		if c.lab.drop(response, c.attempt) {
			continue
		}
		if c.send(response, body) != nil {
			return nil, landirect.ErrUnreachable
		}
	}
}

func (s *Service) cancelAutomatic(peer string) {
	s.lanMu.Lock()
	defer s.lanMu.Unlock()
	if r := s.lanPending[peer]; r != nil && r.automatic {
		r.cancelled = true
		r.cancel()
	}
}

func inviteProof(secret, transcript [32]byte, port uint16, review string) []byte {
	tag := hmac.New(sha256.New, secret[:])
	tag.Write([]byte("unic/lan/invite/proof/1\x00R"))
	tag.Write(transcript[:])
	tag.Write(binary.BigEndian.AppendUint16(nil, port))
	tag.Write([]byte(review))
	return tag.Sum(nil)
}

// automaticLAN runs only on the dedicated, expected-key invitation ALPN.
// A pending review never enters the ordinary recognition or content paths.
func (s *Service) automaticLAN(ctx context.Context, conn *landirect.PeerConn, dial, out bool, id, review string, restore bool, round inviteRound) (*LANSession, error) {
	peer := identity.DeviceID(conn.Key)
	c := inviteStream{round: round, lab: s.invite.lab, PeerConn: conn, id: id, review: review}
	if review == "" {
		if err := s.reviewAutomatic(ctx, c, dial, out, restore); err != nil {
			return nil, err
		}
		c.review = id
	}
	if ctx.Err() != nil {
		return nil, landirect.ErrUnreachable
	}
	_ = conn.SetDeadline(time.Now().Add(landirect.DialTimeout))
	secret, err := s.st.ReviewSecret(peer, c.review, false)
	if err != nil {
		return nil, err
	}
	// Authenticate the responder's active listener and the fresh identity
	// transcript independently of the final, bilateral readiness confirmation.
	port := conn.LocalListener
	if dial {
		port = uint16(conn.RemoteAddr().(*net.TCPAddr).Port)
	}
	proof := inviteProof(secret, conn.Transcript, port, c.review)
	if out {
		if c.request("resume", "proof", proof) != nil || ctx.Err() != nil {
			return nil, landirect.ErrUnreachable
		}
		if _, err = s.st.ReviewSecret(peer, c.review, true); err != nil {
			return nil, err
		}
		if !s.invite.lab.checkpoint(ctx, "promoted") {
			return nil, landirect.ErrUnreachable
		}
		s.hooks.SyncPeerStates()
		s.hooks.OnDeviceChanged(peer)
		if c.request("confirm", "done", nil) != nil {
			return nil, landirect.ErrUnreachable
		}
		return s.lanReady(conn, dial, secret[:], nil)
	}
	prefix, err := c.respond(proof, func() bool {
		k, err := s.st.ReviewSecret(peer, c.review, false)
		if err != nil || k != secret || ctx.Err() != nil {
			return false
		}
		b, _, ok := TrustedBinding(s.st, peer, store.LANInstance)
		return ok && b.SyncEnabled && hmac.Equal(b.RemoteContext, secret[:])
	})
	if err != nil {
		return nil, err
	}
	return s.lanReady(conn, dial, secret[:], prefix)
}

func (s *Service) reviewAutomatic(ctx context.Context, c inviteStream, dial, out, restore bool) error {
	peer := identity.DeviceID(c.Key)
	src, _, ok := TrustedBinding(s.st, peer, string(api.BackendTailcat))
	if !ok || !src.SyncEnabled {
		return store.ErrDeviceConflict
	}
	var attempt string
	if restore {
		attempt = c.id
		if out {
			_ = c.SetDeadline(time.Now().Add(landirect.DialTimeout))
			if err := c.expect("shown", nil); err != nil {
				return err
			}
		}
	}
	var r *lanRequest
	var live context.Context
	var err error
	if c.round.previous != nil {
		r, live, err = s.replaceReview(ctx, c.round.previous, c.PeerConn)
	} else {
		r, live, err = s.beginLAN(ctx, c.PeerConn, dial, true, attempt, out)
	}
	if err != nil {
		return err
	}
	s.invite.lab.record("review")
	_ = c.SetDeadline(r.until)
	stop := context.AfterFunc(live, func() { _ = c.Close() })
	keep := false
	defer func() {
		stop()
		r.cancel()
		s.invite.lab.record("retired")
		s.lanMu.Lock()
		if s.lanPending[peer] == r {
			delete(s.lanPending, peer)
			if !keep {
				_ = s.st.DiscardPendingLAN(r.binding.ID)
			}
		}
		s.lanMu.Unlock()
		s.hooks.OnDeviceChanged(peer)
	}()
	if restore && !out {
		if err := c.send("shown", nil); err != nil {
			return err
		}
	}
	s.hooks.OnDeviceChanged(peer)
	selected, err := s.exchangeVotes(live, c, r, out)
	if err != nil {
		if !restore && c.round.previous == nil && c.round.Reapproval != nil {
			_ = c.Close()
			if !out && c.lab.cutBeforeVote() {
				c.lab.checkpoint(live, "late-vote")
			}
			s.retryInterrupted(live, c, r, out, err)
		}
		return err
	}
	if out && !s.invite.lab.checkpoint(live, "before-seal") {
		return landirect.ErrUnreachable
	}
	s.lanMu.Lock()
	if s.lanPending[peer] != r || r.cancelled || live.Err() != nil || !time.Now().Before(r.until) || len(selected) != 1 {
		s.lanMu.Unlock()
		return store.ErrDeviceConflict
	}
	err = s.st.SaveLANReview(r.device, selected[0], src, c.id, c.Transcript, !out, r.until)
	if err == nil {
		keep = true
		delete(s.lanPending, peer)
	}
	s.lanMu.Unlock()
	if err != nil {
		return err
	}
	if out {
		if !s.invite.lab.checkpoint(live, "sealed") || live.Err() != nil || !time.Now().Before(r.until) {
			_ = s.st.CancelSeal(peer, c.id)
			return store.ErrDeviceConflict
		}
		return c.send("final", nil)
	}
	if !s.invite.lab.checkpoint(ctx, "grant") {
		return landirect.ErrUnreachable
	}
	s.hooks.SyncPeerStates()
	return nil
}

func (s *Service) exchangeVotes(live context.Context, c inviteStream, r *lanRequest, out bool) ([]store.Binding, error) {
	first, last := "vote", "final"
	if out {
		first = "echo"
		last = ""
	}
	// Keep reading while either side waits for a user. Only this reader
	// consumes the review frames; it terminates before recovery takes over.
	rx := make(chan error, 2)
	go func() {
		err := c.expect(first, nil)
		rx <- err
		if err == nil && last != "" {
			rx <- c.expect(last, nil)
		}
	}()
	var selected []store.Binding
	// Freeze eligibility at the exchange boundary. A queued or late UI vote
	// that this stream never consumed cannot make an interrupted add retryable.
	defer func() {
		if selected == nil {
			s.lanMu.Lock()
			r.cancelled = true
			s.lanMu.Unlock()
		}
	}()
	var got bool
	for selected == nil || !got {
		select {
		case <-live.Done():
			return nil, landirect.ErrUnreachable
		case m := <-c.round.Reapproval:
			if m.ID == c.id && !r.restore && c.round.previous == nil {
				return nil, &reviewSignal{m}
			}
		case err := <-rx:
			if err != nil {
				return nil, err
			}
			if got {
				return nil, landirect.ErrUnreachable
			}
			got = true
			if !out && c.lab.cutBeforeVote() {
				_ = c.Close()
			}
			if out && selected == nil {
				return nil, landirect.ErrUnreachable
			}
		case selected = <-r.vote:
			if out {
				if err := c.send("vote", nil); err != nil {
					return nil, err
				}
			}
		}
	}
	if !out {
		if err := s.confirmVote(live, c, r, rx); err != nil {
			return nil, err
		}
	}
	return selected, nil
}
func (s *Service) confirmVote(live context.Context, c inviteStream, r *lanRequest, rx <-chan error) error {

	if r.restore {
		s.lanMu.Lock()
		if r.cancelled || live.Err() != nil || s.lanPending[r.device.ID] != r {
			s.lanMu.Unlock()
			return store.ErrDeviceConflict
		}
		r.echoed = true
		s.lanMu.Unlock()
	}
	if c.lab.cutEcho() {
		// Exercise a truncated length prefix as well as a local failed write.
		_, _ = c.Write([]byte{0, 0})
		_ = c.Close()
		return net.ErrClosed
	}
	if err := c.send("echo", nil); err != nil {
		return err
	}
	for {
		select {
		case <-live.Done():
			return live.Err()
		case err := <-rx:
			return err
		case m := <-c.round.Reapproval:
			if m.ID == c.id && !r.restore && c.round.previous == nil {
				return &reviewSignal{m}
			}
		}
	}
}
