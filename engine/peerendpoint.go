package engine

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"unicode/utf8"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/internal/wire"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// endpointProof binds control to both device identities and, for session frames,
// the authenticated handshake transcript. Probe frames use a distinct message
// type and a fresh challenge against the exact candidate address.
type endpointProof[T wire.EndpointUpdate | wire.EndpointProbe] struct {
	Sender     string
	Recipient  string
	Backend    string
	Transcript [32]byte
	Message    T
}

func endpointUpdatePayload(sender, recipient string, transcript [32]byte, msg wire.EndpointUpdate) []byte {
	msg.Signature = nil
	payload, _ := json.Marshal(endpointProof[wire.EndpointUpdate]{sender, recipient, tailcatInstance, transcript, msg})
	return payload
}

func endpointProbePayload(sender, recipient string, msg wire.EndpointProbe) []byte {
	msg.Signature = nil
	payload, _ := json.Marshal(endpointProof[wire.EndpointProbe]{Sender: sender, Recipient: recipient, Backend: tailcatInstance, Message: msg})
	return payload
}

func validEndpointUpdate(msg wire.EndpointUpdate) bool {
	if msg.T != "endpoint_update" || msg.Generation <= 0 || msg.Address == "" || len(msg.Address) > rpc.MaxPeerAddress || !utf8.ValidString(msg.Address) {
		return false
	}
	switch msg.Phase {
	case "prepare", "ready", "commit", "ack":
		return true
	default:
		return false
	}
}

func validEndpointProbe(msg wire.EndpointProbe) bool {
	return msg.T == "endpoint_probe" && (msg.Phase == "challenge" || msg.Phase == "proof") &&
		msg.Generation > 0 && len(msg.AddressHash) == sha256.Size && len(msg.Nonce) == 32
}

// endpointSessionLocked requires Engine.mu followed by the backend's am lock.
func (b *peerProcBackend) endpointSessionLocked(connID, token string) (*session, error) {
	s := b.sess[connID]
	if b.implementation != tailcatInstance || s == nil || !tokenEqual(s.token, token) || !s.connected || !s.ended.IsZero() ||
		!b.e.netUp || s.gen != b.e.netGen || s.localRuntimeGeneration != b.e.runtimeGeneration.Load() ||
		identity.CompareRuntimeGeneration(s.peerRuntimeGeneration, b.peerRuntimeGenerations[s.peerID]) < 0 {
		return nil, rpcErr(rpc.CodePermission)
	}
	rev, ok := b.trustRevision(s.peerID)
	if !ok || rev != s.trustRev {
		return nil, rpcErr(rpc.CodePermission)
	}
	return s, nil
}

func (b *peerProcBackend) SignEndpointUpdate(connID, token string, msg wire.EndpointUpdate) ([]byte, error) {
	if !validEndpointUpdate(msg) {
		return nil, rpcErr(rpc.CodeInvalidArgument)
	}
	b.e.mu.Lock()
	defer b.e.mu.Unlock()
	b.am.Lock()
	defer b.am.Unlock()
	s, err := b.endpointSessionLocked(connID, token)
	if err != nil {
		return nil, err
	}
	return b.e.ident.SignEndpoint(endpointUpdatePayload(b.e.ident.DeviceID(), s.peerID, s.transcript, msg)), nil
}

func (b *peerProcBackend) VerifyEndpointUpdate(connID, token string, msg wire.EndpointUpdate) error {
	b.e.mu.Lock()
	defer b.e.mu.Unlock()
	b.am.Lock()
	defer b.am.Unlock()
	_, err := b.verifyEndpointUpdateLocked(connID, token, msg)
	return err
}

func (b *peerProcBackend) verifyEndpointUpdateLocked(connID, token string, msg wire.EndpointUpdate) (*session, error) {
	if !validEndpointUpdate(msg) {
		return nil, rpcErr(rpc.CodeInvalidArgument)
	}
	s, err := b.endpointSessionLocked(connID, token)
	if err != nil {
		return nil, err
	}
	d, err := b.e.st.Device(s.peerID)
	if err != nil || identity.VerifyEndpoint(d.PublicKey, endpointUpdatePayload(s.peerID, b.e.ident.DeviceID(), s.transcript, msg), msg.Signature) != nil {
		return nil, rpcErr(rpc.CodeBadProof)
	}
	if msg.Phase == "prepare" || msg.Phase == "commit" {
		binding, err := b.e.st.Binding(s.bindingID)
		if err != nil || msg.Generation < binding.EndpointGeneration {
			return nil, rpcErr(rpc.CodeReplay)
		}
		if msg.Generation == binding.EndpointGeneration && msg.Address != string(binding.Endpoint) {
			return nil, rpcErr(rpc.CodeConflict)
		}
	}
	return s, nil
}

func (b *peerProcBackend) CommitEndpointUpdate(connID, token string, msg wire.EndpointUpdate) error {
	if msg.Phase != "commit" {
		return rpcErr(rpc.CodeInvalidArgument)
	}
	changed, err := b.commitEndpointUpdate(connID, token, msg)
	if changed {
		b.e.refreshPeerStates()
	}
	return err
}

func (b *peerProcBackend) commitEndpointUpdate(connID, token string, msg wire.EndpointUpdate) (bool, error) {
	e := b.e
	e.mu.Lock()
	defer e.mu.Unlock()
	b.am.Lock()
	s, err := b.verifyEndpointUpdateLocked(connID, token, msg)
	if err != nil {
		b.am.Unlock()
		return false, err
	}
	peerID := s.peerID
	changed, err := e.st.CommitBindingEndpoint(s.bindingID, s.trustRev, 0, msg.Generation, []byte(msg.Address))
	b.am.Unlock()
	if errors.Is(err, store.ErrBindingConflict) {
		return false, rpcErr(rpc.CodeConflict)
	}
	if err != nil {
		return false, rpcErr(rpc.CodeInternal)
	}
	if changed {
		e.commitObjsLocked([]ObjectRef{{Type: "device", ID: peerID}}, EventDevices)
	}
	return changed, nil
}

func (b *peerProcBackend) SignEndpointProbe(peerID string, msg wire.EndpointProbe) ([]byte, error) {
	local := b.e.ident.DeviceID()
	if !validEndpointProbe(msg) || local != msg.PeerID {
		return nil, rpcErr(rpc.CodeInvalidArgument)
	}
	b.e.mu.Lock()
	defer b.e.mu.Unlock()
	if !b.endpointProbeAllowed(peerID) {
		return nil, rpcErr(rpc.CodePermission)
	}
	return b.e.ident.SignEndpoint(endpointProbePayload(local, peerID, msg)), nil
}

func (b *peerProcBackend) VerifyEndpointProbe(peerID string, msg wire.EndpointProbe) error {
	if !validEndpointProbe(msg) || peerID != msg.PeerID {
		return rpcErr(rpc.CodeInvalidArgument)
	}
	b.e.mu.Lock()
	defer b.e.mu.Unlock()
	if !b.endpointProbeAllowed(peerID) {
		return rpcErr(rpc.CodePermission)
	}
	peer, err := b.e.st.Device(peerID)
	if err != nil || identity.VerifyEndpoint(peer.PublicKey, endpointProbePayload(peerID, b.e.ident.DeviceID(), msg), msg.Signature) != nil {
		return rpcErr(rpc.CodeBadProof)
	}
	return nil
}

func (b *peerProcBackend) endpointProbeAllowed(peerID string) bool {
	if b.implementation != tailcatInstance || !b.e.netUp {
		return false
	}
	_, allowed := b.trustRevision(peerID)
	return allowed
}
