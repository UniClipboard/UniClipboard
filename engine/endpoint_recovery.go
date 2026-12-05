package engine

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const (
	endpointRecoveryPrefix = "unic-recovery-v1:"
	endpointRecoveryTTL    = 5 * time.Minute
	maxRecoveryTicketBytes = rpc.MaxPeerAddress + 1024
	recoveryFrame          = "endpoint_recovery"
	recoveryChallenge      = "challenge"
	recoveryProof          = "proof"
	recoveryTicketDomain   = "unic/peer-endpoint/recovery-ticket/v1\x00"
	recoveryProofDomain    = "unic/peer-endpoint/recovery-proof/v1\x00"
)

type endpointRecoveryBackend interface {
	EndpointRecoveryCandidate(context.Context) (address string, generation int64, err error)
	ExchangeEndpointRecovery(context.Context, wire.EndpointRecoveryTicket, wire.EndpointRecoveryProof) (wire.EndpointRecoveryProof, error)
	SameEndpointIdentity(previous, candidate string) bool
}

// ExportEndpointRecovery issues a fresh ticket for a known peer after the
// operator confirms the complete fingerprint. Treat the ticket as a secret.
func (e *Engine) ExportEndpointRecovery(ctx context.Context, peerID, fingerprint string) (SensitiveTicket, error) {
	release, err := e.enter(ctx)
	if err != nil {
		return SensitiveTicket{}, err
	}
	defer release()
	backend, approval, _, err := e.beginEndpointRecovery(peerID, fingerprint)
	if err != nil {
		return SensitiveTicket{}, err
	}
	ctx, cancel := e.recoveryContext(ctx)
	defer cancel()
	addr, generation, candidateErr := backend.EndpointRecoveryCandidate(ctx)
	if candidateErr != nil {
		return SensitiveTicket{}, mapNetErr(candidateErr)
	}
	if candidateErr := ctx.Err(); candidateErr != nil {
		return SensitiveTicket{}, ctxErr(candidateErr)
	}
	ticket, issueErr := e.issueEndpointRecovery(approval, addr, generation)
	if issueErr != nil {
		return SensitiveTicket{}, issueErr
	}
	return ticket, nil
}

// JoinEndpointRecovery confirms a known issuer's new route without changing
// the device's trust, permissions, binding identity, or history.
func (e *Engine) JoinEndpointRecovery(ctx context.Context, text, fingerprint string) error {
	release, err := e.enter(ctx)
	if err != nil {
		return err
	}
	defer release()
	ticket, err := parseEndpointRecovery(text)
	if err != nil {
		return err
	}
	backend, approval, binding, err := e.beginEndpointRecovery(ticket.IssuerID, fingerprint)
	if err != nil {
		return err
	}
	if err := e.verifyEndpointRecoveryTicket(ticket, approval, binding); err != nil {
		return err
	}
	if !backend.SameEndpointIdentity(string(binding.Endpoint), ticket.Address) {
		return newErr(CodeIdentityMismatch, "the recovery ticket does not preserve the known Tailcat endpoint identity")
	}
	ctx, cancel := e.recoveryContext(ctx)
	defer cancel()
	challenge := endpointRecoveryChallenge(ticket)
	challenge.Signature = e.ident.SignEndpoint(endpointRecoveryProofPayload(challenge))
	proof, exchangeErr := backend.ExchangeEndpointRecovery(ctx, ticket, challenge)
	if exchangeErr != nil {
		return mapNetErr(exchangeErr)
	}
	if exchangeErr := ctx.Err(); exchangeErr != nil {
		return ctxErr(exchangeErr)
	}
	if err := verifyEndpointRecoveryProof(ticket, proof, approval.publicKey[:]); err != nil {
		return err
	}
	changed, err := e.commitEndpointRecovery(ctx, ticket, approval)
	if err != nil {
		return err
	}
	if changed {
		e.refreshPeerStates()
	}
	return nil
}

func (e *Engine) recoveryContext(ctx context.Context) (context.Context, func()) {
	ctx, stop := e.callCtx(ctx)
	ctx, cancel := context.WithTimeout(ctx, pairTimeout)
	return ctx, func() { cancel(); stop() }
}

func (e *Engine) issueEndpointRecovery(approved endpointRecoveryApproval, address string, generation int64) (SensitiveTicket, *Error) {
	if !validRecoveryAddress(address) || generation <= 0 {
		return SensitiveTicket{}, newErr(CodeUnavailable, "the prepared endpoint is not available")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	approval, _, err := e.endpointRecoveryPeerLocked(approved.peerID)
	if err != nil || approval != approved {
		return SensitiveTicket{}, newErr(CodeConflict, "the device or binding approval changed")
	}
	expires := time.Now().Add(endpointRecoveryTTL).UnixMilli()
	ticket := wire.EndpointRecoveryTicket{
		Address: address, Generation: generation, IssuerID: e.ident.DeviceID(), RecipientID: approved.peerID,
		ExpiresMS: expires, Token: make([]byte, 32),
	}
	if _, err := rand.Read(ticket.Token); err != nil {
		return SensitiveTicket{}, newErr(CodeInternal, "cannot issue an endpoint recovery ticket")
	}
	ticket.Signature = e.ident.SignEndpoint(endpointRecoveryTicketPayload(ticket))
	data, marshalErr := json.Marshal(ticket)
	if marshalErr != nil || len(data) > maxRecoveryTicketBytes {
		return SensitiveTicket{}, newErr(CodeLimitExceeded, "the recovery ticket exceeds the limit")
	}
	e.recoveryTicket = &endpointRecoveryGrant{
		approval: approved, generation: generation, expiresMS: expires,
		addressHash: sha256.Sum256([]byte(address)), tokenHash: sha256.Sum256(ticket.Token),
	}
	return SensitiveTicket{Ticket: endpointRecoveryPrefix + b64.EncodeToString(data), ExpiresAtMs: expires}, nil
}

func parseEndpointRecovery(text string) (wire.EndpointRecoveryTicket, *Error) {
	var ticket wire.EndpointRecoveryTicket
	encoded, ok := strings.CutPrefix(strings.TrimSpace(text), endpointRecoveryPrefix)
	if !ok || len(encoded) > b64.EncodedLen(maxRecoveryTicketBytes) {
		return ticket, newErr(CodeInvalidArgument, "invalid endpoint recovery ticket")
	}
	data, err := b64.Strict().DecodeString(encoded)
	if err != nil || len(data) > maxRecoveryTicketBytes || json.Unmarshal(data, &ticket) != nil {
		return ticket, newErr(CodeInvalidArgument, "invalid endpoint recovery ticket")
	}
	canonical, err := json.Marshal(ticket)
	if err != nil || !bytes.Equal(data, canonical) || !validRecoveryAddress(ticket.Address) ||
		!validRecoveryDeviceID(ticket.IssuerID) || !validRecoveryDeviceID(ticket.RecipientID) || ticket.IssuerID == ticket.RecipientID ||
		ticket.Generation <= 0 || len(ticket.Token) != 32 || len(ticket.Signature) != ed25519.SignatureSize {
		return ticket, newErr(CodeInvalidArgument, "invalid endpoint recovery ticket")
	}
	return ticket, nil
}

func validRecoveryDeviceID(id string) bool {
	return len(id) == 26 && strings.IndexFunc(id, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '2' || r > '7')
	}) == -1
}

func validRecoveryAddress(address string) bool {
	return address != "" && len(address) <= rpc.MaxPeerAddress && utf8.ValidString(address)
}

func endpointRecoveryTicketPayload(ticket wire.EndpointRecoveryTicket) []byte {
	ticket.Signature = nil
	body, _ := json.Marshal(ticket)
	return append([]byte(recoveryTicketDomain), body...)
}

func endpointRecoveryProofPayload(proof wire.EndpointRecoveryProof) []byte {
	proof.Signature = nil
	body, _ := json.Marshal(proof)
	return append([]byte(recoveryProofDomain), body...)
}

func endpointRecoveryNonce(token []byte) [32]byte {
	return sha256.Sum256(append([]byte("unic/peer-endpoint/recovery-nonce/v1\x00"), token...))
}

func endpointRecoveryChallenge(ticket wire.EndpointRecoveryTicket) wire.EndpointRecoveryProof {
	addressHash := sha256.Sum256([]byte(ticket.Address))
	nonce := endpointRecoveryNonce(ticket.Token)
	return wire.EndpointRecoveryProof{
		T: recoveryFrame, Phase: recoveryChallenge, IssuerID: ticket.IssuerID, RecipientID: ticket.RecipientID,
		Generation: ticket.Generation, AddressHash: addressHash[:], Nonce: nonce[:], Token: bytes.Clone(ticket.Token),
	}
}

func (e *Engine) verifyEndpointRecoveryTicket(ticket wire.EndpointRecoveryTicket, approved endpointRecoveryApproval, binding store.Binding) *Error {
	if ticket.RecipientID != e.ident.DeviceID() || identity.VerifyEndpoint(approved.publicKey[:], endpointRecoveryTicketPayload(ticket), ticket.Signature) != nil {
		return newErr(CodeIdentityMismatch, "the recovery ticket does not match these devices")
	}
	now := time.Now()
	if ticket.ExpiresMS <= now.UnixMilli() || ticket.ExpiresMS > now.Add(endpointRecoveryTTL+time.Minute).UnixMilli() {
		return newErr(CodeExpired, "the endpoint recovery ticket expired or has an invalid lifetime")
	}
	return checkRecoveryGeneration(ticket, binding)
}

func checkRecoveryGeneration(ticket wire.EndpointRecoveryTicket, binding store.Binding) *Error {
	if ticket.Generation < binding.EndpointGeneration ||
		ticket.Generation == binding.EndpointGeneration && ticket.Address != string(binding.Endpoint) {
		return newErr(CodeConflict, "the recovery ticket does not advance this endpoint")
	}
	return nil
}

func verifyEndpointRecoveryProof(ticket wire.EndpointRecoveryTicket, proof wire.EndpointRecoveryProof, issuerKey []byte) *Error {
	want := endpointRecoveryChallenge(ticket)
	want.Phase = recoveryProof
	if !bytes.Equal(endpointRecoveryProofPayload(proof), endpointRecoveryProofPayload(want)) ||
		identity.VerifyEndpoint(issuerKey, endpointRecoveryProofPayload(want), proof.Signature) != nil {
		return newErr(CodeIdentityMismatch, "the recovered endpoint did not prove the known device identity")
	}
	return nil
}

func (e *Engine) commitEndpointRecovery(ctx context.Context, ticket wire.EndpointRecoveryTicket, approved endpointRecoveryApproval) (bool, *Error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, ctxErr(err)
	}
	current, binding, err := e.endpointRecoveryPeerLocked(approved.peerID)
	if err != nil || current != approved {
		return false, newErr(CodeConflict, "the device or binding approval changed")
	}
	if err := e.verifyEndpointRecoveryTicket(ticket, current, binding); err != nil {
		return false, err
	}
	changed, storeErr := e.st.CommitBindingEndpoint(binding.ID, approved.trustRevision, approved.bindingRevision, ticket.Generation, []byte(ticket.Address))
	if errors.Is(storeErr, store.ErrBindingConflict) {
		return false, newErr(CodeConflict, "the device or binding approval changed")
	}
	if storeErr != nil {
		return false, newErr(CodeInternal, "cannot save the recovered endpoint")
	}
	if changed {
		e.commitObjsLocked([]ObjectRef{{Type: "device", ID: approved.peerID}}, EventDevices)
	}
	return changed, nil
}
