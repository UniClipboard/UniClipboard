package engine

import (
	"time"

	"github.com/uniclipboard/unic/internal/identity"
	"github.com/uniclipboard/unic/internal/peerbackend"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// peerAuthorityHost binds one backend instance to the Engine's durable trust,
// local identity and transitions that depend on the current Engine state. The
// backend's authority still owns handshake and session state.
type peerAuthorityHost struct {
	identity          *identity.Identity
	selfID            string
	selfName          func() string
	stateSnapshot     func() (rpc.SyncState, error)
	runtime           func() peerRuntimeSnapshot
	localGeneration   func() uint64 // safe under the authority lock
	consumePairProof  func([32]byte, []byte) bool
	enroll            func(string, peerbackend.Verified) (store.Device, store.Binding, error)
	device            func(string) (store.Device, error)
	binding           func(string) (store.Binding, error)
	connectionChanged func(string, bool)
	introduce         func(string, []rpc.Candidate) error
	reportDeviceInfo  func(string, string, plugin.DeviceInfo)
}

type peerRuntimeSnapshot struct {
	listening         bool
	networkGeneration uint64
	localGeneration   uint64
	clipboard         catchupClipboard
}

func (e *Engine) bindPeerAuthority(b *peerProcBackend) {
	backend, bindingID := b.id, b.bindingID
	b.authorityHost = peerAuthorityHost{
		identity: e.ident,
		selfID:   e.ident.DeviceID(),
		selfName: e.selfName,
		stateSnapshot: func() (rpc.SyncState, error) {
			return e.peerStateSnapshot(backend, bindingID)
		},
		runtime:         e.peerRuntimeSnapshot,
		localGeneration: e.lifecycle.runtimeGeneration.Load,
		consumePairProof: func(transcript [32]byte, proof []byte) bool {
			return e.pairUsedBy(backend, transcript, proof)
		},
		enroll: func(peer string, verified peerbackend.Verified) (store.Device, store.Binding, error) {
			return e.enrollVerifiedPeer(backend, peer, verified)
		},
		device: e.st.Device,
		binding: func(peer string) (store.Binding, error) {
			return e.st.InstanceBinding(peer, string(backend))
		},
		connectionChanged: func(peer string, connected bool) {
			e.peerConnectionChanged(backend, peer, connected)
		},
		introduce: func(peer string, offered []rpc.Candidate) error {
			return e.recordPeerIntroductions(backend, peer, offered)
		},
		reportDeviceInfo: func(conn, token string, info plugin.DeviceInfo) {
			e.acceptPeerDeviceInfo(&b.authority, conn, token, info)
		},
	}
}

func (e *Engine) peerRuntimeSnapshot() peerRuntimeSnapshot {
	e.mu.Lock()
	defer e.mu.Unlock()
	return peerRuntimeSnapshot{
		listening:         e.lifecycle.netUp,
		networkGeneration: e.lifecycle.netGen,
		localGeneration:   e.lifecycle.runtimeGeneration.Load(),
		clipboard:         e.catchup.checkpoint(e.clipboard.version()),
	}
}

func (e *Engine) enrollVerifiedPeer(backend PluginID, peer string, verified peerbackend.Verified) (store.Device, store.Binding, error) {
	previous, lookupErr := e.st.Device(peer)
	device, binding, err := e.recordPeer(string(backend), verified)
	if err == nil && lookupErr == nil && previous.Trust == store.TrustRevoked {
		e.refreshPeerStates() // never wait for ApplyState from its backend callback
	}
	return device, binding, err
}

func (b *peerProcBackend) instanceBinding(peer string) (store.Binding, error) {
	return b.authorityHost.binding(peer)
}

func (e *Engine) peerConnectionChanged(backend PluginID, peer string, connected bool) {
	if connected {
		if binding, err := e.st.InstanceBinding(peer, string(backend)); err == nil {
			_ = e.st.ReportBinding(binding.ID, time.Now().UnixMilli(), "")
		}
	}
	e.deviceChanged(peer)
}
