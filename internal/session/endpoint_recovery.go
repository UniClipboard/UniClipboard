package session

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"net"
	"time"

	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const endpointRecoveryType = "endpoint_recovery"

type endpointRecoveryAuthority interface {
	AuthorizeEndpointRecovery(candidateAddress string, candidateGeneration int64, challenge wire.EndpointRecoveryProof) error
	SignEndpointRecoveryProof(challenge wire.EndpointRecoveryProof) ([]byte, error)
}

type endpointRecoveryTransport interface {
	PrepareEndpointRecovery(context.Context) (EndpointCandidate, error)
}

// EndpointRecoveryCandidate prepares the private probe endpoint for an
// explicitly authorized recovery ticket. It does not activate that endpoint.
func (b *Backend) EndpointRecoveryCandidate(ctx context.Context) (addr string, generation int64, err error) {
	if _, ok := b.authority().(endpointRecoveryAuthority); !ok {
		return "", 0, rpc.NewError(rpc.CodeUnavailable)
	}
	transport, ok := b.cfg.Transport.(endpointTransport)
	recovery, recoveryOK := b.cfg.Transport.(endpointRecoveryTransport)
	r := b.running()
	if !ok || !recoveryOK || r == nil {
		return "", 0, rpc.NewError(rpc.CodeUnavailable)
	}
	if err := b.waitTransport(ctx); err != nil {
		return "", 0, err
	}
	return b.prepareRecoveryCandidate(ctx, r, transport, recovery)
}

func (b *Backend) prepareRecoveryCandidate(ctx context.Context, r *runState, transport endpointTransport, recovery endpointRecoveryTransport) (string, int64, error) {
	r.endpoint.mu.Lock()
	defer r.endpoint.mu.Unlock()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	if err := b.restoreEndpointLocked(ctx, r, transport); err != nil {
		return "", 0, err
	}
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	if current := r.endpoint.current; current != nil {
		if current.candidate.Address != b.cfg.Transport.Addr() {
			return current.candidate.Address, current.candidate.Generation, nil
		}
		if !current.committed {
			return "", 0, rpc.NewError(rpc.CodeConflict)
		}
	}
	candidate, err := recovery.PrepareEndpointRecovery(ctx)
	if err != nil {
		return "", 0, err
	}
	if err := b.installEndpointLocked(r, candidate, nil); err != nil {
		return "", 0, err
	}
	return candidate.Address, candidate.Generation, nil
}

// ExchangeEndpointRecovery carries the explicit recovery challenge to the
// candidate probe port. The Engine verifies the ticket and the returned proof.
func (b *Backend) ExchangeEndpointRecovery(ctx context.Context, ticket wire.EndpointRecoveryTicket, challenge wire.EndpointRecoveryProof) (wire.EndpointRecoveryProof, error) {
	if !matchesRecoveryTicket(ticket, challenge, b.endpointSelf()) {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeInvalidArgument)
	}
	transport, ok := b.cfg.Transport.(endpointTransport)
	r := b.running()
	if !ok || r == nil {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeUnavailable)
	}
	ctx, cancel := context.WithTimeout(ctx, endpointProbeTimeout)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	if err := b.waitTransport(ctx); err != nil {
		return wire.EndpointRecoveryProof{}, err
	}
	return exchangeRecoveryProof(ctx, transport, ticket.Address, challenge)
}

func exchangeRecoveryProof(ctx context.Context, transport endpointTransport, address string, challenge wire.EndpointRecoveryProof) (wire.EndpointRecoveryProof, error) {
	conn, err := transport.DialEndpointProbe(ctx, address)
	if err != nil {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeUnavailable)
	}
	defer func() { _ = conn.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	deadline, _ := ctx.Deadline()
	_ = conn.SetDeadline(deadline)
	if err := wire.NewConn(conn).WriteJSON(challenge); err != nil {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeUnavailable)
	}
	frame, ok := readEndpointProbeFrame(conn)
	if !ok {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeUnavailable)
	}
	proof, ok := decodeRecoveryProof(frame)
	if !ok || proof.Phase != endpointProof || !matchingRecoveryProof(challenge, proof) {
		return wire.EndpointRecoveryProof{}, rpc.NewError(rpc.CodeBadProof)
	}
	return proof, nil
}

func (b *Backend) answerEndpointRecovery(r *runState, listener net.Listener, conn net.Conn, frame []byte) {
	challenge, ok := decodeRecoveryProof(frame)
	if !ok || challenge.Phase != endpointChallenge || challenge.IssuerID != b.endpointSelf() {
		return
	}
	auth, ok := b.authority().(endpointRecoveryAuthority)
	transport, transportOK := b.cfg.Transport.(endpointTransport)
	if !ok || !transportOK {
		return
	}
	r.endpoint.mu.Lock()
	transition := r.endpoint.current
	if transition == nil || transition.candidate.Listener != listener || transition.candidate.Generation != challenge.Generation {
		r.endpoint.mu.Unlock()
		return
	}
	address := transition.candidate.Address
	r.endpoint.mu.Unlock()
	addressHash := sha256.Sum256([]byte(address))
	if !bytes.Equal(challenge.AddressHash, addressHash[:]) || address == b.cfg.Transport.Addr() ||
		auth.AuthorizeEndpointRecovery(address, challenge.Generation, challenge) != nil {
		return
	}
	r.endpoint.mu.Lock()
	committed := r.endpoint.current == transition && b.commitEndpointLocked(r, transport, transition)
	r.endpoint.mu.Unlock()
	if !committed {
		return
	}
	sig, err := auth.SignEndpointRecoveryProof(challenge)
	if err != nil {
		return
	}
	proof := challenge
	proof.Phase, proof.Signature = endpointProof, sig
	_ = wire.NewConn(conn).WriteJSON(proof)
	b.wakeEndpointPeers(r)
}

func decodeRecoveryProof(frame []byte) (wire.EndpointRecoveryProof, bool) {
	var proof wire.EndpointRecoveryProof
	if json.Unmarshal(frame, &proof) != nil || !validRecoveryProof(proof) {
		return wire.EndpointRecoveryProof{}, false
	}
	return proof, true
}

func validRecoveryProof(msg wire.EndpointRecoveryProof) bool {
	return msg.T == endpointRecoveryType && (msg.Phase == endpointChallenge || msg.Phase == endpointProof) &&
		msg.IssuerID != "" && msg.RecipientID != "" && msg.IssuerID != msg.RecipientID && msg.Generation > 0 &&
		len(msg.AddressHash) == sha256.Size && len(msg.Nonce) == 32 && len(msg.Token) == 32 && len(msg.Signature) == ed25519.SignatureSize
}

func matchesRecoveryTicket(ticket wire.EndpointRecoveryTicket, challenge wire.EndpointRecoveryProof, self string) bool {
	if ticket.Address == "" || len(ticket.Address) > rpc.MaxPeerAddress || ticket.ExpiresMS <= time.Now().UnixMilli() ||
		!validRecoveryProof(challenge) || challenge.Phase != endpointChallenge || challenge.RecipientID != self {
		return false
	}
	addressHash := sha256.Sum256([]byte(ticket.Address))
	return ticket.IssuerID == challenge.IssuerID && ticket.RecipientID == challenge.RecipientID && ticket.Generation == challenge.Generation &&
		bytes.Equal(addressHash[:], challenge.AddressHash) && subtle.ConstantTimeCompare(ticket.Token, challenge.Token) == 1
}

func matchingRecoveryProof(challenge, proof wire.EndpointRecoveryProof) bool {
	return challenge.IssuerID == proof.IssuerID && challenge.RecipientID == proof.RecipientID && challenge.Generation == proof.Generation &&
		bytes.Equal(challenge.AddressHash, proof.AddressHash) && bytes.Equal(challenge.Nonce, proof.Nonce) &&
		subtle.ConstantTimeCompare(challenge.Token, proof.Token) == 1
}
