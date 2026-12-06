package engine

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

type endpointRecoveryApproval struct {
	peerID            string
	publicKey         [ed25519.PublicKeySize]byte
	bindingID         string
	deviceRevision    int64
	bindingRevision   int64
	trustRevision     uint64
	runtimeGeneration uint64
	networkGeneration uint64
}

// endpointRecoveryGrant authorizes only one peer, address, and generation.
// A retransmission of the same challenge has the same effect. Engine.mu
// protects both issuance and validation of the current grant.
type endpointRecoveryGrant struct {
	approval    endpointRecoveryApproval
	addressHash [32]byte
	tokenHash   [32]byte
	generation  int64
	expiresMS   int64
	claimed     bool
}

func (e *Engine) beginEndpointRecovery(peerID, fingerprint string) (endpointRecoveryBackend, endpointRecoveryApproval, store.Binding, *Error) {
	if !validRecoveryDeviceID(peerID) || peerID == e.ident.DeviceID() {
		return nil, endpointRecoveryApproval{}, store.Binding{}, newErr(CodeInvalidArgument, "select a known peer device")
	}
	fingerprint, err := identity.NormalizeFingerprint(fingerprint)
	if err != nil {
		return nil, endpointRecoveryApproval{}, store.Binding{}, newErr(CodeInvalidArgument, "the complete device fingerprint is required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	approval, binding, rejected := e.endpointRecoveryPeerLocked(peerID)
	if rejected != nil {
		return nil, endpointRecoveryApproval{}, store.Binding{}, rejected
	}
	want := normFingerprint(identity.Fingerprint(e.ident.Public(), approval.publicKey[:]))
	if subtle.ConstantTimeCompare([]byte(fingerprint), []byte(want)) != 1 {
		return nil, endpointRecoveryApproval{}, store.Binding{}, newErr(CodeIdentityMismatch, "the fingerprint does not match the known device")
	}
	for _, peerBackend := range e.peerProcs {
		if peerBackend.id == BackendTailcat && peerBackend.implementation == tailcatInstance {
			if backend, ok := peerBackend.pb.(endpointRecoveryBackend); ok {
				return backend, approval, binding, nil
			}
		}
	}
	return nil, endpointRecoveryApproval{}, store.Binding{}, newErr(CodeUnsupported, "endpoint recovery needs the built-in Tailcat backend")
}

func (e *Engine) endpointRecoveryPeerLocked(peerID string) (endpointRecoveryApproval, store.Binding, *Error) {
	if err := e.needNetworkLocked(); err != nil {
		return endpointRecoveryApproval{}, store.Binding{}, err
	}
	if e.closing || !e.netUp {
		return endpointRecoveryApproval{}, store.Binding{}, newErr(CodeUnavailable, "endpoint recovery is unavailable while the network is inactive")
	}
	d, err := e.st.Device(peerID)
	if err != nil || d.Trust != store.TrustTrusted || len(d.PublicKey) != ed25519.PublicKeySize {
		return endpointRecoveryApproval{}, store.Binding{}, newErr(CodePermissionDenied, "endpoint recovery needs a trusted device")
	}
	b, err := e.st.InstanceBinding(peerID, tailcatInstance)
	if err != nil || b.State != store.BindingAuthorized || len(b.Endpoint) == 0 {
		return endpointRecoveryApproval{}, store.Binding{}, newErr(CodePermissionDenied, "endpoint recovery needs an existing authorized Tailcat binding")
	}
	return endpointRecoveryApproval{
		peerID: peerID, publicKey: [ed25519.PublicKeySize]byte(d.PublicKey), bindingID: b.ID,
		deviceRevision: d.Revision, bindingRevision: b.Revision, trustRevision: uint64(d.Revision + b.AuthRevision),
		runtimeGeneration: e.runtimeGeneration.Load(), networkGeneration: e.netGen,
	}, b, nil
}

// AuthorizeEndpointRecovery claims the current recovery grant for the exact
// candidate and authenticated recipient. The backend enables the candidate
// only after this succeeds.
func (b *peerProcBackend) AuthorizeEndpointRecovery(address string, generation int64, challenge wire.EndpointRecoveryProof) error {
	b.e.mu.Lock()
	defer b.e.mu.Unlock()
	grant, err := b.verifyEndpointRecoveryGrantLocked(challenge)
	if err != nil {
		return err
	}
	if generation != grant.generation || sha256.Sum256([]byte(address)) != grant.addressHash {
		return rpcErr(rpc.CodeConflict)
	}
	grant.claimed = true
	return nil
}

// SignEndpointRecoveryProof signs the matching challenge after the backend
// durably enables its candidate. Recheck consent and trust before signing.
func (b *peerProcBackend) SignEndpointRecoveryProof(challenge wire.EndpointRecoveryProof) ([]byte, error) {
	b.e.mu.Lock()
	defer b.e.mu.Unlock()
	grant, err := b.verifyEndpointRecoveryGrantLocked(challenge)
	if err != nil {
		return nil, err
	}
	if !grant.claimed {
		return nil, rpcErr(rpc.CodePermission)
	}
	challenge.Phase = recoveryProof
	return b.e.ident.SignEndpoint(endpointRecoveryProofPayload(challenge)), nil
}

func (b *peerProcBackend) verifyEndpointRecoveryGrantLocked(challenge wire.EndpointRecoveryProof) (*endpointRecoveryGrant, error) {
	e := b.e
	grant := e.recoveryTicket
	if b.id != BackendTailcat || b.implementation != tailcatInstance || grant == nil || grant.expiresMS <= time.Now().UnixMilli() {
		return nil, rpcErr(rpc.CodePermission)
	}
	if !validEndpointRecoveryChallenge(grant, e.ident.DeviceID(), challenge) {
		return nil, rpcErr(rpc.CodeBadProof)
	}
	current, _, err := e.endpointRecoveryPeerLocked(grant.approval.peerID)
	if err != nil || current != grant.approval {
		return nil, rpcErr(rpc.CodePermission)
	}
	if identity.VerifyEndpoint(current.publicKey[:], endpointRecoveryProofPayload(challenge), challenge.Signature) != nil {
		return nil, rpcErr(rpc.CodeBadProof)
	}
	return grant, nil
}

func validEndpointRecoveryChallenge(grant *endpointRecoveryGrant, issuerID string, challenge wire.EndpointRecoveryProof) bool {
	if challenge.T != recoveryFrame || challenge.Phase != recoveryChallenge || challenge.IssuerID != issuerID ||
		challenge.RecipientID != grant.approval.peerID || challenge.Generation != grant.generation ||
		len(challenge.Token) != 32 || len(challenge.Signature) != ed25519.SignatureSize ||
		!bytes.Equal(challenge.AddressHash, grant.addressHash[:]) {
		return false
	}
	tokenHash := sha256.Sum256(challenge.Token)
	nonce := endpointRecoveryNonce(challenge.Token)
	return subtle.ConstantTimeCompare(tokenHash[:], grant.tokenHash[:]) == 1 && bytes.Equal(challenge.Nonce, nonce[:])
}
