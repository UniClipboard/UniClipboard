package session

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
)

const (
	endpointProbeType    = "endpoint_probe"
	endpointChallenge    = "challenge"
	endpointProof        = "proof"
	endpointProbeTimeout = 12 * time.Second
	endpointProbeLimit   = 1024
	endpointProbeWorkers = 8
)

func (s *session) proveEndpoint(update wire.EndpointUpdate) bool {
	transport, ok := s.b.cfg.Transport.(endpointTransport)
	auth := s.b.endpointAuthority()
	if !ok || auth == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(s.endpoint.ctx, endpointProbeTimeout)
	defer cancel()
	hash := sha256.Sum256([]byte(update.Address))
	probe := wire.EndpointProbe{
		T: endpointProbeType, Phase: endpointChallenge, PeerID: s.b.endpointSelf(),
		Generation: update.Generation, AddressHash: hash[:], Nonce: make([]byte, 32),
	}
	if _, err := rand.Read(probe.Nonce); err != nil {
		return false
	}
	sig, err := auth.SignEndpointProbe(s.peerID, probe)
	if err != nil {
		return false
	}
	probe.Signature = sig
	conn, err := transport.DialEndpointProbe(ctx, update.Address)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if err := wire.NewConn(conn).WriteJSON(probe); err != nil {
		return false
	}
	frame, ok := readEndpointProbeFrame(conn)
	if !ok {
		return false
	}
	proof, ok := decodeEndpointProbe(frame)
	return ok && proof.Phase == endpointProof && proof.PeerID == s.peerID &&
		proof.Generation == update.Generation && bytes.Equal(proof.AddressHash, hash[:]) &&
		bytes.Equal(proof.Nonce, probe.Nonce) && auth.VerifyEndpointProbe(s.peerID, proof) == nil
}

func (b *Backend) endpointSelf() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.self
}

func (b *Backend) acceptEndpointProbes(r *runState, listener net.Listener) {
	workers := make(chan struct{}, endpointProbeWorkers)
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		select {
		case workers <- struct{}{}:
		default:
			_ = conn.Close()
			continue
		}
		untrack, ok := b.track(r, conn)
		if !ok {
			return
		}
		if !b.spawn(r, func() {
			defer func() { <-workers }()
			defer untrack()
			defer func() { _ = conn.Close() }()
			b.handleEndpointProbe(r, listener, conn)
		}) {
			untrack()
			_ = conn.Close()
			return
		}
	}
}

func (b *Backend) handleEndpointProbe(r *runState, listener net.Listener, conn net.Conn) {
	_ = conn.SetDeadline(time.Now().Add(endpointProbeTimeout))
	frame, ok := readEndpointProbeFrame(conn)
	if !ok {
		return
	}
	var tag struct {
		T string `json:"t"`
	}
	if err := json.Unmarshal(frame, &tag); err != nil {
		return
	}
	switch tag.T {
	case endpointProbeType:
		b.answerEndpointProbe(r, listener, conn, frame)
	case endpointRecoveryType:
		b.answerEndpointRecovery(r, listener, conn, frame)
	}
}

func (b *Backend) answerEndpointProbe(r *runState, listener net.Listener, conn net.Conn, frame []byte) {
	challenge, ok := decodeEndpointProbe(frame)
	if !ok || challenge.Phase != endpointChallenge {
		return
	}
	r.endpoint.mu.Lock()
	starting := r.endpoint.current
	if starting == nil || starting.candidate.Listener != listener || challenge.Generation != starting.candidate.Generation ||
		starting.candidate.RecoveryOnly && !starting.committed {
		r.endpoint.mu.Unlock()
		return
	}
	candidate := starting.candidate
	r.endpoint.mu.Unlock()
	hash := sha256.Sum256([]byte(candidate.Address))
	if !bytes.Equal(challenge.AddressHash, hash[:]) {
		return
	}
	b.mu.Lock()
	peer, self := b.sessions[challenge.PeerID], b.self
	b.mu.Unlock()
	if peer == nil || peer.r != r || peer.endpoint == nil || peer.isDone() {
		return
	}
	auth := b.endpointAuthority()
	if auth == nil || auth.VerifyEndpointProbe(peer.peerID, challenge) != nil {
		return
	}
	proof := challenge
	proof.Phase, proof.PeerID, proof.Signature = endpointProof, self, nil
	sig, err := auth.SignEndpointProbe(peer.peerID, proof)
	if err != nil {
		return
	}
	proof.Signature = sig
	r.endpoint.mu.Lock()
	transition := r.endpoint.current
	if transition != starting || !transition.matches(candidate.Generation, candidate.Address) {
		r.endpoint.mu.Unlock()
		return
	}
	// The authenticated reverse connection reached this exact listener. Record
	// it before sending the proof so the matching ready frame can race the write.
	transition.probed[peer.peerID] = peer.connID
	r.endpoint.mu.Unlock()
	_ = wire.NewConn(conn).WriteJSON(proof)
}

func readEndpointProbeFrame(conn net.Conn) ([]byte, bool) {
	var frame [4]byte
	if _, err := io.ReadFull(conn, frame[:]); err != nil {
		return nil, false
	}
	size := binary.BigEndian.Uint32(frame[:])
	if size == 0 || size > endpointProbeLimit {
		return nil, false
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, false
	}
	return body, true
}

func decodeEndpointProbe(body []byte) (wire.EndpointProbe, bool) {
	var msg wire.EndpointProbe
	if json.Unmarshal(body, &msg) != nil || msg.T != endpointProbeType || msg.PeerID == "" ||
		len(msg.AddressHash) != sha256.Size || len(msg.Nonce) != 32 {
		return wire.EndpointProbe{}, false
	}
	return msg, true
}
