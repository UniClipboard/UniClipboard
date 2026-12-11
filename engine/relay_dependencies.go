package engine

import (
	"context"

	"github.com/uniclipboard/unic/internal/relayclient"
	"github.com/uniclipboard/unic/internal/store"
	"github.com/uniclipboard/unic/plugin"
	"github.com/uniclipboard/unic/plugin/rpc"
)

// relayStore is the persistence used by the mailbox and backlog. Device
// records are read for verification. The coordinator cannot write trust.
type relayStore interface {
	Device(id string) (store.Device, error)
	RelayRoute(deviceID string) (store.RelayRoute, error)
	UpsertRelayRoute(store.RelayRoute) error
	DeleteRelayRoute(deviceID string) (bool, error)
	RelayToken(deviceID, origin string) (store.RelayToken, error)
	UpsertRelayToken(store.RelayToken) error
	DeleteRelayTokens(deviceID string) ([]store.RelayToken, error)
	RelayTokens() ([]store.RelayToken, error)
	OfficialRelayMailboxes() (map[string]int64, error)
	RememberOfficialRelayMailbox(origin string) error
	RelayMailboxDrain(origin string, stopAfterMs int64) (int64, error)
	LookupRelayReceipt(sender, transfer, signature string, nowMs, ttlMs int64) (store.RelayReceipt, error)
	RelaySkippedBacklog() ([]byte, error)
	SetRelaySkippedBacklog(ctx context.Context, value []byte) error
}

type relayContentRefs interface {
	retain(*contentObj)
	unref(*contentObj)
}

type relayRuntime struct {
	networkUp   bool
	syncEnabled bool
	settings    RelaySyncSettings
	runCtx      context.Context
	startDone   <-chan struct{} // set only while starting
}

type relayPeerHooks struct {
	authorizedBackend func(string) (PluginID, bool)
	handoffBridge     func(PluginID) plugin.PeerRelayHandoffBridge
	pushProfiles      func()
	deviceChanged     func(string)
	sendHedgeNotice   func(PluginID, hedgeIdentity, string, string)
}

// relayReceiveHooks enter the shared receive and operation paths. Durable
// receipt publication and discard stay with those paths.
type relayReceiveHooks struct {
	dir           string
	auditGen      func() int64
	checkLimits   func([]rpc.ClipPart) error
	admit         func(receiveRequest) (receiveAdmission, receiveResult)
	startOp       func(ReceiveOperation, func()) OperationID
	finishOp      func(OperationID, ReceiveState, error)
	guardDiscard  func(OperationID, func() bool)
	discardHedge  func(hedgeIdentity, PluginID)
	recordDiscard func(PluginID, string, string, string)
	observer      relayAssemblyObserver
}

func (e *Engine) initRelay(auth RelayAuthProvider, override *relayclient.Client, configure func(*relayclient.Config)) {
	e.relay = &relayCoordinator{
		store: e.st, ident: e.ident, log: e.log, content: e.cs, dedupTTL: e.res.SyncDedupTTL,
		runtime: e.relayRuntime,
		peers: relayPeerHooks{
			authorizedBackend: e.authorizedPeerBackend,
			handoffBridge:     e.relayHandoffBridge,
			pushProfiles:      e.pushRelayProfiles,
			deviceChanged:     e.deviceChanged,
			sendHedgeNotice:   e.sendHedgeNotice,
		},
		inbound: relayReceiveHooks{
			dir: e.recvDir(), auditGen: e.auditGeneration,
			checkLimits: e.checkClipLimits, admit: e.admitReceiveWithResult,
			startOp: e.startReceiveOp, finishOp: e.finishReceiveOp,
			guardDiscard: e.receiveDiscardGuard, discardHedge: e.discardHedge,
			recordDiscard: e.recordRelayDiscard,
			observer: relayAssemblyObserver{
				peerTransportPath: e.peerTransportPath,
				updateProgress:    e.updateReceiveProgress,
			},
		},
		auth: auth, clientOverride: override, configureClient: configure,
		control: relayMailboxControl{
			registered: map[string]bool{},
			fleetWake:  make(chan struct{}, 1),
		},
		receives: relayReceiveState{
			assemblies: map[string]*relayAssembly{},
			completed:  map[string]relayAssemblyOutcome{},
		},
		peerUpWake: map[string]map[chan struct{}]struct{}{},
	}
}

func (e *Engine) relayRuntime() relayRuntime {
	e.mu.Lock()
	defer e.mu.Unlock()
	life := e.lifecycle.life
	runtime := relayRuntime{
		networkUp:   e.lifecycle.netUp && life != LifecycleStopping && life != LifecycleStopped && life != LifecycleClosed,
		syncEnabled: e.settings.value.Sync.Enabled,
		settings:    e.settings.value.Sync.Relay,
		runCtx:      e.lifecycle.runCtx,
	}
	if life == LifecycleStarting {
		runtime.startDone = e.lifecycle.startDone
	}
	return runtime
}

func (e *Engine) recordRelayDiscard(backendID PluginID, senderID, transferID, signature string) {
	record := e.dedupRecord(store.RelayDiscardKey(senderID, transferID, signature))
	record.RelaySignature = signature
	if err := e.st.PutDedup(record); err != nil {
		e.logPipelineFailure(context.Background(), "receive", "failed", diagnosticBackend(backendID), "unknown", CodeInternal)
	}
}
