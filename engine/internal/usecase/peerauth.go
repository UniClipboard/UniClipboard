package usecase

import (
	"context"

	"github.com/uniclipboard/unic/engine/internal/devices"
	"github.com/uniclipboard/unic/engine/internal/ids"
	lifecycle "github.com/uniclipboard/unic/engine/internal/runtime"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

const tailcatInstance = string(BackendTailcat)

type session = devices.Session[catchupClipboard]

func (e *Node) authority(id ids.Plugin) devices.Authority[catchupClipboard] {
	return devices.Authority[catchupClipboard]{
		Instance: string(id), Identity: e.ident, Store: e.st, Generation: e.lifetime.Generation,
		TrackReconnect: id == BackendTailcat,
		Network: func() (uint64, catchupClipboard) {
			e.lifetime.Lock()
			defer e.lifetime.Unlock()
			return e.lifetime.NetworkGeneration(), e.catchup.checkpoint(e.clipboardLifecycle.Checkpoint())
		},
		Redeem:  func(t [32]byte, proof []byte) bool { return e.pairUsedBy(id, t, proof) },
		Changed: e.deviceChanged, Refresh: e.refreshPeerStates,
	}
}

// IdentityHelloWithRuntime is the in-process handshake extension. The RPC
// entry point above keeps identity v1 and its DTOs.
func (b *peerProcBackend) IdentityHelloWithRuntime(_ context.Context, r rpc.IdentityHello) (rpc.IdentityHelloResult, error) {
	if !b.supportsRuntimeGeneration {
		return b.Begin(r, 0)
	}
	b.e.lifetime.Lock()
	up, generation := b.e.lifetime.NetworkUp(), b.e.lifetime.Generation()
	b.e.lifetime.Unlock()
	if !up {
		return rpc.IdentityHelloResult{}, rpc.NewError(rpc.CodeUnavailable)
	}
	return b.Begin(r, generation)
}

func (e *Node) provideLocalDeviceInfo() plugin.DeviceInfo {
	return plugin.DeviceInfo{
		Kind:              string(e.localDeviceInfo.Kind),
		OS:                string(e.localDeviceInfo.OS),
		SyncCompatVersion: e.localSyncCompatibilityVersion,
	}
}

func (b *peerProcBackend) reportPeerDeviceInfo(connID, sessionToken string, raw plugin.DeviceInfo) {
	e := b.e
	release, gerr := e.lifetime.Admit(context.Background(), lifecycle.AdmitHistoryMutate)
	if gerr != nil {
		return
	}
	defer release()

	normalized := NormalizeDeviceInfo(DeviceInfo{Kind: DeviceKind(raw.Kind), OS: DeviceOS(raw.OS)})
	// Order the grant check and write with network changes and session replacement.
	e.lifetime.Lock()
	defer e.lifetime.Unlock()
	if !e.lifetime.NetworkUp() {
		return
	}

	if peerID := b.RecordVersion(connID, sessionToken, e.lifetime.NetworkGeneration(), string(normalized.Kind), string(normalized.OS), raw.SyncCompatVersion); peerID != "" {
		e.commitObjsLocked([]ObjectRef{{Type: "device", ID: peerID}}, EventDevices)
	}
}
